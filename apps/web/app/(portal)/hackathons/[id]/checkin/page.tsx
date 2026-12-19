import { PrefetchedPage } from "@/components/portal/PrefetchedPage";
import { decodeHackathonParam } from "@/lib/hackathon-slug";
import { prefetch } from "@/lib/rpc/server";

import { HackathonService } from "@query/contract/gen/query/v1/hackathon_pb";

import CheckInPage from "./CheckInPage";

export const metadata = { title: "Hackathon check-in" };

export default async function Page({
  params,
}: {
  params: Promise<{ id: string }>;
}) {
  const id = decodeHackathonParam((await params).id);
  return (
    <PrefetchedPage
      reads={() => {
        prefetch(HackathonService.method.getById, { id });
      }}
    >
      <CheckInPage />
    </PrefetchedPage>
  );
}
