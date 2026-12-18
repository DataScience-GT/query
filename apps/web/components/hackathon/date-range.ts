import type { DateLike } from "@/lib/rpc/time";
import { venueDate, venueFormat, venueParts } from "@/lib/venue-time";

/**
 * An edition's days on the venue's calendar: "Dec 17, 2026" for a single day,
 * "Dec 17 – 19, 2026" inside one month, "Dec 30 – Jan 2, 2027" across months,
 * and both full dates across years. The venue's zone, not the viewer's, so the
 * days never shift.
 */
export function formatDateRange(start: DateLike, end: DateLike): string {
  const s = venueParts(start);
  const e = venueParts(end);
  const short = { month: "short", day: "numeric" } as const;
  if (s.month === e.month && s.year === e.year) {
    if (s.day === e.day) return venueDate(start);
    return `${venueFormat(start, short)} – ${e.day}, ${e.year}`;
  }
  if (s.year === e.year) {
    return `${venueFormat(start, short)} – ${venueFormat(end, short)}, ${e.year}`;
  }
  return `${venueDate(start)} – ${venueDate(end)}`;
}
