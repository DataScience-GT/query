import { PrefetchedPage } from "@/components/portal/PrefetchedPage";
import { prefetch } from "@/lib/rpc/server";

import { ClubEventService } from "@query/contract/gen/query/v1/club_event_pb";

import AdminPage from "./AdminPage";

export const metadata = { title: "Club events" };

/** `?event=<id>` opens one event with its attendance; the list is the default. */
export default async function Page({
  searchParams,
}: {
  searchParams: Promise<{ [key: string]: string | string[] | undefined }>;
}) {
  const raw = (await searchParams).event;
  const eventId = (Array.isArray(raw) ? raw[0] : raw)?.trim() || undefined;
  // One clock for the server render and hydration of the time-sorted list.
  // oxlint-disable-next-line react/purity
  const serverNow = Date.now();
  return (
    <PrefetchedPage
      // Awaited, not streamed: the list renders a loading state while the read
      // is pending, so a read that lands mid-stream fails hydration.
      reads={() => prefetch(ClubEventService.method.listAll, {})}
    >
      <AdminPage eventId={eventId} serverNow={serverNow} />
    </PrefetchedPage>
  );
}
