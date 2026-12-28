import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { afterEach, describe, expect, it, vi } from "vitest";

import { eventDayPoll } from "../event-days";

const at = (iso: string) => timestampFromDate(new Date(iso));
// 10 PM Friday to 9 AM Saturday in Atlanta.
const events = [
  { startTime: at("2027-02-13T03:00:00Z"), endTime: at("2027-02-13T14:00:00Z") },
];

describe("eventDayPoll", () => {
  afterEach(() => {
    vi.useRealTimers();
  });

  it("polls on the venue days the schedule covers and the day before", () => {
    vi.useFakeTimers();
    for (const [now, expected] of [
      ["2027-02-11T04:59:00Z", false],
      ["2027-02-11T05:00:00Z", 60_000],
      ["2027-02-14T04:59:00Z", 60_000],
      ["2027-02-14T05:00:00Z", false],
    ] as const) {
      vi.setSystemTime(new Date(now));
      expect(eventDayPoll(events)).toBe(expected);
    }
    expect(eventDayPoll(undefined)).toBe(false);
  });
});
