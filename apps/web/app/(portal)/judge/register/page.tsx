import { PrefetchedPage } from "@/components/portal/PrefetchedPage";
import { prefetch } from "@/lib/rpc/server";

import { HackathonService } from "@query/contract/gen/query/v1/hackathon_pb";
import { JudgeService } from "@query/contract/gen/query/v1/judge_pb";

import JudgeRegisterPage from "./JudgeRegisterPage";

export const metadata = { title: "Judge registration" };

export default function Page() {
  return (
    <PrefetchedPage
      reads={() => {
        prefetch(HackathonService.method.list, {});
        prefetch(JudgeService.method.myApplications, {});
        prefetch(HackathonService.method.myRegistrations, {});
      }}
    >
      <JudgeRegisterPage />
    </PrefetchedPage>
  );
}
