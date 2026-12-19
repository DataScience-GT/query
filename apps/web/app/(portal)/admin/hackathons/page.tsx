import { PrefetchedPage } from "@/components/portal/PrefetchedPage";
import { load, prefetch } from "@/lib/rpc/server";

import { HackathonAdminService } from "@query/contract/gen/query/v1/hackathon_admin_pb";
import { HackathonCheckInService } from "@query/contract/gen/query/v1/hackathon_checkin_pb";
import { HackathonService } from "@query/contract/gen/query/v1/hackathon_pb";

import AdminHackathonsPage from "./AdminHackathonsPage";

export const metadata = { title: "Hackathons" };

export default function Page() {
  return (
    <PrefetchedPage
      // Awaited, not streamed: the cards render a loading state while a read is
      // pending, so a read that lands mid-stream fails hydration.
      reads={async () => {
        const bans = prefetch(HackathonAdminService.method.listBans, {});
        const all = await load(HackathonService.method.listAll, {});
        // Each card reads its hackathon's events.
        await Promise.all([
          bans,
          ...all.items.map(({ id: hackathonId }) =>
            prefetch(HackathonCheckInService.method.getEvents, { hackathonId }),
          ),
        ]);
      }}
    >
      <AdminHackathonsPage />
    </PrefetchedPage>
  );
}
