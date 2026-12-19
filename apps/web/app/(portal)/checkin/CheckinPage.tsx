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
import { errorText } from "@/lib/rpc/errors";
import { useLoginRedirect } from "@/lib/use-login-redirect";
import { eventWhen } from "@/lib/venue-time";
import { Code, ConnectError } from "@connectrpc/connect";
import { useQuery } from "@connectrpc/connect-query";
import { useSession } from "next-auth/react";

import { ClubEventService } from "@query/contract/gen/query/v1/club_event_pb";
import { Alert } from "@query/ui/Alert";
import {
  body,
  btnPrimary,
  btnSecondary,
  meta,
  page,
  textLink,
} from "@query/ui/classes";

/**
 * Where a door QR lands: /checkin?code=<code>. Opening the link only shows a
 * confirm screen that names the event (what, when, where). The check-in happens
 * when the person taps "Check in", never on load, so a link that is shared or
 * redirected to cannot check somebody in to an event they are not at (or use up
 * a seat on a capped one). Signed-out visitors go through login first and come
 * back here, code included. Closing the result lands them on the Club page.
 * Open to everyone signed in, member or not.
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
  const isClubCode = scanned.kind === "club";

  // The preview names the event and records nothing. Only a club code has one.
  const preview = useQuery(
    ClubEventService.method.previewCheckIn,
    { qrCode: scanned.kind === "club" ? scanned.code : "" },
    { enabled: status === "authenticated" && isClubCode },
  );

  if (status !== "authenticated") return <PageLoading />;
  if (isClubCode && preview.isPending) return <PageLoading />;

  // The server says a code is not a club event's: a malformed one, or one no
  // event holds. That is the same refusal as a code that never looked right.
  const notAClubCode =
    preview.error !== null &&
    [Code.NotFound, Code.InvalidArgument].includes(
      ConnectError.from(preview.error).code,
    );

  return (
    <main className={page}>
      {checkIn.modals}
      <PageHeader title="Club" />
      {isClubCode && preview.data ? (
        <Panel id="confirm-check-in" title={preview.data.name}>
          <p className="text-[15px] text-[var(--text-primary)]">
            {preview.data.startsAt ? eventWhen(preview.data.startsAt) : ""}
          </p>
          {preview.data.location && (
            <p className={`${meta} mt-1`}>{preview.data.location}</p>
          )}
          <p className={`${body} mt-4 max-w-xl`}>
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
      ) : isClubCode && !notAClubCode ? (
        <div className="flex max-w-xl flex-wrap items-center gap-3">
          <Alert>{errorText(preview.error)}</Alert>
          <button
            type="button"
            onClick={() => void preview.refetch()}
            className={`h-12 ${btnSecondary}`}
          >
            Try again
          </button>
        </div>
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
