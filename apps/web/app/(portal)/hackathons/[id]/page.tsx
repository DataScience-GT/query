import { HackathonService } from "@query/contract/gen/query/v1/hackathon_pb";
import { HackathonContentService } from "@query/contract/gen/query/v1/hackathon_content_pb";
import { PrefetchedPage } from "@/components/portal/PrefetchedPage";
import { decodeHackathonParam } from "@/lib/hackathon-slug";
import { nextStepReads } from "@/lib/next-step-reads.server";
import { load, prefetch } from "@/lib/rpc/server";
import HackathonDetailPage from "./HackathonDetailPage";

export const metadata = { title: "Hackathon" };

export default async function Page({
  params,
}: {
  params: Promise<{ id: string }>;
}) {
  const id = decodeHackathonParam((await params).id);
  return (
    <PrefetchedPage
      reads={async () => {
        // The page reads more for a registered hacker: announcements, and the
        // next-step queries their registration status enables.
        const [found, regs] = await Promise.all([
          load(HackathonService.method.getById, { id }),
          load(HackathonService.method.myRegistrations, {}),
        ]);
        const reg = regs.items.find((r) => r.hackathonId === found.id);
        if (!reg) return;
        prefetch(HackathonContentService.method.listForMe, {
          hackathonId: found.id,
        });
        nextStepReads(found, reg.registrationStatus);
      }}
    >
      <HackathonDetailPage />
    </PrefetchedPage>
  );
}
