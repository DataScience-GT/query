import { JudgingAdminService } from "@query/contract/gen/query/v1/judging_admin_pb";
import { PrefetchedPage } from "@/components/portal/PrefetchedPage";
import { prefetch } from "@/lib/rpc/server";
import AdminEditionJudgingPage from "./AdminEditionJudgingPage";

export const metadata = { title: "Judging" };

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
