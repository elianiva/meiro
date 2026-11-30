import * as Cloudflare from "@alchemy.run/cloudflare";
import * as Effect from "effect/Effect";
import { HttpServerRequest } from "effect/http/HttpServerRequest";
import * as HttpServerResponse from "effect/http/HttpServerResponse";
import { decodePlayback, type Playback, type ServerMessage } from "./Protocol.ts";

/** How long a room waits for its host to connect, or to come back after losing the connection. */
const hostGrace = 60_000;
const maxListeners = 50;

interface Saved extends Playback {
  /** When the host sent this state, in the room's clock. */
  at: number;
}

/**
 * One listening room. The host's socket is tagged "host" and the listeners'
 * "guest", so the room finds them again after it hibernates.
 */
export default class Room extends Cloudflare.DurableObject<Room>()(
  "Rooms",
  Effect.gen(function* () {
    const state = yield* Cloudflare.DurableObjectState;
    return Effect.sync(() => {
      const open = (tag: string) =>
        state
          .getWebSockets(tag)
          .pipe(Effect.map((sockets) => sockets.filter((s) => s.ws.readyState === 1)));

      const send = (socket: Cloudflare.WebSocket, message: ServerMessage) =>
        socket.send(JSON.stringify(message)).pipe(Effect.ignoreCause);

      const sendAll = Effect.fn(function* (tags: string[], message: ServerMessage) {
        for (const tag of tags) {
          for (const socket of yield* open(tag)) yield* send(socket, message);
        }
      });

      const close = (socket: Cloudflare.WebSocket, reason: string) =>
        Effect.try(() => socket.ws.close(1000, reason)).pipe(Effect.ignore);

      const countListeners = Effect.gen(function* () {
        const count = (yield* open("guest")).length;
        yield* sendAll(["host", "guest"], { type: "listeners", count });
      });

      /** The saved state, with the position moved on by the time that passed since the host sent it. */
      const current = Effect.gen(function* () {
        const saved = yield* state.storage.get<Saved>("playback");
        if (!saved) return undefined;
        const { at, ...playback } = saved;
        const elapsed = playback.playing ? (Date.now() - at) / 1000 : 0;
        return { ...playback, position: Math.min(86400, playback.position + elapsed) };
      });

      const end = Effect.gen(function* () {
        yield* sendAll(["guest"], { type: "ended" });
        for (const tag of ["host", "guest"]) {
          for (const socket of yield* state.getWebSockets(tag)) yield* close(socket, "room ended");
        }
        yield* state.storage.deleteAll();
      });

      return {
        /** Claims the room for a host. Returns false when the code is already in use. */
        open: (token: string) =>
          Effect.gen(function* () {
            if (yield* state.storage.get<string>("token")) return false;
            yield* state.storage.put("token", token);
            yield* state.storage.setAlarm(Date.now() + hostGrace);
            return true;
          }),

        fetch: Effect.gen(function* () {
          const request = yield* HttpServerRequest;
          const token = new URL(request.url, "http://room").searchParams.get("token");
          const saved = yield* state.storage.get<string>("token");
          if (!saved) return HttpServerResponse.text("No room with this code", { status: 404 });
          if (token !== null && token !== saved)
            return HttpServerResponse.text("Wrong host token", { status: 403 });
          const host = token !== null;
          if (host && (yield* open("host")).length > 0) {
            return HttpServerResponse.text("The host is already connected", { status: 409 });
          }
          if (!host && (yield* open("guest")).length >= maxListeners) {
            return HttpServerResponse.text("The room is full", { status: 429 });
          }

          const [response, socket] = yield* Cloudflare.upgrade({ tags: [host ? "host" : "guest"] });
          if (host) {
            yield* state.storage.deleteAlarm();
          } else {
            const playback = yield* current;
            if (playback) yield* send(socket, { type: "state", ...playback });
          }
          yield* countListeners;
          return response;
        }),

        webSocketMessage: Effect.fn(function* (
          socket: Cloudflare.WebSocket,
          message: string | ArrayBuffer,
        ) {
          const tags = yield* state.getTags(socket.ws);
          if (!tags.includes("host") || typeof message !== "string") return;
          const playback = decodePlayback(message);
          if (playback._tag === "None") return;
          yield* state.storage.put("playback", {
            ...playback.value,
            at: Date.now(),
          } satisfies Saved);
          yield* sendAll(["guest"], { type: "state", ...playback.value });
        }),

        webSocketClose: Effect.fn(function* (socket: Cloudflare.WebSocket, code: number) {
          yield* close(socket, "closed");
          const tags = yield* state.getTags(socket.ws);
          if (tags.includes("host") && code === 1000) {
            // The host ended the room.
            yield* end;
          } else if (tags.includes("host")) {
            // The connection broke: give the host a minute to reconnect before the room ends.
            yield* state.storage.setAlarm(Date.now() + hostGrace);
          } else {
            yield* countListeners;
          }
        }),

        alarm: () =>
          Effect.gen(function* () {
            if ((yield* open("host")).length === 0) yield* end;
          }),
      };
    });
  }),
) {}
