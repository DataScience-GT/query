"use client";

import { useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import {
  HACKATHON_CODE_MESSAGE,
  NOT_A_CLUB_CODE_MESSAGE,
  parseScannedCode,
} from "@/components/portal/club-checkin-code";
import { useEventCheckIn } from "@/components/portal/EventCheckIn";
import { PageHeader } from "@/components/portal/page/PageHeader";
import { PageLoading } from "@/components/portal/page/PageLoading";
import { Panel } from "@/components/portal/page/Panel";
import { useLoginRedirect } from "@/lib/use-login-redirect";
import { useSession } from "next-auth/react";

import { Alert } from "@query/ui/Alert";
import { body, btnPrimary, page, textLink } from "@query/ui/classes";

/**
 * Where a door QR lands: /checkin?code=<code>. Opening the link only shows a
 * confirm screen. The check-in happens when the person taps "Check in", never
 * on load, so a link that is shared or redirected to cannot check somebody in
 * to an event they are not at (or use up a seat on a capped one). Signed-out
 * visitors go through login first and come back here, code included. Closing
 * the result lands them on the Club page. Open to everyone signed in, member or
 * not.
 *
 * Nothing the member can call resolves a QR code to its event, so the screen
 * says "club event" rather than naming it. The event's title is in the result.
 */
export default function CheckinPage({ code }: { code: string }) {
  const { status } = useSession();
  const router = useRouter();
  useLoginRedirect(status);
  const [problem, setProblem] = useState<string | null>(null);

  const checkIn = useEventCheckIn({
    onResultClosed: (success) =>
      router.replace(success ? "/club" : "/club#checkin"),
  });
  const scanned = parseScannedCode(code);

  if (status !== "authenticated") return <PageLoading />;

  return (
    <main className={page}>
      {checkIn.modals}
      <PageHeader title="Club" />
      {scanned.kind === "club" ? (
        <Panel id="confirm-check-in" title="Club event check-in">
          <p className={`${body} max-w-xl`}>
            Check in only if you are at the event. This records your attendance.
          </p>
          <button
            type="button"
            disabled={checkIn.isChecking}
            onClick={() => setProblem(checkIn.checkInWithCode(code))}
            className={`${btnPrimary} mt-5 h-12 w-full`}
          >
            {checkIn.isChecking ? "Checking in…" : "Check in"}
          </button>
          {problem && (
            <Alert size={13} className="mt-3">
              {problem}
            </Alert>
          )}
        </Panel>
      ) : (
        <div className="max-w-xl space-y-4">
          <Alert>
            {scanned.kind === "hackathon"
              ? HACKATHON_CODE_MESSAGE
              : NOT_A_CLUB_CODE_MESSAGE}
          </Alert>
          <Link href="/club#checkin" className={`${textLink} min-h-11`}>
            Go to club check in
          </Link>
        </div>
      )}
    </main>
  );
}
