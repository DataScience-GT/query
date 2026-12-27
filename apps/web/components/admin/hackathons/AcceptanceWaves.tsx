"use client";

import { useState } from "react";
import { MASS_EMAIL_BATCH } from "@/lib/email-limits";
import { errorText } from "@/lib/rpc/errors";
import { READ_ONLY_TITLE, useReadOnly } from "@/lib/use-portal-context";
import {
  createConnectQueryKey,
  useMutation,
  useQuery,
} from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";

import { HackathonAdminService } from "@query/contract/gen/query/v1/hackathon_admin_pb";
import { Alert } from "@query/ui/Alert";
import { body, btnInk, fieldLabel, input, itemTitle } from "@query/ui/classes";
import { confirmDialog } from "@query/ui/ConfirmDialog";
import { useEmailLimitDialog } from "@query/ui/EmailLimitDialog";

/**
 * Accept applicants in numbered waves: take the oldest N under review, accept
 * them, then mail that wave.
 *
 * Two calls rather than one. A send of hundreds can die inside a Cloud Run
 * request, and the wave must survive that, so accepting is committed first.
 * Pressing the button again accepts the next wave: an unfinished send is
 * finished from the table with Accept and email, which skips anyone already
 * emailed.
 */
export function AcceptanceWaves({ hackathonId }: { hackathonId: string }) {
  const queryClient = useQueryClient();
  const readOnly = useReadOnly();
  const [size, setSize] = useState("150");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [result, setResult] = useState<string | null>(null);
  const emailLimit = useEmailLimitDialog();

  const { data: status } = useQuery(HackathonAdminService.method.waveStatus, {
    hackathonId,
  });
  const acceptWave = useMutation(HackathonAdminService.method.acceptWave);
  const sendEmails = useMutation(
    HackathonAdminService.method.sendMassAcceptanceEmails,
  );

  const parsedSize = parseInt(size, 10);
  const validSize =
    Number.isFinite(parsedSize) &&
    parsedSize > 0 &&
    parsedSize <= MASS_EMAIL_BATCH;
  const pending = status?.pending ?? 0;
  const willTake = validSize ? Math.min(parsedSize, pending) : 0;

  const runWave = async () => {
    if (!validSize || willTake === 0) return;
    if (
      !(await confirmDialog(
        `Accept the ${willTake} oldest ${willTake === 1 ? "application" : "applications"} under review as wave ${status?.nextWave ?? 1} and email them?\n\nAcceptance emails cannot be unsent.`,
      ))
    )
      return;

    setBusy(true);
    setError(null);
    setResult(null);

    let accepted: { wave: number; accepted: number } | undefined;
    try {
      const wave = await acceptWave.mutateAsync({
        hackathonId,
        size: parsedSize,
      });

      if (wave.accepted === 0) {
        setResult(wave.message);
        return;
      }

      // Accepting is committed; the mail is the part that can run out.
      accepted = wave;
      setResult(`Wave ${wave.wave}: ${wave.accepted} accepted. Emailing them…`);

      const sent = await sendEmails.mutateAsync({
        hackathonId,
        participantIds: wave.participantIds,
      });

      if (sent.limited) emailLimit.show();
      setResult(
        `Wave ${wave.wave}: ${wave.accepted} accepted, ${sent.emailed} emailed.` +
          (sent.limited
            ? ` Paused at the email limit: ${sent.notEmailed} accepted but not emailed yet. In an hour, select them in the table below and use Accept and email. Anyone already emailed is skipped.`
            : "") +
          (!sent.limited && sent.notEmailed > 0
            ? `${sent.unreachable ? " Could not reach the mail server:" : ""} ${sent.notEmailed} accepted but not emailed yet. Later, select them in the table below and use Accept and email. Anyone already emailed is skipped.`
            : "") +
          (sent.failedEmails.length > 0
            ? ` Not delivered: ${sent.failedEmails.join(", ")}. To retry, select them in the table below and use Accept and email.`
            : ""),
      );
    } catch (e) {
      // Either way the button now offers the next wave, so say where this one is.
      // A failed accept may still have committed.
      setResult(
        accepted
          ? `Wave ${accepted.wave}: ${accepted.accepted} accepted, but the emails didn't all send. Select them below and use Accept and email.`
          : "Check the wave list before accepting again.",
      );
      setError(errorText(e) || "Wave failed");
    } finally {
      setBusy(false);
      queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: HackathonAdminService.method.waveStatus,
          input: { hackathonId },
          cardinality: undefined,
        }),
      });
      queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: HackathonAdminService.method.adminGetAttendees,
          cardinality: undefined,
        }),
      });
      queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: HackathonAdminService.method.adminApplicantSchools,
          cardinality: undefined,
        }),
      });
      queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: HackathonAdminService.method.analytics,
          input: { hackathonId },
          cardinality: undefined,
        }),
      });
    }
  };

  return (
    <section className="border-t border-[var(--border-subtle)] pt-6 lg:border-t-0 lg:pt-0">
      {emailLimit.dialog}
      <div className="flex flex-col gap-5">
        <div>
          <h2 className={itemTitle}>Acceptance waves</h2>
          <p className={`mt-1 max-w-md ${body}`}>
            Oldest first. Wave {status?.nextWave ?? 1} would accept{" "}
            <span className="font-semibold text-[var(--text-primary)] tabular-nums">
              {willTake}
            </span>{" "}
            of <span className="tabular-nums">{pending}</span> under review.
          </p>
        </div>

        <div className="flex flex-wrap items-end gap-3">
          <div>
            <label htmlFor="wave-size" className={fieldLabel}>
              Wave size
            </label>
            <input
              id="wave-size"
              type="number"
              min={1}
              max={MASS_EMAIL_BATCH}
              value={size}
              onChange={(e) => setSize(e.target.value)}
              className={`min-h-11 tabular-nums ${input.replace("w-full", "w-28")}`}
            />
          </div>
          <button
            type="button"
            onClick={runWave}
            disabled={readOnly || busy || !validSize || willTake === 0}
            title={readOnly ? READ_ONLY_TITLE : undefined}
            className={btnInk}
          >
            {busy
              ? "Working…"
              : pending === 0
                ? "Nothing under review"
                : `Accept and email wave ${status?.nextWave ?? 1}`}
          </button>
        </div>
      </div>

      {/* The bound is the mailer's per-call ceiling, kept below the sending
          account's daily quota so a wave cannot exhaust it and take sign-in
          codes down with it. A bigger wave is refused, not truncated. */}
      {!validSize && (
        <p className="mt-4 text-[13px] text-[var(--warning)]">
          Wave size must be between 1 and {MASS_EMAIL_BATCH}.
        </p>
      )}

      {(status?.waves.length ?? 0) > 0 && (
        <ul className="mt-6 max-w-xl">
          {status?.waves.map((wave) => (
            <li
              key={wave.wave}
              className="flex items-baseline justify-between gap-6 border-b border-[var(--border-subtle)] py-2 text-[14px]"
            >
              <span className="font-semibold text-[var(--text-primary)]">
                Wave {wave.wave}
              </span>
              <span className="text-[var(--text-muted)] tabular-nums">
                {wave.accepted} accepted · {wave.emailed} emailed
              </span>
            </li>
          ))}
        </ul>
      )}

      {result && (
        <p className="border-accent mt-4 border-l-2 pl-3 text-[15px] text-[var(--text-primary)]">
          {result}
        </p>
      )}
      {error && (
        <Alert rule className="mt-4">
          {error}
        </Alert>
      )}
    </section>
  );
}
