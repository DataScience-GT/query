import { HackathonService } from "@query/contract/gen/query/v1/hackathon_pb";
import { HackathonAdminService } from "@query/contract/gen/query/v1/hackathon_admin_pb";
import { HackathonCheckInService } from "@query/contract/gen/query/v1/hackathon_checkin_pb";
import { PrefetchedPage } from "@/components/portal/PrefetchedPage";
import { load, prefetch } from "@/lib/rpc/server";
import AdminHackathonsPage from "./AdminHackathonsPage";

export const metadata = { title: "Hackathons" };

export default function Page() {
  return (
    <PrefetchedPage
      reads={async () => {
        prefetch(HackathonAdminService.method.listBans, {});
        const all = await load(HackathonService.method.listAll, {});
        // Each card reads its hackathon's events.
        for (const { id: hackathonId } of all.items) {
          prefetch(HackathonCheckInService.method.getEvents, { hackathonId });
        }
      }}
    >
      <AdminHackathonsPage />
    </PrefetchedPage>
  );
}
