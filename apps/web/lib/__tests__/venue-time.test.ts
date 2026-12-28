import { afterEach, describe, expect, it, vi } from "vitest";

import {
  eventWhen,
  fromVenueInput,
  longDate,
  toVenueInput,
  venueDate,
  venueDayNumber,
  venueFormat,
  venueParts,
  venueTime,
} from "../venue-time";

// 2026-11-06 03:30 UTC is still the evening of the 5th in Atlanta, the
// morning of the 6th in Auckland and the afternoon of the 5th in Los Angeles.
const LATE_NIGHT_UTC = new Date("2026-11-06T03:30:00Z");

describe("venue datetime-local values", () => {
  afterEach(() => {
    vi.unstubAllEnvs();
  });

  it("reads and writes Atlanta time whatever the laptop's zone, in winter and summer", () => {
    vi.stubEnv("TZ", "Asia/Kolkata");
    for (const [typed, instant] of [
      ["2027-01-15T18:00", "2027-01-15T23:00:00.000Z"],
      ["2027-07-15T18:00", "2027-07-15T22:00:00.000Z"],
      ["2027-01-15T00:00", "2027-01-15T05:00:00.000Z"],
    ] as const) {
      expect(fromVenueInput(typed).toISOString()).toBe(instant);
      expect(toVenueInput(instant)).toBe(typed);
    }
  });
});

describe("venueFormat", () => {
  it("prints the venue's day, not the runtime's", () => {
    expect(
      venueFormat(LATE_NIGHT_UTC, { month: "short", day: "numeric" }),
    ).toBe("Nov 5");
  });

  it("defaults to the numeric en-US date", () => {
    expect(venueFormat(LATE_NIGHT_UTC)).toBe("11/5/2026");
  });

  it("takes strings and timestamps", () => {
    expect(venueFormat("2026-11-06T03:30:00Z")).toBe("11/5/2026");
    expect(venueFormat(LATE_NIGHT_UTC.getTime())).toBe("11/5/2026");
  });

  it("follows daylight saving", () => {
    const hour = { hour: "numeric", minute: "2-digit" } as const;
    expect(venueFormat("2026-07-01T16:00:00Z", hour)).toBe("12:00 PM");
    expect(venueFormat("2026-12-01T16:00:00Z", hour)).toBe("11:00 AM");
  });
});

describe("venueDate", () => {
  it("prints the venue's day with a short month and the year", () => {
    expect(venueDate(LATE_NIGHT_UTC)).toBe("Nov 5, 2026");
    expect(venueDate("2027-01-01T04:59:00Z")).toBe("Dec 31, 2026");
  });
});

describe("venueParts", () => {
  it("splits the venue's date", () => {
    expect(venueParts(LATE_NIGHT_UTC)).toEqual({
      year: 2026,
      month: 11,
      day: 5,
    });
  });

  it("rolls the year at the venue's midnight", () => {
    expect(venueParts("2027-01-01T04:59:00Z").year).toBe(2026);
    expect(venueParts("2027-01-01T05:00:00Z").year).toBe(2027);
  });
});

describe("venueDayNumber", () => {
  it("is the same all day at the venue and steps at its midnight", () => {
    const before = venueDayNumber("2026-11-06T04:59:00Z");
    const after = venueDayNumber("2026-11-06T05:00:00Z");
    expect(after - before).toBe(1);
    expect(venueDayNumber("2026-11-06T23:00:00Z")).toBe(after);
  });

  it("counts whole days across a month and a clock change", () => {
    expect(
      venueDayNumber("2026-11-08T12:00:00Z") -
        venueDayNumber("2026-10-31T12:00:00Z"),
    ).toBe(8);
  });
});

describe("venueTime", () => {
  it("prints the time on the venue's clock", () => {
    expect(venueTime("2026-12-21T16:51:00Z")).toBe("11:51 AM");
    expect(venueTime("2026-07-01T16:00:00Z")).toBe("12:00 PM");
    expect(venueTime(LATE_NIGHT_UTC)).toBe("10:30 PM");
  });

  it("uses a plain space before AM/PM whichever ICU the runtime has", () => {
    expect(venueTime("2026-12-21T16:51:00Z")).not.toContain("\u202f");
  });
});

describe("eventWhen", () => {
  it("prints weekday, date and time on the venue's clock", () => {
    expect(eventWhen("2026-12-21T16:51:00Z")).toBe("Mon, Dec 21, 11:51 AM");
    expect(eventWhen("2026-07-01T16:00:00Z")).toBe("Wed, Jul 1, 12:00 PM");
  });

  it("prints the venue's day, not the runtime's", () => {
    expect(eventWhen(LATE_NIGHT_UTC)).toBe("Thu, Nov 5, 10:30 PM");
  });

  it("takes timestamps and uses a plain space before AM or PM", () => {
    const printed = eventWhen(new Date("2026-12-21T16:51:00Z").getTime());
    expect(printed).toBe("Mon, Dec 21, 11:51 AM");
    expect(printed).not.toContain("\u202f");
  });
});

describe("longDate", () => {
  it("writes the month out in full", () => {
    expect(longDate("2027-10-19T16:00:00Z")).toBe("October 19, 2027");
  });

  it("prints the venue's day, not the runtime's", () => {
    expect(longDate("2027-10-19T03:00:00Z")).toBe("October 18, 2027");
    expect(longDate("2027-01-01T04:59:00Z")).toBe("December 31, 2026");
  });
});
