import { describe, expect, it } from "vitest";

import { progress } from "../ProjectQueue";

const NOW = Date.parse("2027-02-20T14:00:00Z");
const at = (minutes: number) => new Date(NOW + minutes * 60_000);

const project = (over: Record<string, unknown> = {}) =>
  ({
    id: "p",
    grading: "open",
    hasDraft: false,
    ...over,
  }) as unknown as Parameters<typeof progress>[0];

const slot = (start: number, end: number) => ({
  presentation: { startsAt: at(start), endsAt: at(end) },
});

describe("progress", () => {
  it("always says something about a project", () => {
    expect(progress(project(), NOW)).toEqual({
      tone: "neutral",
      text: "Not started",
    });
    expect(progress(project(), null).text).toBe("Not started");
  });

  it("reads the judge's own evaluation first", () => {
    expect(
      progress(project({ myEvaluation: { counted: true } }), NOW).text,
    ).toBe("Judged");
    expect(
      progress(project({ myEvaluation: { counted: false } }), NOW).text,
    ).toBe("Incomplete");
  });

  it("says what other judges did, never which one", () => {
    expect(progress(project({ grading: "graded" }), NOW).text).toBe("Graded");
    expect(progress(project({ grading: "in_progress" }), NOW).text).toBe(
      "Being graded",
    );
    expect(progress(project({ grading: "reserved" }), NOW).text).toBe(
      "Reserved for another judge",
    );
  });

  it("shows a saved draft", () => {
    expect(progress(project({ hasDraft: true }), NOW).text).toBe("Draft saved");
  });

  it("follows the presentation slot", () => {
    expect(progress(project(slot(-2, 6)), NOW).text).toBe("Presenting now");
    expect(progress(project(slot(10, 18)), NOW).text).toBe("Not started");
  });

  it("calls an ungraded project whose slot is over not graded, not not started", () => {
    expect(progress(project(slot(-20, -5)), NOW)).toEqual({
      tone: "neutral",
      text: "Not graded",
    });
  });
});
