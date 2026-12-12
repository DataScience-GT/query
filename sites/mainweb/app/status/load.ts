import type { Bucket, Day, Live, StatusSummary } from "@/lib/status";
import { publicClient } from "@/lib/rpc/public";
import { toDate } from "@/lib/rpc/time";
import { deriveStatus, fillBuckets, fillDays } from "@/lib/status";

import { StatusService } from "@query/contract/gen/query/v1/status_pb";

type StatusData = {
  generatedAt: number;
  live: Live;
  summary: StatusSummary;
  /** False when the history query failed; the charts then say so. */
  historyOk: boolean;
  hours: (Bucket | null)[];
  days: Day[];
};

/**
 * Everything /status renders, from Go's StatusService. Aggregates only. A
 * backend that cannot be reached gives an empty history and a Down status
 * rather than a failed page: that is what the page is for.
 */
export async function loadStatus(): Promise<StatusData> {
  const now = Date.now();
  try {
    const res = await publicClient(StatusService).summary({});
    const live: Live = {
      dbOk: res.live?.dbOk ?? false,
      dbMs: res.live?.dbMs ?? 0,
      checkedAt: res.live?.checkedAt
        ? toDate(res.live.checkedAt).getTime()
        : now,
    };
    const hours: Bucket[] = res.hours.map((b) => ({
      t: toDate(b.start ?? 0).getTime(),
      requests: b.requests,
      errors: b.errors,
      p95Ms: b.p95Ms,
      p99Ms: b.p99Ms ?? null,
      dbOk: b.dbOk,
      dbMs: b.dbMs,
    }));
    const days: Day[] = res.days.map((d) => ({
      day: d.day,
      requests: d.requests,
      errors: d.errors,
      worstP95Ms: d.worstP95Ms,
      worstP99Ms: d.worstP99Ms ?? null,
      minutesWithData: d.minutesWithData,
      minutesDbDown: d.minutesDbDown,
      minutesUp: d.minutesUp,
    }));
    return {
      generatedAt: now,
      live,
      summary: deriveStatus(live, hours, now),
      historyOk: res.historyOk,
      hours: fillBuckets(hours, now),
      days: fillDays(days, now),
    };
  } catch (error) {
    console.error("Failed to load status", error);
    const live: Live = { dbOk: false, dbMs: 0, checkedAt: now };
    return {
      generatedAt: now,
      live,
      summary: deriveStatus(live, [], now),
      historyOk: false,
      hours: fillBuckets([], now),
      days: fillDays([], now),
    };
  }
}
