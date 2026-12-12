import { HackathonService } from "@query/contract/gen/query/v1/hackathon_pb";
import { TeamService } from "@query/contract/gen/query/v1/team_pb";
import { PrefetchedPage } from "@/components/portal/PrefetchedPage";
import { load, prefetch } from "@/lib/rpc/server";
import { toDate } from "@/lib/rpc/time";
import SubmitPage from "./SubmitPage";

export const metadata = { title: "Submit your project" };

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
        prefetch(HackathonService.method.myRegistrations, {});
        // The client picks the event named in the URL, else the first one
        // still open to submissions; read the same event it will ask about.
        let hackathonId = urlId;
        if (!hackathonId) {
          const regs = (await load(HackathonService.method.myRegistrations, {}))
            .items;
          const now = Date.now();
          hackathonId =
            regs.find(
              (r) =>
                !r.hackathon?.endDate ||
                toDate(r.hackathon.endDate).getTime() + GRACE_MS >= now,
            )?.hackathonId ?? "";
        }
        if (!hackathonId) return;
        prefetch(TeamService.method.mySubmission, { hackathonId });
        prefetch(HackathonService.method.getById, { id: hackathonId });
        prefetch(TeamService.method.submissionWindow, { hackathonId });
      }}
    >
      <SubmitPage />
    </PrefetchedPage>
  );
}
