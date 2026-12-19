import type { Metadata } from "next";
import { PrefetchedPage } from "@/components/portal/PrefetchedPage";
import { load, prefetch } from "@/lib/rpc/server";

import { HackathonService } from "@query/contract/gen/query/v1/hackathon_pb";
import { JudgingAdminService } from "@query/contract/gen/query/v1/judging_admin_pb";

import AdminEditionJudgingPage from "./AdminEditionJudgingPage";

// The tab is named for the edition, as the page's h1 is, so it is not the
// picker's "Judging" again. `load` shares the request's query client.
export async function generateMetadata({
  params,
}: {
  params: Promise<{ hackathonId: string }>;
}): Promise<Metadata> {
  const { hackathonId } = await params;
  try {
    const found = await load(HackathonService.method.getById, {
      id: hackathonId,
    });
    return { title: `${found.name} judging` };
  } catch {
    return { title: "Edition judging" };
  }
}

export default async function Page({
  params,
}: {
  params: Promise<{ hackathonId: string }>;
}) {
  const { hackathonId } = await params;
  return (
    <PrefetchedPage
      reads={() => {
        prefetch(JudgingAdminService.method.overview, { hackathonId });
        prefetch(JudgingAdminService.method.checklist, { hackathonId });
      }}
    >
      <AdminEditionJudgingPage />
    </PrefetchedPage>
  );
}
