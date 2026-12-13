import { ClubEventService } from "@query/contract/gen/query/v1/club_event_pb";
import { PrefetchedPage } from "@/components/portal/PrefetchedPage";
import { prefetch } from "@/lib/rpc/server";
import CheckinPage from "./CheckinPage";

export const metadata = { title: "Check in to an event" };

export default function Page() {
  return (
    <PrefetchedPage
      reads={() => {
        prefetch(ClubEventService.method.myStats, {});
      }}
    >
      <CheckinPage />
    </PrefetchedPage>
  );
}
