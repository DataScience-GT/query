import { describe, expect, it } from "vitest";

import type { ClubEvent } from "../club-events";
import {
  checkInStatus,
  defaultFilter,
  eventActions,
  eventDay,
  featuredEvent,
  filterEvents,
  orderEvents,
} from "../club-events";

// 10:00 AM in Atlanta on Friday, December 18, 2026.
const NOW = new Date("2026-12-18T15:00:00Z");

const event = (
  id: string,
  eventDate: string | null,
  overrides: Partial<ClubEvent> = {},
): ClubEvent => ({
  id,
  title: id,
  description: null,
  location: null,
  eventDate: eventDate ? new Date(eventDate) : null,
  qrCode: `qr-${id}`,
  checkInEnabled: true,
  currentCheckIns: 0,
  maxCheckIns: null,
  ...overrides,
});

const TONIGHT = event("tonight", "2026-12-19T00:30:00Z"); // 7:30 PM Dec 18
const NEXT_WEEK = event("next-week", "2026-12-25T17:00:00Z");
const LATER = event("later", "2027-01-15T17:00:00Z");
const YESTERDAY = event("yesterday", "2026-12-17T23:00:00Z"); // 6 PM Dec 17
const LAST_MONTH = event("last-month", "2026-11-12T22:00:00Z");

describe("checkInStatus", () => {
  it("follows the switch while the door can still admit people", () => {
    expect(checkInStatus(TONIGHT, NOW)).toBe("open");
    expect(
      checkInStatus(
        event("e", "2026-12-19T00:30:00Z", { checkInEnabled: false }),
        NOW,
      ),
    ).toBe("closed");
  });

  it("still follows the switch for an event that started under a day ago", () => {
    expect(checkInStatus(YESTERDAY, NOW)).toBe("open");
  });

  it("calls an event ended once 24 hours have passed, even with the switch on", () => {
    // The server refuses check-in after 24 hours whatever the switch says.
    expect(LAST_MONTH.checkInEnabled).toBe(true);
    expect(checkInStatus(LAST_MONTH, NOW)).toBe("ended");
  });

  it("treats an event with no date by its switch", () => {
    expect(checkInStatus(event("e", null), NOW)).toBe("open");
  });
});

describe("eventDay", () => {
  it("compares venue calendar days, not instants", () => {
    // 7:30 PM Dec 18 in Atlanta is already Dec 19 in UTC.
    expect(eventDay(TONIGHT, NOW)).toBe("today");
    expect(eventDay(NEXT_WEEK, NOW)).toBe("later");
    expect(eventDay(YESTERDAY, NOW)).toBe("earlier");
  });

  it("puts a dateless event with the earlier ones", () => {
    expect(eventDay(event("e", null), NOW)).toBe("earlier");
  });
});

describe("orderEvents", () => {
  it("lists upcoming soonest first and earlier newest first", () => {
    const { upcoming, earlier } = orderEvents(
      [LAST_MONTH, LATER, YESTERDAY, TONIGHT, NEXT_WEEK],
      NOW,
    );
    expect(upcoming.map((e) => e.id)).toEqual([
      "tonight",
      "next-week",
      "later",
    ]);
    expect(earlier.map((e) => e.id)).toEqual(["yesterday", "last-month"]);
  });
});

describe("featuredEvent", () => {
  it("is today's event when there is one", () => {
    const { upcoming } = orderEvents([NEXT_WEEK, TONIGHT, LAST_MONTH], NOW);
    expect(featuredEvent(upcoming, NOW)).toEqual({
      event: TONIGHT,
      isToday: true,
    });
  });

  it("is the soonest later event when nothing is on today", () => {
    const { upcoming } = orderEvents([LATER, NEXT_WEEK, YESTERDAY], NOW);
    expect(featuredEvent(upcoming, NOW)).toEqual({
      event: NEXT_WEEK,
      isToday: false,
    });
  });

  it("prefers today's event with its door open", () => {
    const morning = event("morning", "2026-12-18T13:00:00Z", {
      checkInEnabled: false,
    });
    const { upcoming } = orderEvents([morning, TONIGHT], NOW);
    expect(featuredEvent(upcoming, NOW)?.event.id).toBe("tonight");
  });

  it("is nothing when every event is over", () => {
    const { upcoming } = orderEvents([YESTERDAY, LAST_MONTH], NOW);
    expect(featuredEvent(upcoming, NOW)).toBeNull();
  });
});

describe("filterEvents and defaultFilter", () => {
  const all = [LAST_MONTH, NEXT_WEEK, YESTERDAY, TONIGHT];

  it("shows upcoming, earlier, or both with upcoming first", () => {
    expect(filterEvents(all, "upcoming", NOW).map((e) => e.id)).toEqual([
      "tonight",
      "next-week",
    ]);
    expect(filterEvents(all, "earlier", NOW).map((e) => e.id)).toEqual([
      "yesterday",
      "last-month",
    ]);
    expect(filterEvents(all, "all", NOW).map((e) => e.id)).toEqual([
      "tonight",
      "next-week",
      "yesterday",
      "last-month",
    ]);
  });

  it("opens on upcoming only when there is something upcoming", () => {
    expect(defaultFilter(all, NOW)).toBe("upcoming");
    expect(defaultFilter([YESTERDAY, LAST_MONTH], NOW)).toBe("all");
    expect(defaultFilter([], NOW)).toBe("all");
  });
});

describe("eventActions", () => {
  it("shows the code while the door is open", () => {
    expect(eventActions("open", { attendanceHere: false })).toEqual({
      primary: "qr",
      menu: ["attendance", "close", "edit", "delete"],
    });
  });

  it("opens the door first when it is closed", () => {
    expect(eventActions("closed", { attendanceHere: false })).toEqual({
      primary: "open",
      menu: ["attendance", "qr", "edit", "delete"],
    });
  });

  it("offers the list, not the door, once the event has ended", () => {
    const ended = eventActions("ended", { attendanceHere: false });
    expect(ended.primary).toBe("attendance");
    expect(ended.menu).toEqual(["edit", "delete"]);
  });

  it("leaves the list out on the page that already shows it", () => {
    expect(eventActions("open", { attendanceHere: true }).menu).toEqual([
      "close",
      "edit",
      "delete",
    ]);
    expect(eventActions("ended", { attendanceHere: true }).primary).toBeNull();
  });

  it("never offers to open the door of an ended event", () => {
    for (const here of [true, false]) {
      const { primary, menu } = eventActions("ended", { attendanceHere: here });
      expect([primary, ...menu]).not.toContain("open");
      expect([primary, ...menu]).not.toContain("qr");
    }
  });
});
