import { VENUE_TZ } from "@query/core";

// Pages that decide what "today" is have to agree with the backend, and the
// server runs in UTC.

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

/** Atlanta's calendar day at `now`, as YYYY-MM-DD. */
export const easternDay = (now: Date): string => easternDate.format(now);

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
