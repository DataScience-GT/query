import { loadNextStepReads } from "@/components/hackathon/next-step-loads.server";
import { PrefetchedPage } from "@/components/portal/PrefetchedPage";
import { isWithinEditionDates } from "@/lib/hackathon-next-step";
import { portalNavSections } from "@/lib/portal-nav";
import { load } from "@/lib/rpc/server";
import { toDate } from "@/lib/rpc/time";

import { BootcampService } from "@query/contract/gen/query/v1/bootcamp_pb";
import { ClubEventService } from "@query/contract/gen/query/v1/club_event_pb";
import { HackathonService } from "@query/contract/gen/query/v1/hackathon_pb";
import { InitiativeService } from "@query/contract/gen/query/v1/initiative_pb";
import { MemberService } from "@query/contract/gen/query/v1/member_pb";
import { SubteamService } from "@query/contract/gen/query/v1/subteam_pb";
import { UserService } from "@query/contract/gen/query/v1/user_pb";

import DashboardPage from "./DashboardPage";

export const metadata = { title: "Home" };

export default function Page() {
  return (
    <PrefetchedPage
      reads={async () => {
        // Awaited, not streamed: the page draws from these, so a read that
        // landed after the HTML was rendered would make the browser hydrate a
        // different tree (a hydration mismatch, "1 Issue" in development). A
        // read that fails is left out and the page asks again in the browser.
        const [regs, portal] = await Promise.all([
          load(HackathonService.method.myRegistrations, {}),
          load(UserService.method.getPortalContext, {}).catch(() => undefined),
          load(HackathonService.method.list, {}).catch(() => undefined),
        ]);
        // The club reads are for people with a club side, as in the menu.
        const onClub = portalNavSections(portal, null, regs.items).some(
          (section) => section.id === "club",
        );
        const club = onClub
          ? Promise.allSettled([
              load(ClubEventService.method.list, undefined),
              load(ClubEventService.method.myStats, undefined),
              load(ClubEventService.method.myEvents, undefined),
              load(MemberService.method.myPass, undefined),
              load(BootcampService.method.myProgress, undefined),
              load(InitiativeService.method.myApplications, undefined),
              load(SubteamService.method.myApplications, undefined),
            ])
          : undefined;

        // The page reads up to four more queries for the registration whose
        // next step it shows. Work out which, the way the page does, and read
        // them now. A guess that misses costs only the prefetch.
        const now = new Date();
        const eventReg = regs.items.find(
          (r) =>
            (r.registrationStatus === "approved" ||
              r.registrationStatus === "checked_in") &&
            r.hackathon?.startDate &&
            r.hackathon.endDate &&
            r.hackathon.status !== "cancelled" &&
            isWithinEditionDates(
              {
                startDate: r.hackathon.startDate,
                endDate: r.hackathon.endDate,
              },
              now,
            ),
        );
        const latestReg =
          eventReg ??
          regs.items.find(
            (r) => !r.hackathon?.endDate || toDate(r.hackathon.endDate) >= now,
          );

        await Promise.all([
          club,
          latestReg?.hackathon &&
            loadNextStepReads(
              latestReg.hackathon,
              latestReg.registrationStatus,
            ),
        ]);
      }}
    >
      <DashboardPage />
    </PrefetchedPage>
  );
}
