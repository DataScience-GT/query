import { PrefetchedPage } from "@/components/portal/PrefetchedPage";
import { prefetch } from "@/lib/rpc/server";

import { AdminService } from "@query/contract/gen/query/v1/admin_pb";
import { ClubEventService } from "@query/contract/gen/query/v1/club_event_pb";

import AnalyticsPage from "./AnalyticsPage";

export const metadata = { title: "Club growth" };

export default function Page() {
  return (
    <PrefetchedPage
      reads={() => {
        prefetch(AdminService.method.analyticsOverview, {});
        prefetch(AdminService.method.growth, {});
        // The attendance section opens on the term range.
        prefetch(ClubEventService.method.attendanceMetrics, { range: "term" });
      }}
    >
      <AnalyticsPage />
    </PrefetchedPage>
  );
}
