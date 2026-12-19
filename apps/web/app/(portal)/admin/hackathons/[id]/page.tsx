import type { Metadata } from "next";
import { PrefetchedPage } from "@/components/portal/PrefetchedPage";
import { decodeHackathonParam } from "@/lib/hackathon-slug";
import { load, prefetch } from "@/lib/rpc/server";

import { HackathonAdminService } from "@query/contract/gen/query/v1/hackathon_admin_pb";
import { HackathonService } from "@query/contract/gen/query/v1/hackathon_pb";

import AdminHackathonDashboard from "./AdminHackathonPage";

// The tab is named for the edition, as the page's h1 is. `load` shares the
// request's query client with the page below, so this is not a second fetch.
export async function generateMetadata({
  params,
}: {
  params: Promise<{ id: string }>;
}): Promise<Metadata> {
  const id = decodeHackathonParam((await params).id);
  try {
    const found = await load(HackathonService.method.getById, { id });
    return { title: found.name };
  } catch {
    return { title: "Hackathon" };
  }
}

// The Applications tab is what the dashboard opens on; a link to another tab
// carries it in the hash, which the server never sees, so that tab fetches for
// itself as before.
const PAGE_SIZE = 50;

export default async function Page({
  params,
}: {
  params: Promise<{ id: string }>;
}) {
  const id = decodeHackathonParam((await params).id);
  return (
    <PrefetchedPage
      reads={async () => {
        const found = await load(HackathonService.method.getById, { id });
        const hackathonId = found.id;
        const { status } = found;
        // The page asks again by the id it resolved the slug to.
        if (hackathonId !== id) {
          prefetch(HackathonService.method.getById, { id: hackathonId });
        }
        prefetch(HackathonAdminService.method.adminGetAttendees, {
          hackathonId,
          limit: PAGE_SIZE,
          offset: 0,
        });
        prefetch(HackathonAdminService.method.analytics, { hackathonId });
        // The Applications tab shows the interest list for an announced
        // edition and the acceptance waves for any other.
        if (status !== "announced") {
          prefetch(HackathonAdminService.method.waveStatus, { hackathonId });
        }
        if (
          status === "announced" ||
          status === "open" ||
          status === "in_progress"
        ) {
          prefetch(HackathonService.method.registrationOpenEmailStatus, {
            hackathonId,
          });
        }
      }}
    >
      <AdminHackathonDashboard />
    </PrefetchedPage>
  );
}
