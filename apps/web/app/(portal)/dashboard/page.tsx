import { loadNextStepReads } from "@/components/hackathon/next-step-loads.server";
import { PrefetchedPage } from "@/components/portal/PrefetchedPage";
import { isWithinEditionDates } from "@/lib/hackathon-next-step";
import { load } from "@/lib/rpc/server";
import { toDate } from "@/lib/rpc/time";

import { ClubEventService } from "@query/contract/gen/query/v1/club_event_pb";
import { HackathonService } from "@query/contract/gen/query/v1/hackathon_pb";
import { UserService } from "@query/contract/gen/query/v1/user_pb";

import DashboardPage from "./DashboardPage";

export const metadata = { title: "Home" };

export default function Page() {
  return (
    <PrefetchedPage
      reads={async () => {
        // Awaited, not streamed: both panels draw from these, so a read that
        // landed after the HTML was rendered would make the browser hydrate a
        // different tree (a hydration mismatch, "1 Issue" in development). A
        // read that fails is left out and the page asks again in the browser.
        const [regs] = await Promise.all([
          load(HackathonService.method.myRegistrations, {}),
          Promise.allSettled([
            load(UserService.method.getPortalContext, {}),
            load(HackathonService.method.list, {}),
            load(ClubEventService.method.list, undefined),
          ]),
        ]);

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
        if (!latestReg?.hackathon) return;

        await loadNextStepReads(
          latestReg.hackathon,
          latestReg.registrationStatus,
        );
      }}
    >
      <DashboardPage />
    </PrefetchedPage>
  );
}
