import { SubteamService } from "@query/contract/gen/query/v1/subteam_pb";
import { PrefetchedPage } from "@/components/portal/PrefetchedPage";
import { prefetch } from "@/lib/rpc/server";
import AdminSubteamsPage from "./AdminSubteamsPage";

export const metadata = { title: "Subteams" };

export default function Page() {
  return (
    <PrefetchedPage
      reads={() => {
        prefetch(SubteamService.method.adminList, {});
      }}
    >
      <AdminSubteamsPage />
    </PrefetchedPage>
  );
}
