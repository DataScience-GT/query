import { JudgingDeskService } from "@query/contract/gen/query/v1/judging_desk_pb";
import { PrefetchedPage } from "@/components/portal/PrefetchedPage";
import { JudgeDesk } from "@/components/judge/JudgeDesk";
import { load, prefetch } from "@/lib/rpc/server";

export const metadata = { title: "Judging" };

// The judge desk for one edition, for a judge signed in with a portal account.
export default async function JudgeDeskPage({
  params,
}: {
  params: Promise<{ hackathonId: string }>;
}) {
  const { hackathonId } = await params;
  return (
    <PrefetchedPage
      reads={async () => {
        // The desk's panels wait on the context, so a member who has a desk
        // to open gets theirs now instead of after the page loads.
        const desk = await load(JudgingDeskService.method.context, {
          hackathonId,
        });
        if (desk.kind !== "member" || desk.needsName) return;
        prefetch(JudgingDeskService.method.announcements, { hackathonId });
        prefetch(JudgingDeskService.method.itinerary, { hackathonId });
        if (desk.challenges.length > 0) {
          prefetch(JudgingDeskService.method.projects, {
            hackathonId,
            hideJudged: true,
            inMyRoomOnly: true,
          });
        }
      }}
    >
      <JudgeDesk hackathonId={hackathonId} opened="member" />
    </PrefetchedPage>
  );
}
