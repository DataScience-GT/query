import { PrefetchedPage } from "@/components/portal/PrefetchedPage";
import { prefetch } from "@/lib/rpc/server";

import { InitiativeService } from "@query/contract/gen/query/v1/initiative_pb";

import LeadInitiativePage from "./LeadInitiativePage";

export const metadata = { title: "Project" };

export default function Page({ params }: { params: Promise<{ id: string }> }) {
  return (
    <PrefetchedPage
      reads={async () => {
        const { id } = await params;
        prefetch(InitiativeService.method.getById, { id });
      }}
    >
      <LeadInitiativePage params={params} />
    </PrefetchedPage>
  );
}
