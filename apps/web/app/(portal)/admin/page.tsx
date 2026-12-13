import { ClubEventService } from "@query/contract/gen/query/v1/club_event_pb";
import { PrefetchedPage } from "@/components/portal/PrefetchedPage";
import { prefetch } from "@/lib/rpc/server";
import AdminPage from "./AdminPage";

export const metadata = { title: "Club check-ins" };

export default function Page() {
  return (
    <PrefetchedPage
      reads={() => {
        prefetch(ClubEventService.method.listAll, {});
      }}
    >
      <AdminPage />
    </PrefetchedPage>
  );
}
