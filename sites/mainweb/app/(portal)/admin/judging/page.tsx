import { HackathonService } from "@query/contract/gen/query/v1/hackathon_pb";
import { PrefetchedPage } from "@/components/portal/PrefetchedPage";
import { prefetch } from "@/lib/rpc/server";
import AdminJudgingPage from "./AdminJudgingPage";

export const metadata = { title: "Judging" };

export default function Page() {
  return (
    <PrefetchedPage
      reads={() => {
        prefetch(HackathonService.method.list, { limit: 50 });
      }}
    >
      <AdminJudgingPage />
    </PrefetchedPage>
  );
}
