import { PrefetchedPage } from "@/components/portal/PrefetchedPage";
import { prefetch } from "@/lib/rpc/server";

import { BootcampService } from "@query/contract/gen/query/v1/bootcamp_pb";
import { MemberService } from "@query/contract/gen/query/v1/member_pb";

import BootcampPage from "./BootcampPage";

export const metadata = { title: "Bootcamp" };

export default function Page() {
  return (
    <PrefetchedPage
      reads={() => {
        prefetch(BootcampService.method.myProgress, {});
        prefetch(BootcampService.method.workshops, {});
        prefetch(MemberService.method.checkStatus, {});
      }}
    >
      <BootcampPage />
    </PrefetchedPage>
  );
}
