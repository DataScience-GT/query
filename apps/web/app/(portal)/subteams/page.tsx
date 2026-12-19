import { PrefetchedPage } from "@/components/portal/PrefetchedPage";
import { prefetch } from "@/lib/rpc/server";

import { MemberService } from "@query/contract/gen/query/v1/member_pb";
import { SubteamService } from "@query/contract/gen/query/v1/subteam_pb";

import SubteamsPage from "./SubteamsPage";

export const metadata = { title: "Subteams" };

export default function Page() {
  return (
    <PrefetchedPage
      reads={() => {
        prefetch(SubteamService.method.list, {});
        prefetch(SubteamService.method.myApplications, {});
        prefetch(MemberService.method.checkStatus, {});
      }}
    >
      <SubteamsPage />
    </PrefetchedPage>
  );
}
