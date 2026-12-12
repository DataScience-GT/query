import { HackathonService } from "@query/contract/gen/query/v1/hackathon_pb";
import { JudgeService } from "@query/contract/gen/query/v1/judge_pb";
import { PrefetchedPage } from "@/components/portal/PrefetchedPage";
import { prefetch } from "@/lib/rpc/server";
import JudgePage from "./JudgePage";

export const metadata = { title: "Judging" };

export default function Page() {
  return (
    <PrefetchedPage
      reads={() => {
        prefetch(JudgeService.method.isJudge, {});
        prefetch(JudgeService.method.myApplications, {});
        prefetch(HackathonService.method.list, { limit: 50 });
      }}
    >
      <JudgePage />
    </PrefetchedPage>
  );
}
