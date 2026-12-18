import type { DateLike } from "@/lib/rpc/time";
import { venueFormat } from "@/lib/venue-time";

// Newer ICU puts a narrow no-break space before AM/PM and older ICU a plain
// one, so the server and the browser could print different strings.
const plain = (text: string) => text.replaceAll("\u202f", " ");

/** "Mon" */
export const weekdayShort = (date: DateLike) =>
  venueFormat(date, { weekday: "short" });

/** "Dec" */
export const monthShort = (date: DateLike) =>
  venueFormat(date, { month: "short" });

/** "21" */
export const dayOfMonth = (date: DateLike) =>
  venueFormat(date, { day: "numeric" });

/** "6:00 PM" */
export const timeOfDay = (date: DateLike) =>
  plain(venueFormat(date, { hour: "numeric", minute: "2-digit" }));

/** "Thu · 6:00 PM" */
export const dayAndTime = (date: DateLike) =>
  `${weekdayShort(date)} · ${timeOfDay(date)}`;

/** "Dec 10 · 5:02 PM" */
export const dateAndTime = (date: DateLike) =>
  `${venueFormat(date, { month: "short", day: "numeric" })} · ${timeOfDay(date)}`;
