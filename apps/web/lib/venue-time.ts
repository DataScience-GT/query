import type { DateLike } from "@/lib/rpc/time";
import { toDate } from "@/lib/rpc/time";

import { DAY, VENUE_TZ } from "@query/core";

// Portal pages render on the server and again in the browser. A date printed
// or compared in the runtime's own zone comes out differently in the two (Cloud
// Run is UTC), which is a hydration mismatch, and shows a remote hacker the
// wrong day. Events run in Atlanta, so every date the portal prints and every
// "is it today" test is on the venue's calendar, in one locale.
export { VENUE_TZ };

// Built on first use, not on import: the first Intl.DateTimeFormat with a time
// zone costs about 25 ms in a browser, and the portal navigation imports this.
const formats = new Map<string, Intl.DateTimeFormat>();

function formatter(options: Intl.DateTimeFormatOptions) {
  const key = JSON.stringify(options);
  let format = formats.get(key);
  if (!format) {
    format = new Intl.DateTimeFormat("en-US", {
      ...options,
      timeZone: VENUE_TZ,
    });
    formats.set(key, format);
  }
  return format;
}

/**
 * The date in en-US on the venue's calendar. No options gives "11/6/2026",
 * what `toLocaleDateString()` prints for a visitor in the US.
 */
export function venueFormat(
  value: DateLike,
  options: Intl.DateTimeFormatOptions = {},
): string {
  return formatter(options).format(toDate(value));
}

/** The venue's date as "Nov 6, 2026". */
export function venueDate(value: DateLike): string {
  return venueFormat(value, {
    month: "short",
    day: "numeric",
    year: "numeric",
  });
}

/** Year, month (1-12) and day of the month on the venue's calendar. */
export function venueParts(value: DateLike) {
  const found = { year: 0, month: 0, day: 0 };
  for (const part of formatter({
    year: "numeric",
    month: "numeric",
    day: "numeric",
  }).formatToParts(toDate(value))) {
    if (part.type === "year" || part.type === "month" || part.type === "day") {
      found[part.type] = Number(part.value);
    }
  }
  return found;
}

/**
 * Which calendar day it is at the venue, as a whole number that goes up by one
 * a day. Subtract to count days, compare to ask "is it the same day".
 */
export function venueDayNumber(value: DateLike): number {
  const { year, month, day } = venueParts(value);
  return Date.UTC(year, month - 1, day) / DAY;
}

/** A `datetime-local` value holding the venue's wall-clock time. */
export function toVenueInput(value: DateLike): string {
  const parts: Partial<Record<Intl.DateTimeFormatPartTypes, string>> = {};
  for (const part of formatter({
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
    hourCycle: "h23",
  }).formatToParts(toDate(value))) {
    parts[part.type] = part.value;
  }
  const { year, month, day, hour, minute } = parts;
  return `${year}-${month}-${day}T${hour}:${minute}`;
}

/**
 * The instant a `datetime-local` value names on the venue's clock. Both Eastern
 * offsets are tried, so it holds either side of a DST change. A time the spring
 * change skips reads as an hour later. An empty or unreadable value gives an
 * invalid date, as `new Date` does.
 */
export function fromVenueInput(value: string): Date {
  const daylight = new Date(value && `${value}-04:00`);
  if (Number.isNaN(daylight.getTime())) return daylight;
  const standard = new Date(`${value}-05:00`);
  return toVenueInput(daylight) === value ? daylight : standard;
}

// Newer ICU puts a narrow no-break space before AM/PM and older ICU a plain
// one, so the server and the browser could print different strings. Times are
// printed with the plain one always.
const plain = (text: string) => text.replaceAll("\u202f", " ");

/** The time of day on the venue's clock: "6:00 PM". */
export function venueTime(value: DateLike): string {
  return plain(venueFormat(value, { hour: "numeric", minute: "2-digit" }));
}

/** When an event happens, on the venue's clock: "Mon, Dec 21, 11:51 AM". */
export function eventWhen(value: DateLike): string {
  return plain(
    venueFormat(value, {
      weekday: "short",
      month: "short",
      day: "numeric",
      hour: "numeric",
      minute: "2-digit",
    }),
  );
}

/** A day and time written out: "Friday, January 1, 11:51 AM". */
export function longWhen(value: DateLike): string {
  const day = venueFormat(value, {
    weekday: "long",
    month: "long",
    day: "numeric",
  });
  return `${day}, ${venueTime(value)}`;
}

/** A day without its year, on the venue's calendar: "January 19". */
export function monthDay(value: DateLike): string {
  return venueFormat(value, { month: "long", day: "numeric" });
}

/** A date written out in full, on the venue's calendar: "October 19, 2027". */
export function longDate(value: DateLike): string {
  return venueFormat(value, { month: "long", day: "numeric", year: "numeric" });
}
