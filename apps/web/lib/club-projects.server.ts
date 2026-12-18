import { publicClient, unreachable } from "@/lib/rpc/public";

import { PublicSiteService } from "@query/contract/gen/query/v1/public_site_pb";

import type { ClubProjectCard } from "./club-projects";

export async function loadClubProjects(): Promise<ClubProjectCard[]> {
  try {
    const { items } = await publicClient(PublicSiteService).clubProjects({});
    return items.map((item) => ({
      id: item.id,
      slug: item.slug,
      name: item.name,
      status: item.status as ClubProjectCard["status"],
      leadName: item.leadName ?? null,
      summary: item.summary,
      tech: item.tech,
      repoUrl: item.repoUrl ?? null,
      joinUrl: item.joinUrl ?? null,
      capacityNote: item.capacityNote ?? null,
      term: item.term ?? null,
      initiativeId: item.initiativeId ?? null,
      sortOrder: item.sortOrder,
    }));
  } catch (error) {
    return unreachable(error, "club projects", []);
  }
}
