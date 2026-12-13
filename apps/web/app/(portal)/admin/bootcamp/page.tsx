import { BootcampService } from "@query/contract/gen/query/v1/bootcamp_pb";
import { PrefetchedPage } from "@/components/portal/PrefetchedPage";
import { prefetch } from "@/lib/rpc/server";
import AdminBootcampPage from "./AdminBootcampPage";

export const metadata = { title: "Bootcamp" };

export default function Page() {
  return (
    <PrefetchedPage
      reads={() => {
        prefetch(BootcampService.method.attendance, {});
        prefetch(BootcampService.method.adminWorkshops, {});
      }}
    >
      <AdminBootcampPage />
    </PrefetchedPage>
  );
}
