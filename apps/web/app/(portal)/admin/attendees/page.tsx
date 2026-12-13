import { ClubEventService } from "@query/contract/gen/query/v1/club_event_pb";
import { PrefetchedPage } from "@/components/portal/PrefetchedPage";
import { prefetch } from "@/lib/rpc/server";
import AttendeesPage from "./AttendeesPage";

export const metadata = { title: "Club event attendees" };

export default function Page() {
  return (
    <PrefetchedPage
      reads={() => {
        prefetch(ClubEventService.method.listAll, {});
      }}
    >
      <AttendeesPage />
    </PrefetchedPage>
  );
}
