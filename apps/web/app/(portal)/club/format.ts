import type { DateLike } from "@/lib/rpc/time";
import { venueFormat, venueTime } from "@/lib/venue-time";

/** "Mon" */
export const weekdayShort = (date: DateLike) =>
  venueFormat(date, { weekday: "short" });

/** "Dec" */
export const monthShort = (date: DateLike) =>
  venueFormat(date, { month: "short" });

/** "21" */
export const dayOfMonth = (date: DateLike) =>
  venueFormat(date, { day: "numeric" });

/** "Monday, December 21": read out where the date tile is hidden from screen readers. */
export const fullDay = (date: DateLike) =>
  venueFormat(date, { weekday: "long", month: "long", day: "numeric" });

/** "December 21": the same, for a row that already prints the weekday. */
export const monthAndDay = (date: DateLike) =>
  venueFormat(date, { month: "long", day: "numeric" });

/** "Thu · 6:00 PM" */
export const dayAndTime = (date: DateLike) =>
  `${weekdayShort(date)} · ${venueTime(date)}`;

/** "Dec 10 · 5:02 PM" */
export const dateAndTime = (date: DateLike) =>
  `${venueFormat(date, { month: "short", day: "numeric" })} · ${venueTime(date)}`;
