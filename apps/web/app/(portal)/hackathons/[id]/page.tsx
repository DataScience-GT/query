import type { Metadata } from "next";
import { loadNextStepReads } from "@/components/hackathon/next-step-loads.server";
import { PrefetchedPage } from "@/components/portal/PrefetchedPage";
import { decodeHackathonParam } from "@/lib/hackathon-slug";
import { load } from "@/lib/rpc/server";

import { HackathonContentService } from "@query/contract/gen/query/v1/hackathon_content_pb";
import { HackathonService } from "@query/contract/gen/query/v1/hackathon_pb";

import HackathonDetailPage from "./HackathonDetailPage";

// The edition's name, which is also the page's h1 and the sidebar's "My ..."
// item. The page reads the same edition below, and `load` shares one request.
export async function generateMetadata({
  params,
}: {
  params: Promise<{ id: string }>;
}): Promise<Metadata> {
  const id = decodeHackathonParam((await params).id);
  const found = await load(HackathonService.method.getById, { id }).catch(
    () => null,
  );
  return { title: found?.name ?? "Hackathon" };
}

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
        // Awaited, not streamed: the status line, the announcements and the
        // submit button draw from these, so a read that landed after the HTML
        // was rendered would make the browser hydrate a different tree.
        await Promise.allSettled([
          load(HackathonContentService.method.listForMe, {
            hackathonId: found.id,
          }),
          loadNextStepReads(found, reg.registrationStatus),
        ]);
      }}
    >
      <HackathonDetailPage />
    </PrefetchedPage>
  );
}
