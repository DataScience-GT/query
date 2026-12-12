import { ClubEventService } from "@query/contract/gen/query/v1/club_event_pb";
import { PrefetchedPage } from "@/components/portal/PrefetchedPage";
import { prefetch } from "@/lib/rpc/server";
import ClubScanPage from "./ClubScanPage";

export const metadata = { title: "Club attendance" };

export default function Page() {
  return (
    <PrefetchedPage
      reads={() => {
        prefetch(ClubEventService.method.list, {});
        // The metrics open on the term range.
        prefetch(ClubEventService.method.attendanceMetrics, { range: "term" });
      }}
    >
      <ClubScanPage />
    </PrefetchedPage>
  );
}
