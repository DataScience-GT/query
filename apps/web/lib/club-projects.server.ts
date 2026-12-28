import { lastGood, publicClient, unreachable } from "@/lib/rpc/public";

import { PublicSiteService } from "@query/contract/gen/query/v1/public_site_pb";

import type { ClubProjectCard } from "./club-projects";
import { httpsUrl } from "./club-projects";

/**
 * The roster, the semester being prepared for (`2027-spring`) and whether it
 * takes applications. An empty term is a backend that knows nothing about
 * seasons, so it counts as open.
 */
export async function loadClubProjects(): Promise<{
  projects: ClubProjectCard[];
  term: string;
  open: boolean;
}> {
  try {
    const { items, term, open } = await lastGood("club projects", () =>
      publicClient(PublicSiteService).clubProjects({}),
    );
    const projects = items.map((item) => ({
      id: item.id,
      slug: item.slug,
      name: item.name,
      status: item.status as ClubProjectCard["status"],
      leadName: item.leadName ?? null,
      summary: item.summary,
      tech: item.tech,
      repoUrl: httpsUrl(item.repoUrl)?.href ?? null,
      joinUrl: item.joinUrl ?? null,
      capacityNote: item.capacityNote ?? null,
      term: item.term ?? null,
      initiativeId: item.initiativeId ?? null,
      sortOrder: item.sortOrder,
    }));
    return { projects, term, open: !term || open };
  } catch (error) {
    return unreachable(error, "club projects", {
      projects: [],
      term: "",
      open: true,
    });
  }
}
