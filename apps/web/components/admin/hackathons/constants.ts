import type { DateLike } from "@/lib/rpc/time";
import { hackathonStatus } from "@/lib/hackathon-status";
import { toDate } from "@/lib/rpc/time";
import { venueFormat } from "@/lib/venue-time";

import type { Tone } from "@query/ui/classes";

/**
 * Label and tone of an edition's status, in the words the rest of the portal
 * uses (lib/hackathon-status), so the list, the edition page and judging all
 * say "Live" and "Registration open". Only a draft differs: nobody but staff
 * ever sees one, and staff know it as a draft.
 */
export function editionStatus(status: string): { label: string; tone: Tone } {
  if (status === "draft") return { label: "Draft", tone: "neutral" };
  return hackathonStatus(status);
}

/**
 * An edition's dates for a meta line: "Feb 20–22, 2027" when it stays in one
 * month, "Feb 28–Mar 2, 2027" when it does not. Venue calendar, so the server
 * and the browser print the same text.
 */
export function editionDates(
  start: DateLike | undefined,
  end: DateLike | undefined,
) {
  if (!start) return "";
  const day = { month: "short", day: "numeric" } as const;
  const first = venueFormat(start, day);
  const year = venueFormat(start, { year: "numeric" });
  if (!end) return `${first}, ${year}`;
  const last = venueFormat(end, day);
  if (first === last) return `${first}, ${year}`;
  const sameMonth =
    venueFormat(start, { month: "short" }) ===
    venueFormat(end, { month: "short" });
  const tail = sameMonth ? venueFormat(end, { day: "numeric" }) : last;
  return `${first}\u2013${tail}, ${year}`;
}

const plural = (n: number, unit: string) => `${n} ${unit}${n === 1 ? "" : "s"}`;

/** "7 days", "3 hours", "12 minutes": the gap between two times, rounded down. */
function span(ms: number) {
  const minutes = Math.floor(ms / 60_000);
  if (minutes < 1) return "less than a minute";
  if (minutes < 60) return plural(minutes, "minute");
  const hours = Math.floor(minutes / 60);
  if (hours < 48) return plural(hours, "hour");
  return plural(Math.floor(hours / 24), "day");
}

/**
 * One muted line about the registration deadline, so the deadline is written
 * once (in its field) and this only says what it means: when sign-ups stop or
 * stopped. Red is for errors, so a passed deadline is not red.
 */
export function deadlineNote(
  deadline: Date | null,
  now: Date,
  registrationOpen: boolean,
): string {
  if (!deadline) return "No deadline set.";
  const gap = deadline.getTime() - now.getTime();
  if (gap <= 0) return `Closed ${span(-gap)} ago.`;
  return registrationOpen
    ? `Closes in ${span(gap)}.`
    : `Deadline in ${span(gap)}.`;
}

/**
 * The browser's time zone, e.g. "America/New_York". Date inputs on the
 * hackathon forms are read in it, so the forms name it rather than leave the
 * organizer to guess which clock a bare "9:00 AM" is on.
 */
export function localTimeZone() {
  return Intl.DateTimeFormat().resolvedOptions().timeZone;
}

/**
 * Comma-separated text to the array the API stores, or null when empty.
 *
 * Judge assignment matches these strings exactly, so entries are trimmed and
 * blanks dropped — a stray ", " would otherwise become a track no project can
 * ever be matched against.
 */
export function splitList(value: string): string[] | null {
  const items = value
    .split(",")
    .map((item) => item.trim())
    .filter(Boolean);
  return items.length > 0 ? items : null;
}

export function toInputDate(d: DateLike) {
  const dt = toDate(d);
  // Adjust for timezone offset to keep local time in the YYYY-MM-DDTHH:mm format
  const offset = dt.getTimezoneOffset() * 60000;
  return new Date(dt.getTime() - offset).toISOString().slice(0, 16);
}
