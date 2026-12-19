import { PrefetchedPage } from "@/components/portal/PrefetchedPage";
import { load } from "@/lib/rpc/server";
import { toDate } from "@/lib/rpc/time";

import { HackathonService } from "@query/contract/gen/query/v1/hackathon_pb";
import { TeamService } from "@query/contract/gen/query/v1/team_pb";

import SubmitPage from "./SubmitPage";

export const metadata = { title: "Submit project" };

const GRACE_MS = 12 * 60 * 60 * 1000;

export default async function Page({
  searchParams,
}: {
  searchParams: Promise<{ id?: string | string[] }>;
}) {
  const { id: rawId } = await searchParams;
  const urlId = typeof rawId === "string" ? rawId : "";
  return (
    <PrefetchedPage
      reads={async () => {
        const regs = (await load(HackathonService.method.myRegistrations, {}))
          .items;
        // The client picks the event named in the URL, else the first one
        // still open to submissions; read the same event it will ask about.
        const now = Date.now();
        const hackathonId =
          urlId ||
          (regs.find(
            (r) =>
              !r.hackathon?.endDate ||
              toDate(r.hackathon.endDate).getTime() + GRACE_MS >= now,
          )?.hackathonId ??
            "");
        if (!hackathonId) return;
        // Awaited, not streamed: the page draws its status line and the
        // filled form from these, so a read that lands after the HTML was
        // rendered made the browser hydrate a different tree (a hydration
        // mismatch, shown as "1 Issue" in development).
        await Promise.allSettled([
          load(TeamService.method.mySubmission, { hackathonId }),
          load(HackathonService.method.getById, { id: hackathonId }),
          load(TeamService.method.submissionWindow, { hackathonId }),
        ]);
      }}
    >
      <SubmitPage />
    </PrefetchedPage>
  );
}
