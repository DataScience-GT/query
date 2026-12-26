import { PrefetchedPage } from "@/components/portal/PrefetchedPage";
import { prefetch } from "@/lib/rpc/server";

import { ClubProjectService } from "@query/contract/gen/query/v1/club_project_pb";
import { InitiativeService } from "@query/contract/gen/query/v1/initiative_pb";

import AdminInitiativesPage from "./AdminInitiativesPage";

export const metadata = { title: "Club projects" };

export default function Page() {
  return (
    <PrefetchedPage
      reads={() => {
        prefetch(InitiativeService.method.listLeaders, {});
        prefetch(InitiativeService.method.listProposals, {});
        prefetch(ClubProjectService.method.list, {});
      }}
    >
      <AdminInitiativesPage />
    </PrefetchedPage>
  );
}
