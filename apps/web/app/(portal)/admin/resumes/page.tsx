import { ResumeService } from "@query/contract/gen/query/v1/resume_pb";
import { PrefetchedPage } from "@/components/portal/PrefetchedPage";
import { prefetch } from "@/lib/rpc/server";
import AdminResumesPage from "./AdminResumesPage";

export const metadata = { title: "Resume book" };

// The members scope, first page: what the page opens on.
const OPENING_LIST = { scope: "members", limit: 100, offset: 0 } as const;

export default function Page() {
  return (
    <PrefetchedPage
      reads={() => {
        prefetch(ResumeService.method.adminList, OPENING_LIST);
      }}
    >
      <AdminResumesPage />
    </PrefetchedPage>
  );
}
