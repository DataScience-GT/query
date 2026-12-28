import type { Timestamp } from "@bufbuild/protobuf/wkt";
import { toDate } from "@/lib/rpc/time";
import { venueDayNumber } from "@/lib/venue-time";

type Timed = { startTime?: Timestamp; endTime?: Timestamp };

/**
 * How often an open page re-reads during the event: every minute on a venue day
 * the schedule covers, otherwise never, because polling keeps the database awake.
 */
export function eventDayPoll(events: Timed[] | undefined): number | false {
  const today = venueDayNumber(new Date());
  const on = events?.some(
    (e) =>
      e.startTime &&
      e.endTime &&
      venueDayNumber(toDate(e.startTime)) <= today &&
      today <= venueDayNumber(toDate(e.endTime)),
  );
  return on ? 60_000 : false;
}
