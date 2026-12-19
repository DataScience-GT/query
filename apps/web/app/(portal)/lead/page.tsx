import { PrefetchedPage } from "@/components/portal/PrefetchedPage";
import { prefetch } from "@/lib/rpc/server";

import { InitiativeService } from "@query/contract/gen/query/v1/initiative_pb";

import LeadPage from "./LeadPage";

export const metadata = { title: "Projects you lead" };

export default function Page() {
  return (
    <PrefetchedPage
      reads={() => {
        prefetch(InitiativeService.method.listMine, {});
      }}
    >
      <LeadPage />
    </PrefetchedPage>
  );
}
