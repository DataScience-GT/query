import { fromVenueInput, toVenueInput } from "@/lib/venue-time";

// Pages that decide what "today" is have to agree with the backend, and the
// server runs in UTC.

/** Atlanta's calendar day at `now`, as YYYY-MM-DD. */
export const easternDay = (now: Date): string => toVenueInput(now).slice(0, 10);

/** The instant Atlanta's current day began. */
export const startOfEasternDay = (now: Date): Date =>
  fromVenueInput(`${easternDay(now)}T00:00`);
