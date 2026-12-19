import { PrefetchedPage } from "@/components/portal/PrefetchedPage";
import { prefetch } from "@/lib/rpc/server";

import { AdminService } from "@query/contract/gen/query/v1/admin_pb";

import StaffPage from "./StaffPage";

export const metadata = { title: "Staff and roles" };

export default function Page() {
  return (
    <PrefetchedPage
      reads={() => {
        prefetch(AdminService.method.list, {});
      }}
    >
      <StaffPage />
    </PrefetchedPage>
  );
}
