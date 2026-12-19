import { redirect } from "next/navigation";
import { parseScannedCode } from "@/components/portal/club-checkin-code";
import { PrefetchedPage } from "@/components/portal/PrefetchedPage";
import { prefetch } from "@/lib/rpc/server";

import { ClubEventService } from "@query/contract/gen/query/v1/club_event_pb";

import CheckinPage from "./CheckinPage";

export const metadata = { title: "Club" };

/**
 * Club check-in moved into the Club page. A bare /checkin goes there; with a
 * `?code=` (the link the door QR encodes) this page shows a confirm screen that
 * names the event, and the person's tap on "Check in" records the attendance,
 * then lands them on /club. The event preview is read here so the name ships
 * with the HTML.
 */
export default async function Page({
  searchParams,
}: {
  searchParams: Promise<{ [key: string]: string | string[] | undefined }>;
}) {
  const raw = (await searchParams).code;
  const code = (Array.isArray(raw) ? raw[0] : raw)?.trim();
  if (!code) redirect("/club#checkin");

  const scanned = parseScannedCode(code);
  return (
    <PrefetchedPage
      reads={() => {
        if (scanned.kind === "club") {
          prefetch(ClubEventService.method.previewCheckIn, {
            qrCode: scanned.code,
          });
        }
      }}
    >
      <CheckinPage code={code} />
    </PrefetchedPage>
  );
}
