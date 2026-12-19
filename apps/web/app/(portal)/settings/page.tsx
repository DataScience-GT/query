import { PrefetchedPage } from "@/components/portal/PrefetchedPage";
import { prefetch } from "@/lib/rpc/server";

import { ResumeService } from "@query/contract/gen/query/v1/resume_pb";
import { UserService } from "@query/contract/gen/query/v1/user_pb";

import SettingsPage from "./SettingsPage";

export const metadata = { title: "Settings" };

export default function Page() {
  return (
    <PrefetchedPage
      reads={() => {
        prefetch(UserService.method.me, {});
        prefetch(ResumeService.method.me, {});
      }}
    >
      <SettingsPage />
    </PrefetchedPage>
  );
}
