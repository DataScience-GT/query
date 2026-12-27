import { describe, expect, it } from "vitest";
import event from "../../event.config";
import { TRACK_SPRITES } from "../SectionArt";

describe("track art", () => {
  const tracks = event.tracks.map((t) => t.title);

  it("draws every track, and nothing else", () => {
    expect(Object.keys(TRACK_SPRITES).sort()).toEqual([...tracks].sort());
  });
});
