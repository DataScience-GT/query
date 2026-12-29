import { describe, expect, it } from "vitest";

import { DEFAULT_FIELDS, timingFromFields, windowLabel } from "../format";

describe("the judging window", () => {
  it("is typed and shown on the venue's clock", () => {
    const timing = timingFromFields({
      ...DEFAULT_FIELDS,
      windowStart: "2030-02-10T22:00",
      windowEnd: "2030-02-11T01:00",
    });
    expect(timing.windowStart.toISOString()).toBe("2030-02-11T03:00:00.000Z");
    expect(windowLabel(timing.windowStart, timing.windowEnd)).toBe(
      "Sun, Feb 10, 10:00 PM to Mon, Feb 11, 1:00 AM",
    );
  });

  it("survives a cleared box, which the planner reads as it draws", () => {
    expect(timingFromFields(DEFAULT_FIELDS).windowStart.getTime()).toBeNaN();
  });
});
