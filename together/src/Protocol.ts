import * as Schema from "effect/Schema";

/** A room code: six characters that are hard to confuse when read aloud. */
export const codeAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789";
export const RoomCode = Schema.String.pipe(Schema.check(Schema.isPattern(/^[A-HJ-NP-Z2-9]{6}$/)));

export const newCode = () =>
  Array.from(
    crypto.getRandomValues(new Uint8Array(6)),
    (byte) => codeAlphabet[byte % codeAlphabet.length],
  ).join("");

const Text = Schema.String.pipe(Schema.check(Schema.isMaxLength(200)));

export const Track = Schema.Struct({
  videoId: Schema.String.pipe(Schema.check(Schema.isPattern(/^[A-Za-z0-9_-]{11}$/))),
  title: Text,
  artists: Text,
});

/** The most upcoming tracks the host shares. */
export const maxQueue = 50;

/** What the host is playing and what comes next. The host sends it on every change and every few seconds. */
export const Playback = Schema.Struct({
  track: Schema.NullOr(Track),
  queue: Schema.Array(Track).pipe(Schema.check(Schema.isMaxLength(maxQueue))),
  playing: Schema.Boolean,
  position: Schema.Number.pipe(Schema.check(Schema.isBetween({ minimum: 0, maximum: 86400 }))),
});
export type Playback = typeof Playback.Type;

export const decodePlayback = Schema.decodeUnknownOption(Schema.fromJsonString(Playback));

/** Messages the room sends to every listener. */
export type ServerMessage =
  | ({ type: "state" } & Playback)
  | { type: "listeners"; count: number }
  | { type: "ended" };
