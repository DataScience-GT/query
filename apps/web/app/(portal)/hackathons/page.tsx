import { HackathonService } from "@query/contract/gen/query/v1/hackathon_pb";
import { TeamService } from "@query/contract/gen/query/v1/team_pb";
import { PrefetchedPage } from "@/components/portal/PrefetchedPage";
import { prefetch } from "@/lib/rpc/server";
import HackathonsPage from "./HackathonsPage";

export const metadata = { title: "Hackathons" };

export default function Page() {
  return (
    <PrefetchedPage
      reads={() => {
        prefetch(HackathonService.method.list, {});
        prefetch(HackathonService.method.myRegistrations, {});
        prefetch(TeamService.method.myProjects, {});
      }}
    >
      <HackathonsPage />
    </PrefetchedPage>
  );
}
