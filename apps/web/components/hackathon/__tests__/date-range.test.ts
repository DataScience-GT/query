import { describe, expect, it } from "vitest";

import { formatDateRange } from "../date-range";

describe("formatDateRange", () => {
  it("writes one month once", () => {
    expect(
      formatDateRange("2026-12-17T14:00:00Z", "2026-12-19T22:00:00Z"),
    ).toBe("Dec 17 – 19, 2026");
  });

  it("writes a single day once, not as a range", () => {
    expect(
      formatDateRange("2026-12-17T14:00:00Z", "2026-12-17T22:00:00Z"),
    ).toBe("Dec 17, 2026");
    // 02:00Z on the 18th is still the evening of the 17th in Atlanta.
    expect(
      formatDateRange("2026-12-17T14:00:00Z", "2026-12-18T02:00:00Z"),
    ).toBe("Dec 17, 2026");
  });

  it("names both months when it crosses one", () => {
    expect(
      formatDateRange("2026-12-30T14:00:00Z", "2027-01-01T22:00:00Z"),
    ).toBe("Dec 30, 2026 – Jan 1, 2027");
    expect(
      formatDateRange("2027-02-26T14:00:00Z", "2027-03-01T22:00:00Z"),
    ).toBe("Feb 26 – Mar 1, 2027");
  });

  it("reads the days on the venue's calendar, not UTC's", () => {
    // 03:00Z on the 20th is still the evening of the 19th in Atlanta.
    expect(
      formatDateRange("2026-12-18T14:00:00Z", "2026-12-20T03:00:00Z"),
    ).toBe("Dec 18 – 19, 2026");
  });
});
