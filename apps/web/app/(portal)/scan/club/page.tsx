import { PrefetchedPage } from "@/components/portal/PrefetchedPage";
import { prefetch } from "@/lib/rpc/server";

import { ClubEventService } from "@query/contract/gen/query/v1/club_event_pb";

import ClubScanPage from "./ClubScanPage";

export const metadata = { title: "Club door scanner" };

export default function Page() {
  return (
    <PrefetchedPage
      reads={() => {
        prefetch(ClubEventService.method.list, {});
      }}
    >
      <ClubScanPage />
    </PrefetchedPage>
  );
}
