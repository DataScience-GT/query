import { PrefetchedPage } from "@/components/portal/PrefetchedPage";
import { isWithinEditionDates } from "@/lib/hackathon-next-step";
import { nextStepReads } from "@/lib/next-step-reads.server";
import { load, prefetch } from "@/lib/rpc/server";
import { toDate } from "@/lib/rpc/time";

import { HackathonService } from "@query/contract/gen/query/v1/hackathon_pb";
import { UserService } from "@query/contract/gen/query/v1/user_pb";

import DashboardPage from "./DashboardPage";

export const metadata = { title: "Dashboard" };

export default function Page() {
  return (
    <PrefetchedPage
      reads={async () => {
        prefetch(UserService.method.me, {});

        // The page reads up to four more queries for the registration whose
        // next step it shows. Work out which, the way the page does, and read
        // them now. A guess that misses costs only the prefetch.
        const [regs, context] = await Promise.all([
          load(HackathonService.method.myRegistrations, {}),
          load(UserService.method.getPortalContext, {}).catch(() => null),
        ]);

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
        const clubView = !eventReg && !!context?.member?.isMember;
        const latestReg =
          eventReg ??
          regs.items.find(
            (r) => !r.hackathon?.endDate || toDate(r.hackathon.endDate) >= now,
          );
        if (clubView || !latestReg?.hackathon) return;

        nextStepReads(latestReg.hackathon, latestReg.registrationStatus);
      }}
    >
      <DashboardPage />
    </PrefetchedPage>
  );
}
