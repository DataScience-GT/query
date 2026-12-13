import { AdminService } from "@query/contract/gen/query/v1/admin_pb";
import { PrefetchedPage } from "@/components/portal/PrefetchedPage";
import { prefetch } from "@/lib/rpc/server";
import AnalyticsPage from "./AnalyticsPage";

export const metadata = { title: "Club growth" };

export default function Page() {
  return (
    <PrefetchedPage
      reads={() => {
        prefetch(AdminService.method.analyticsOverview, {});
        prefetch(AdminService.method.hackathonLive, {});
        prefetch(AdminService.method.growth, {});
      }}
    >
      <AnalyticsPage />
    </PrefetchedPage>
  );
}
