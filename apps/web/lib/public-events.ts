import { VENUE_TZ } from "./venue-time";

/**
 * Display rules shared by the public /events and /bootcamp pages. Club events
 * and bootcamp sessions are rows of one table; a session is the row with
 * `bootcamp_term` set, so /events filters on it being null and /bootcamp reads
 * one term of it.
 */

/** `2026-fall` is how a term is stored; nobody should have to read it that way. */
export function termLabel(term: string) {
  const [year, season] = term.split("-");
  if (!year || !season) return term;
  return `${season.charAt(0).toUpperCase()}${season.slice(1)} ${year}`;
}

/**
 * Fall is taught in person. Spring is the recordings of the fall before it, so
 * this is that fall for a spring term, and nothing for any other.
 */
export function recordingsFrom(term: string) {
  const [year, season] = term.split("-");
  return season === "spring" ? `${Number(year) - 1}-fall` : undefined;
}

/** What the public pages say about the bootcamp while a spring runs. */
export function recordingsNote(fall: string) {
  return `The ${termLabel(fall)} bootcamp recordings open one week at a time.`;
}

/** The pieces of a date a row lays out separately, in Atlanta time. */
export function eventDateParts(date: Date) {
  const part = (options: Intl.DateTimeFormatOptions) =>
    date.toLocaleString("en-US", { timeZone: VENUE_TZ, ...options });

  return {
    month: part({ month: "short" }),
    day: part({ day: "numeric" }),
    year: part({ year: "numeric" }),
    weekday: part({ weekday: "long" }),
    time: part({ hour: "numeric", minute: "2-digit", timeZoneName: "short" }),
  };
}

/** "Tuesday, 6:30 PM EDT" plus the place when there is one. */
export function eventWhenWhere(date: Date, location: string | null) {
  const { weekday, time } = eventDateParts(date);
  return `${weekday}, ${time}${location ? ` · ${location}` : ""}`;
}

/**
 * Sessions are titled "Bootcamp week 6: deep learning" in the portal. The page
 * already says "Week 6", so the prefix is dropped there rather than repeated.
 */
export function sessionTitle(title: string) {
  const stripped = title.replace(/^bootcamp\s+week\s+\d+\s*[:\-–—]\s*/i, "");
  if (!stripped) return title;
  return `${stripped.charAt(0).toUpperCase()}${stripped.slice(1)}`;
}

/**
 * Upcoming soonest first, past most recent first. `from` is the start of today
 * in Atlanta, so a session running this evening is still upcoming.
 */
export function splitByDay<T extends { eventDate: Date }>(rows: T[], from: Date) {
  const time = (row: T) => row.eventDate.getTime();
  return {
    upcoming: rows
      .filter((row) => time(row) >= from.getTime())
      .sort((a, b) => time(a) - time(b)),
    past: rows
      .filter((row) => time(row) < from.getTime())
      .sort((a, b) => time(b) - time(a)),
  };
}

/** The facts row at the top of /bootcamp while a spring runs. */
export function recordingsSummary(fall: string) {
  return [
    { label: "This spring", value: `${termLabel(fall)} recordings` },
    { label: "Pace", value: "One more week every week" },
    { label: "In person", value: "Every fall" },
  ];
}

/** One sentence on where the bootcamp stands when no session is coming up. */
export function bootcampBreakNote(termOver: boolean) {
  return termOver
    ? "This term's bootcamp has ended. The next one starts next term."
    : "Dates for this term are not posted yet.";
}

type SummarySession = { eventDate: Date };
const TBA = "To be announced";
/** The room is only shown in the portal, to people in the bootcamp. */
export const BOOTCAMP_ROOM_PUBLIC = "Shared once you join";

/**
 * The facts row at the top of /bootcamp, read off the posted sessions. The day
 * and time come from the session the date comes from, since officers can move
 * any one session. Once every posted session is behind us the row says so rather
 * than showing a date that has passed.
 */
export function bootcampSummary({
  upcoming,
  past,
}: {
  upcoming: SummarySession[];
  past: SummarySession[];
}) {
  const next = upcoming[0];
  if (next) {
    const { month, day, weekday, time } = eventDateParts(next.eventDate);
    return [
      {
        label: past.length > 0 ? "Next session" : "First session",
        value: `${month} ${day}`,
      },
      { label: "Time", value: `${weekday}, ${time}` },
      { label: "Room", value: BOOTCAMP_ROOM_PUBLIC },
    ];
  }

  const last = past[0];
  if (last) {
    const { month, day } = eventDateParts(last.eventDate);
    return [
      { label: "Last session", value: `${month} ${day}` },
      { label: "Status", value: "This term's sessions have ended" },
    ];
  }

  return [
    { label: "First session", value: TBA },
    { label: "Time", value: TBA },
    { label: "Room", value: BOOTCAMP_ROOM_PUBLIC },
  ];
}
