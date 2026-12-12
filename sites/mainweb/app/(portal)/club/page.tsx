import { ClubEventService } from "@query/contract/gen/query/v1/club_event_pb";
import { MemberService } from "@query/contract/gen/query/v1/member_pb";
import { UserService } from "@query/contract/gen/query/v1/user_pb";
import { PrefetchedPage } from "@/components/portal/PrefetchedPage";
import { prefetch } from "@/lib/rpc/server";
import ClubPage from "./ClubPage";

export const metadata = { title: "Club" };

export default function Page() {
  return (
    <PrefetchedPage
      reads={() => {
        prefetch(UserService.method.me, {});
        prefetch(MemberService.method.checkStatus, {});
        prefetch(ClubEventService.method.myStats, {});
        prefetch(ClubEventService.method.myEvents, {});
        prefetch(ClubEventService.method.list, {});
        prefetch(MemberService.method.myPass, {});
      }}
    >
      <ClubPage />
    </PrefetchedPage>
  );
}
