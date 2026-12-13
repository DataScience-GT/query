import { describe, expect, it } from "vitest";
import { currentTerm, startOfEasternDay } from "../eastern-time";

describe("startOfEasternDay", () => {
  it.each([
    // Evening in Atlanta is already tomorrow in UTC; today still began at
    // Eastern midnight.
    ["2026-09-25T00:30:00Z", "2026-09-24T04:00:00.000Z"],
    ["2026-12-25T03:00:00Z", "2026-12-24T05:00:00.000Z"],
    // The DST days: midnight is before the 2am switch, so it keeps the
    // offset the day started with.
    ["2026-03-08T20:00:00Z", "2026-03-08T05:00:00.000Z"],
    ["2026-11-01T20:00:00Z", "2026-11-01T04:00:00.000Z"],
  ])("%s starts its Eastern day at %s", (now, expected) => {
    expect(startOfEasternDay(new Date(now)).toISOString()).toBe(expected);
  });
});

describe("currentTerm", () => {
  it("splits the year at the end of May", () => {
    expect(currentTerm(new Date("2026-01-15T12:00:00"))).toBe("2026-spring");
    expect(currentTerm(new Date("2026-05-31T12:00:00"))).toBe("2026-spring");
    expect(currentTerm(new Date("2026-08-20T12:00:00"))).toBe("2026-fall");
    expect(currentTerm(new Date("2026-12-31T12:00:00"))).toBe("2026-fall");
  });

  // What is on sale in July is the autumn intake.
  it("sells the autumn bootcamp over the summer", () => {
    expect(currentTerm(new Date("2026-06-10T12:00:00"))).toBe("2026-fall");
    expect(currentTerm(new Date("2026-07-04T12:00:00"))).toBe("2026-fall");
  });

  it("calls the first day of June fall", () => {
    expect(currentTerm(new Date("2026-06-01T00:00:00-04:00"))).toBe(
      "2026-fall",
    );
  });

  it("rolls into the new year's spring on 1 January", () => {
    expect(currentTerm(new Date("2027-01-01T00:00:00-05:00"))).toBe(
      "2027-spring",
    );
  });
});
