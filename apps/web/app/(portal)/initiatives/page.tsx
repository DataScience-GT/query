import { PrefetchedPage } from "@/components/portal/PrefetchedPage";
import { prefetch } from "@/lib/rpc/server";

import { InitiativeService } from "@query/contract/gen/query/v1/initiative_pb";
import { MemberService } from "@query/contract/gen/query/v1/member_pb";

import InitiativesPage from "./InitiativesPage";

export const metadata = { title: "Club projects" };

export default function Page() {
  return (
    <PrefetchedPage
      reads={() => {
        prefetch(InitiativeService.method.list, {});
        prefetch(InitiativeService.method.myApplications, {});
        prefetch(MemberService.method.checkStatus, {});
        prefetch(InitiativeService.method.myProposals, {});
      }}
    >
      <InitiativesPage />
    </PrefetchedPage>
  );
}
