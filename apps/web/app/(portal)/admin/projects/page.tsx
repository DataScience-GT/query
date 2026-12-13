import { HackathonService } from "@query/contract/gen/query/v1/hackathon_pb";
import { PrefetchedPage } from "@/components/portal/PrefetchedPage";
import { prefetch } from "@/lib/rpc/server";
import ProjectsPage from "./ProjectsPage";

export const metadata = { title: "Hackathon projects" };

export default function Page() {
  return (
    <PrefetchedPage
      reads={() => {
        prefetch(HackathonService.method.listAll, {});
      }}
    >
      <ProjectsPage />
    </PrefetchedPage>
  );
}
