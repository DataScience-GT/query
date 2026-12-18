import { venueDayNumber } from "@/lib/venue-time";

import { DAY } from "@query/core";

/** A club event as the admin list holds it. */
export type ClubEvent = {
  id: string;
  title: string;
  description: string | null;
  location: string | null;
  eventDate: Date | null;
  qrCode: string;
  checkInEnabled: boolean;
  currentCheckIns: number;
  maxCheckIns: number | null;
};

/**
 * What the door does for an event. The server stops admitting people 24 hours
 * after an event starts, whatever the switch says, so such an event is
 * "ended": showing its switch as open would promise a door that is shut.
 */
export type CheckInStatus = "open" | "closed" | "ended";

export const STATUS_LABEL: Record<CheckInStatus, string> = {
  open: "Check-in open",
  closed: "Check-in closed",
  ended: "Ended",
};

export function checkInStatus(
  event: Pick<ClubEvent, "eventDate" | "checkInEnabled">,
  now: Date,
): CheckInStatus {
  if (event.eventDate && event.eventDate.getTime() < now.getTime() - DAY) {
    return "ended";
  }
  return event.checkInEnabled ? "open" : "closed";
}

/** Whether an event is on the venue's calendar today, later, or earlier. */
export function eventDay(
  event: Pick<ClubEvent, "eventDate">,
  now: Date,
): "today" | "later" | "earlier" {
  if (!event.eventDate) return "earlier";
  const day = venueDayNumber(event.eventDate);
  const today = venueDayNumber(now);
  return day === today ? "today" : day > today ? "later" : "earlier";
}

const time = (event: Pick<ClubEvent, "eventDate">) =>
  event.eventDate?.getTime() ?? 0;

/**
 * Upcoming events (today and later) soonest first, then earlier ones newest
 * first: what a staff member reaches for is near the top either way.
 */
export function orderEvents(events: ClubEvent[], now: Date) {
  const upcoming = events
    .filter((e) => eventDay(e, now) !== "earlier")
    .sort((a, b) => time(a) - time(b));
  const earlier = events
    .filter((e) => eventDay(e, now) === "earlier")
    .sort((a, b) => time(b) - time(a));
  return { upcoming, earlier };
}

/**
 * The event to put first: one happening today (the one with its door open
 * first, else the next to start, else the last that started), otherwise the
 * soonest one on a later day. Nothing when there is neither.
 */
export function featuredEvent(
  upcoming: ClubEvent[],
  now: Date,
): { event: ClubEvent; isToday: boolean } | null {
  const today = upcoming.filter((e) => eventDay(e, now) === "today");
  if (today.length > 0) {
    const event =
      today.find((e) => checkInStatus(e, now) === "open") ??
      today.find((e) => time(e) >= now.getTime()) ??
      today[today.length - 1]!;
    return { event, isToday: true };
  }
  const next = upcoming[0];
  return next ? { event: next, isToday: false } : null;
}

export type EventFilter = "upcoming" | "earlier" | "all";

/** The list a filter shows, upcoming first when it shows both. */
export function filterEvents(
  events: ClubEvent[],
  filter: EventFilter,
  now: Date,
) {
  const { upcoming, earlier } = orderEvents(events, now);
  if (filter === "upcoming") return upcoming;
  if (filter === "earlier") return earlier;
  return [...upcoming, ...earlier];
}

/**
 * The filter the page opens on when the visitor has not picked one: upcoming
 * events if there are any, else everything.
 */
export function defaultFilter(events: ClubEvent[], now: Date): EventFilter {
  return events.some((e) => eventDay(e, now) !== "earlier")
    ? "upcoming"
    : "all";
}

export type EventAction =
  "qr" | "open" | "close" | "attendance" | "edit" | "delete";

/**
 * What an event offers: one `primary` step chosen by where its door stands,
 * and the rest in a "More" menu. The step is the likeliest next one: show the
 * code while people are arriving, open the door before they do, read the list
 * once it is over. `attendanceHere` is true on the page that already lists who
 * came, so the list needs no button there.
 */
export function eventActions(
  status: CheckInStatus,
  { attendanceHere }: { attendanceHere: boolean },
): { primary: EventAction | null; menu: EventAction[] } {
  const attendance: EventAction[] = attendanceHere ? [] : ["attendance"];
  if (status === "open") {
    return {
      primary: "qr",
      menu: [...attendance, "close", "edit", "delete"],
    };
  }
  if (status === "closed") {
    return {
      primary: "open",
      menu: [...attendance, "qr", "edit", "delete"],
    };
  }
  return {
    primary: attendanceHere ? null : "attendance",
    menu: ["edit", "delete"],
  };
}
