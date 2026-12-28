import { lastGood, publicClient, unreachable } from "@/lib/rpc/public";
import { toDate } from "@/lib/rpc/time";

import { PublicSiteService } from "@query/contract/gen/query/v1/public_site_pb";

export type BootcampSession = {
  id: string;
  title: string;
  eventDate: Date;
  bootcampWeek: number | null;
};

/**
 * The running semester's sessions, and which semester Go says that is. The term
 * is empty when Go did not say, and pages then name no semester.
 */
export async function loadBootcampSessions(): Promise<{
  term: string;
  sessions: BootcampSession[];
}> {
  try {
    const { items, term } = await lastGood("bootcamp sessions", () =>
      publicClient(PublicSiteService).bootcampSessions({}),
    );
    return {
      term,
      sessions: items.map((item) => ({
        id: item.id,
        title: item.title,
        eventDate: toDate(item.eventDate ?? 0),
        bootcampWeek: item.bootcampWeek ?? null,
      })),
    };
  } catch (error) {
    return unreachable(error, "bootcamp sessions", { term: "", sessions: [] });
  }
}
