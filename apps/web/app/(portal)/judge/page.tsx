import { PrefetchedPage } from "@/components/portal/PrefetchedPage";
import { load, prefetch } from "@/lib/rpc/server";

import { HackathonService } from "@query/contract/gen/query/v1/hackathon_pb";
import { JudgeService } from "@query/contract/gen/query/v1/judge_pb";
import { JudgingDeskService } from "@query/contract/gen/query/v1/judging_desk_pb";

import JudgePage from "./JudgePage";

export const metadata = { title: "Judging" };

export default function Page() {
  return (
    <PrefetchedPage
      reads={async () => {
        prefetch(JudgeService.method.myApplications, {});
        prefetch(HackathonService.method.list, { limit: 50 });
        // The page shows the judge's check-in pass, which lives in the desk
        // context of the edition isJudge names, so that one is read first.
        const judge = await load(JudgeService.method.isJudge, {});
        if (judge.isJudge && judge.hackathonId) {
          prefetch(JudgingDeskService.method.context, {
            hackathonId: judge.hackathonId,
          });
        }
      }}
    >
      <JudgePage />
    </PrefetchedPage>
  );
}
