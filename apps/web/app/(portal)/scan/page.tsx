import { HackathonService } from "@query/contract/gen/query/v1/hackathon_pb";
import { HackathonCheckInService } from "@query/contract/gen/query/v1/hackathon_checkin_pb";
import { PrefetchedPage } from "@/components/portal/PrefetchedPage";
import { load, prefetch } from "@/lib/rpc/server";
import ScanPage from "./ScanPage";

export const metadata = { title: "Check-in desk" };

export default function Page() {
  return (
    <PrefetchedPage
      reads={async () => {
        const list = await load(HackathonService.method.list, {});
        // With exactly one live edition the desk opens on it.
        const live = list.items.filter((h) => h.status === "in_progress");
        if (live.length === 1) {
          prefetch(HackathonCheckInService.method.getEvents, {
            hackathonId: live[0].id,
          });
        }
      }}
    >
      <ScanPage />
    </PrefetchedPage>
  );
}
