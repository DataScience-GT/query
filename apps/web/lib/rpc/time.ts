import { timestampDate } from "@bufbuild/protobuf/wkt";
import type { Timestamp } from "@bufbuild/protobuf/wkt";

/**
 * A moment as any layer of the portal holds it: a Date, an ISO string or epoch
 * milliseconds, or the protobuf Timestamp a Connect response carries.
 */
export type DateLike = Date | string | number | Timestamp;

/** The Date a DateLike names. An absent Timestamp field is `undefined`: guard it first. */
export function toDate(value: DateLike): Date {
  return typeof value === "object" && !(value instanceof Date)
    ? timestampDate(value)
    : new Date(value);
}
