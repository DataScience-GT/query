import { PrefetchedPage } from "@/components/portal/PrefetchedPage";
import { prefetch } from "@/lib/rpc/server";

import { InitiativeService } from "@query/contract/gen/query/v1/initiative_pb";
import { SemesterService } from "@query/contract/gen/query/v1/semester_pb";
import { SubteamService } from "@query/contract/gen/query/v1/subteam_pb";

import SemesterPage from "./SemesterPage";

export const metadata = { title: "Semester" };

export default function Page() {
  // One clock for the server render and hydration.
  // oxlint-disable-next-line react/purity
  const serverNow = Date.now();
  return (
    <PrefetchedPage
      reads={() => {
        prefetch(SemesterService.method.get, {});
        prefetch(SubteamService.method.adminList, {});
        prefetch(InitiativeService.method.listProposals, {});
      }}
    >
      <SemesterPage serverNow={serverNow} />
    </PrefetchedPage>
  );
}
