import { PrefetchedPage } from "@/components/portal/PrefetchedPage";
import { prefetch } from "@/lib/rpc/server";

import { BootcampService } from "@query/contract/gen/query/v1/bootcamp_pb";
import { ClubEventService } from "@query/contract/gen/query/v1/club_event_pb";
import { InitiativeService } from "@query/contract/gen/query/v1/initiative_pb";
import { MemberService } from "@query/contract/gen/query/v1/member_pb";
import { SubteamService } from "@query/contract/gen/query/v1/subteam_pb";

import ClubPage from "./ClubPage";

export const metadata = { title: "Club" };

export default function Page() {
  return (
    <PrefetchedPage
      // Awaited, not streamed: the panels render loading states while a read
      // is pending, so a read that lands mid-stream fails hydration.
      reads={() =>
        Promise.all([
          prefetch(MemberService.method.checkStatus, {}),
          prefetch(MemberService.method.myPass, {}),
          prefetch(ClubEventService.method.myStats, {}),
          prefetch(ClubEventService.method.myEvents, {}),
          prefetch(ClubEventService.method.list, {}),
          prefetch(BootcampService.method.myProgress, {}),
          prefetch(InitiativeService.method.myApplications, {}),
          prefetch(SubteamService.method.myApplications, {}),
        ]).then(() => undefined)
      }
    >
      <ClubPage />
    </PrefetchedPage>
  );
}
