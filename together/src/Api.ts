import * as Cloudflare from "@alchemy.run/cloudflare";
import * as Effect from "effect/Effect";
import { HttpServerRequest } from "effect/http/HttpServerRequest";
import * as HttpServerResponse from "effect/http/HttpServerResponse";
import * as Schema from "effect/Schema";
import { newCode, RoomCode } from "./Protocol.ts";
import Room from "./Room.ts";

const isCode = Schema.is(RoomCode);

/**
 * POST /rooms           creates a room and returns its code and the host's token.
 * GET  /rooms/{code}    opens the room's WebSocket; add ?token= to join as the host.
 */
export default class Api extends Cloudflare.Worker<Api>()(
  "Api",
  {
    main: import.meta.url,
    compatibility: { date: "2026-11-01" },
    domain: process.env.TOGETHER_DOMAIN || undefined,
  },
  Effect.gen(function* () {
    const rooms = yield* Room;

    return {
      fetch: Effect.gen(function* () {
        const request = yield* HttpServerRequest;
        const path = new URL(request.url, "http://api").pathname;

        if (path === "/rooms" && request.method === "POST") {
          const token = crypto.randomUUID();
          for (let attempt = 0; attempt < 5; attempt++) {
            const code = newCode();
            if (yield* rooms.getByName(code).open(token)) {
              return yield* HttpServerResponse.json({ code, token });
            }
          }
          return HttpServerResponse.text("Could not find a free room code", { status: 503 });
        }

        const code = path.match(/^\/rooms\/([^/]+)$/)?.[1]?.toUpperCase();
        if (code !== undefined && request.method === "GET") {
          if (!isCode(code))
            return HttpServerResponse.text("No room with this code", { status: 404 });
          if (request.headers.upgrade?.toLowerCase() !== "websocket") {
            return HttpServerResponse.text("Expected a WebSocket upgrade", { status: 426 });
          }
          return yield* rooms.getByName(code).fetch(request);
        }

        return HttpServerResponse.text("Meiro listen-together server", {
          status: path === "/" ? 200 : 404,
        });
      }).pipe(
        Effect.catch(() =>
          Effect.succeed(HttpServerResponse.text("Internal Server Error", { status: 500 })),
        ),
      ),
    };
  }),
) {}
