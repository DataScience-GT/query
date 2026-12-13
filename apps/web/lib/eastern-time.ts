import { VENUE_TZ } from "@query/core";

// Pages that decide what "today" or "this term" is have to agree with the
// backend, and the server runs in UTC.

const easternDate = new Intl.DateTimeFormat("en-CA", {
  timeZone: VENUE_TZ,
  year: "numeric",
  month: "2-digit",
  day: "2-digit",
});
const easternHour = new Intl.DateTimeFormat("en-US", {
  timeZone: VENUE_TZ,
  hour: "numeric",
  hourCycle: "h23",
});

/**
 * The instant Atlanta's current day began. Found by trying both Eastern
 * offsets for today's date and keeping the one that reads 00:00 there, so it
 * holds on the 23- and 25-hour days around a DST change too (the switch is at
 * 2am, so midnight itself always exists exactly once).
 */
export function startOfEasternDay(now: Date): Date {
  const ymd = easternDate.format(now);
  const edt = new Date(`${ymd}T00:00:00-04:00`);
  const est = new Date(`${ymd}T00:00:00-05:00`);
  return (
    [edt, est].find(
      (candidate) =>
        easternDate.format(candidate) === ymd &&
        Number(easternHour.format(candidate)) === 0,
    ) ?? est
  );
}

// Year and month in Atlanta. The server runs in UTC, where 8pm Eastern on
// May 31 is already June and would file an evening purchase under fall.
const easternYearMonth = (date: Date) => {
  const parts = new Intl.DateTimeFormat("en-US", {
    timeZone: VENUE_TZ,
    year: "numeric",
    month: "numeric",
  }).formatToParts(date);
  const part = (type: "year" | "month") =>
    Number(parts.find((p) => p.type === type)?.value);
  return { year: part("year"), month: part("month") - 1 };
};

// Which bootcamp a purchase made today buys into. A membership is a year and
// a bootcamp is a semester, so they cannot share an expiry. Summer sells fall.
export const currentTerm = (now = new Date()) => {
  const { year, month } = easternYearMonth(now);
  return month <= 4 ? `${year}-spring` : `${year}-fall`;
};
