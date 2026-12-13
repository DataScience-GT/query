import { redirect } from "next/navigation";
import { auth } from "@query/auth";
import { HackathonService } from "@query/contract/gen/query/v1/hackathon_pb";
import { VolunteerService } from "@query/contract/gen/query/v1/volunteer_pb";
import { PrefetchedPage } from "@/components/portal/PrefetchedPage";
import { decodeHackathonParam } from "@/lib/hackathon-slug";
import { load, prefetch } from "@/lib/rpc/server";
import VolunteerPage from "./VolunteerPage";

export const metadata = { title: "Volunteer" };

export default async function Page({
  params,
}: {
  params: Promise<{ id: string }>;
}) {
  const raw = (await params).id;
  const id = decodeHackathonParam(raw);

  // Signed out: sign in first and come straight back, so the link on the
  // public site works for someone with no session. Done here, on the server,
  // so the page never paints a form it would have to take away. A failed
  // session lookup throws to the error screen instead of looking signed out.
  if (!(await auth())?.user) {
    redirect(
      `/login?callbackUrl=${encodeURIComponent(`/hackathons/${raw}/volunteer`)}`,
    );
  }

  return (
    <PrefetchedPage
      reads={async () => {
        const found = await load(HackathonService.method.getById, { id });
        prefetch(VolunteerService.method.myApplication, {
          hackathonId: found.id,
        });
      }}
    >
      <VolunteerPage />
    </PrefetchedPage>
  );
}
