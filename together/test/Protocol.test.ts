import * as Schema from "effect/Schema";
import { describe, expect, it } from "vite-plus/test";
import { decodePlayback, maxQueue, newCode, RoomCode } from "../src/Protocol.ts";

const track = { videoId: "dQw4w9WgXcQ", title: "Never Gonna Give You Up", artists: "Rick Astley" };
const next = { videoId: "9bZkp7q19f0", title: "Gangnam Style", artists: "PSY" };
const decode = (value: unknown) => decodePlayback(JSON.stringify(value));

describe("decodePlayback", () => {
  it("accepts what the host sends", () => {
    const playback = { track, queue: [next, track], playing: true, position: 42.5 };
    expect(decode(playback)).toMatchObject({ _tag: "Some", value: playback });
    expect(decode({ track: null, queue: [], playing: false, position: 0 })._tag).toBe("Some");
  });

  // The room stores and relays only what passes, so each of these must be dropped.
  it.each([
    [
      "a video ID that is not 11 characters",
      { track: { ...track, videoId: "short" }, queue: [], playing: true, position: 1 },
    ],
    [
      "a title over 200 characters",
      { track: { ...track, title: "x".repeat(201) }, queue: [], playing: true, position: 1 },
    ],
    ["a negative position", { track, queue: [], playing: true, position: -1 }],
    ["a position past a day", { track, queue: [], playing: true, position: 86401 }],
    ["a missing playing flag", { track, queue: [], position: 1 }],
    ["a missing queue", { track, playing: true, position: 1 }],
    [
      "a queue over the limit",
      {
        track,
        queue: Array.from({ length: maxQueue + 1 }, () => next),
        playing: true,
        position: 1,
      },
    ],
    [
      "a bad track in the queue",
      { track, queue: [next, { ...next, videoId: "bad" }], playing: true, position: 1 },
    ],
  ])("rejects %s", (_, value) => {
    expect(decode(value)._tag).toBe("None");
  });

  it("rejects text that is not JSON", () => {
    expect(decodePlayback("garbage")._tag).toBe("None");
  });
});

describe("newCode", () => {
  it("makes codes the server accepts", () => {
    const isCode = Schema.is(RoomCode);
    const codes = Array.from({ length: 500 }, newCode);
    expect(codes.every(isCode)).toBe(true);
    // Codes skip I, O, 0 and 1, which are easy to misread.
    expect(codes.join("")).not.toMatch(/[IO01]/);
    expect(new Set(codes).size).toBeGreaterThan(490);
  });
});
