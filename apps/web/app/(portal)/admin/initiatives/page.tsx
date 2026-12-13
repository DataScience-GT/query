import { InitiativeService } from "@query/contract/gen/query/v1/initiative_pb";
import { PrefetchedPage } from "@/components/portal/PrefetchedPage";
import { prefetch } from "@/lib/rpc/server";
import AdminInitiativesPage from "./AdminInitiativesPage";

export const metadata = { title: "Project leaders" };

export default function Page() {
  return (
    <PrefetchedPage
      reads={() => {
        prefetch(InitiativeService.method.listLeaders, {});
        prefetch(InitiativeService.method.listProposals, {});
      }}
    >
      <AdminInitiativesPage />
    </PrefetchedPage>
  );
}
