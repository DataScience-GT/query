import { describe, expect, it } from "vitest";

import { deadlineNote, editionDates, editionStatus } from "../constants";

describe("editionStatus", () => {
  it("uses the words the rest of the portal uses", () => {
    expect(editionStatus("in_progress").label).toBe("Live");
    expect(editionStatus("open").label).toBe("Registration open");
    expect(editionStatus("closed").label).toBe("Registration closed");
  });

  it("calls an unpublished edition a draft, which only staff ever see", () => {
    expect(editionStatus("draft")).toEqual({ label: "Draft", tone: "neutral" });
  });

  it("does not throw on a status it has never heard of", () => {
    expect(editionStatus("on_hold").label).toBe("on hold");
  });
});

describe("deadlineNote", () => {
  const now = new Date("2026-11-13T02:00:00.000Z");
  const ago = (ms: number) => new Date(now.getTime() - ms);
  const MIN = 60_000;
  const HOUR = 60 * MIN;
  const DAY = 24 * HOUR;

  it("says there is no deadline", () => {
    expect(deadlineNote(null, now, true)).toBe("No deadline set.");
  });

  it("says how long ago registration closed, in muted words rather than a red flag", () => {
    expect(deadlineNote(ago(7 * DAY), now, true)).toBe("Closed 7 days ago.");
    expect(deadlineNote(ago(3 * HOUR), now, false)).toBe("Closed 3 hours ago.");
    expect(deadlineNote(ago(1 * MIN), now, true)).toBe("Closed 1 minute ago.");
    expect(deadlineNote(ago(10_000), now, true)).toBe(
      "Closed less than a minute ago.",
    );
  });

  it("counts hours up to two days, then days", () => {
    expect(deadlineNote(ago(47 * HOUR), now, true)).toBe(
      "Closed 47 hours ago.",
    );
    expect(deadlineNote(ago(48 * HOUR), now, true)).toBe("Closed 2 days ago.");
  });

  it("says when sign-ups will stop, or that the deadline is ahead of an unopened edition", () => {
    const ahead = new Date(now.getTime() + 3 * DAY);
    expect(deadlineNote(ahead, now, true)).toBe("Closes in 3 days.");
    expect(deadlineNote(ahead, now, false)).toBe("Deadline in 3 days.");
  });
});

describe("editionDates", () => {
  const at = (iso: string) => new Date(iso);

  it("writes one month once", () => {
    expect(
      editionDates(at("2027-02-20T17:00:00Z"), at("2027-02-22T17:00:00Z")),
    ).toBe("Feb 20\u201322, 2027");
  });

  it("names both months when the event crosses one", () => {
    expect(
      editionDates(at("2027-02-28T17:00:00Z"), at("2027-03-02T17:00:00Z")),
    ).toBe("Feb 28\u2013Mar 2, 2027");
  });

  it("prints a one-day event as one day", () => {
    expect(
      editionDates(at("2027-02-20T14:00:00Z"), at("2027-02-20T22:00:00Z")),
    ).toBe("Feb 20, 2027");
  });

  it("is empty with no start date", () => {
    expect(editionDates(undefined, at("2027-02-22T17:00:00Z"))).toBe("");
  });
});
