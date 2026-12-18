"use client";

import { useEffect, useEffectEvent, useRef } from "react";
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
import { useLoginRedirect } from "@/lib/use-login-redirect";
import { useSession } from "next-auth/react";

import { Alert } from "@query/ui/Alert";
import { body, page, textLink } from "@query/ui/classes";

/**
 * Where a door QR lands: /checkin?code=<code>. Once the person is signed in
 * (they come back here after the login screen, code included) the code is
 * checked in, the result is shown, and closing it lands them on the Club page.
 * Open to everyone signed in, member or not.
 */
export default function CheckinPage({ code }: { code: string }) {
  const { status } = useSession();
  const router = useRouter();
  useLoginRedirect(status);

  const checkIn = useEventCheckIn({
    onResultClosed: (success) =>
      router.replace(success ? "/club" : "/club#checkin"),
  });
  const scanned = parseScannedCode(code);

  // One check-in per visit, whatever re-renders or Strict Mode does: the
  // server call is the thing being kept in step with this address.
  const started = useRef(false);
  const start = useEffectEvent(() => checkIn.checkInWithCode(code));
  const ready = status === "authenticated" && scanned.kind === "club";
  useEffect(() => {
    if (!ready || started.current) return;
    started.current = true;
    start();
  }, [ready]);

  if (status !== "authenticated") return <PageLoading />;

  return (
    <main className={page}>
      {checkIn.modals}
      <PageHeader
        title="Club"
        dek={scanned.kind === "club" ? "Recording your attendance." : undefined}
      />
      {scanned.kind === "club" ? (
        checkIn.isChecking && (
          <p role="status" className={body}>
            Checking you in…
          </p>
        )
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
