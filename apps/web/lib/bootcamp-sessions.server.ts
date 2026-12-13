import { publicClient, unreachable } from "@/lib/rpc/public";
import { toDate } from "@/lib/rpc/time";

import { PublicSiteService } from "@query/contract/gen/query/v1/public_site_pb";

export type BootcampSession = {
  id: string;
  title: string;
  location: string | null;
  eventDate: Date;
  bootcampWeek: number | null;
};

export async function loadBootcampSessions(
  term: string,
): Promise<BootcampSession[]> {
  try {
    const { items } = await publicClient(PublicSiteService).bootcampSessions({
      term,
    });
    return items.map((item) => ({
      id: item.id,
      title: item.title,
      location: item.location ?? null,
      eventDate: toDate(item.eventDate ?? 0),
      bootcampWeek: item.bootcampWeek ?? null,
    }));
  } catch (error) {
    return unreachable(error, "bootcamp sessions", []);
  }
}
