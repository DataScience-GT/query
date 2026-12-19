"use client";

import { useState } from "react";
import { errorText } from "@/lib/rpc/errors";
import { READ_ONLY_TITLE, useReadOnly } from "@/lib/use-portal-context";
import {
  createConnectQueryKey,
  useMutation,
  useQuery,
} from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";

import { ClubEventService } from "@query/contract/gen/query/v1/club_event_pb";
import {
  body,
  btnPrimary,
  btnSecondary,
  input,
  label,
  meta,
  sectionRule,
} from "@query/ui/classes";
import { EmptyState } from "@query/ui/EmptyState";

import { QRScannerModal } from "./QRScannerModal";

type Outcome = {
  ok: boolean;
  message: string;
  warning?: string;
};

/** Officer-side check-in for one club event: scan a member pass, or type an email. */
export function ClubScannerTab({ eventId }: { eventId: string }) {
  const queryClient = useQueryClient();
  const readOnly = useReadOnly();
  const [scanning, setScanning] = useState(false);
  const [busy, setBusy] = useState(false);
  const [email, setEmail] = useState("");
  const [outcome, setOutcome] = useState<Outcome | null>(null);

  const roster = useQuery(ClubEventService.method.attendees, { eventId });
  const refresh = () =>
    queryClient.invalidateQueries({
      queryKey: createConnectQueryKey({
        schema: ClubEventService.method.attendees,
        input: { eventId },
        cardinality: undefined,
      }),
    });

  const scanPass = useMutation(ClubEventService.method.scanMemberPass, {
    onSuccess: async (r) => {
      setOutcome({
        ok: true,
        message: `${r.name} checked in.`,
        warning: r.membershipActive ? undefined : "Membership is not active.",
      });
      await refresh();
    },
    onError: (e) => setOutcome({ ok: false, message: errorText(e) }),
    onSettled: () => setBusy(false),
  });

  const manual = useMutation(ClubEventService.method.manualCheckIn, {
    onSuccess: async (r) => {
      setEmail("");
      setOutcome({
        ok: true,
        message: `${r.name} checked in.`,
        warning: r.isMember ? undefined : "Not a member yet.",
      });
      await refresh();
    },
    onError: (e) => setOutcome({ ok: false, message: errorText(e) }),
  });

  const remove = useMutation(ClubEventService.method.removeAttendance, {
    onSuccess: async () => {
      setOutcome({ ok: true, message: "Check-in removed." });
      await refresh();
    },
    onError: (e) => setOutcome({ ok: false, message: errorText(e) }),
  });

  const attendees = roster.data?.attendees ?? [];

  return (
    <div className="space-y-10">
      <section>
        <p className={`${body} max-w-lg`}>
          Scan the member pass from their portal, or check someone in by email.
        </p>

        <button
          type="button"
          onClick={() => {
            setOutcome(null);
            setScanning(true);
          }}
          disabled={readOnly || busy}
          title={readOnly ? READ_ONLY_TITLE : undefined}
          className={`${btnPrimary} mt-5 min-h-11`}
        >
          {busy ? "Checking in…" : "Scan member pass"}
        </button>

        <div className="mt-6 flex max-w-lg gap-2">
          <input
            type="email"
            autoComplete="email"
            spellCheck={false}
            value={email}
            onChange={(e) => setEmail(e.target.value)}
            onKeyDown={(e) => {
              if (
                e.key === "Enter" &&
                email.trim() &&
                !manual.isPending &&
                !readOnly
              ) {
                manual.mutate({ eventId, email: email.trim() });
              }
            }}
            placeholder="Or check in by email"
            aria-label="Check in by email"
            className={`${input} min-h-11 min-w-0 flex-1`}
          />
          <button
            type="button"
            onClick={() => manual.mutate({ eventId, email: email.trim() })}
            disabled={readOnly || manual.isPending || email.trim().length === 0}
            title={readOnly ? READ_ONLY_TITLE : undefined}
            className={`${btnSecondary} min-h-11 shrink-0`}
          >
            Check in
          </button>
        </div>

        {outcome && (
          <div
            role="status"
            className={`mt-6 max-w-lg rounded-[var(--radius-sm)] px-4 py-3 text-sm ${
              outcome.ok
                ? "bg-[var(--bg-secondary)] text-[var(--text-primary)]"
                : "bg-[var(--danger-glow)] text-[var(--danger)]"
            }`}
          >
            {outcome.message}
            {outcome.warning && (
              <span className="mt-1 block font-semibold text-[var(--warning)]">
                {outcome.warning}
              </span>
            )}
          </div>
        )}
      </section>

      <section className={sectionRule}>
        <p className={`${label} tabular-nums`}>
          Checked in ({roster.data?.matching ?? 0})
        </p>

        {attendees.length === 0 ? (
          <EmptyState title="Nobody has checked in yet" className="mt-2">
            Scanned passes and emailed check-ins appear here.
          </EmptyState>
        ) : (
          <ul className="mt-2 max-h-72 overflow-y-auto border-t border-[var(--border-subtle)]">
            {attendees.map((row) => (
              <li
                key={row.id}
                className="flex items-center justify-between gap-4 border-b border-[var(--border-subtle)] py-3"
              >
                <div className="min-w-0">
                  <p className="truncate text-[15px] text-[var(--text-primary)]">
                    {row.user?.name ?? row.user?.email ?? "Unknown"}
                  </p>
                  <p className={`${meta} truncate`}>
                    {row.user?.email} · {row.checkInMethod}
                  </p>
                </div>
                <button
                  type="button"
                  onClick={() =>
                    row.user && remove.mutate({ eventId, userId: row.user.id })
                  }
                  disabled={readOnly || remove.isPending}
                  title={readOnly ? READ_ONLY_TITLE : undefined}
                  className="inline-flex min-h-11 shrink-0 items-center rounded-[var(--radius-sm)] px-3 text-[13px] font-semibold text-[var(--danger)] transition-colors hover:bg-[var(--danger-glow)] disabled:cursor-not-allowed disabled:opacity-50"
                >
                  Remove
                </button>
              </li>
            ))}
          </ul>
        )}
      </section>

      {scanning && (
        <QRScannerModal
          onClose={() => setScanning(false)}
          onScan={(codes) => {
            const value = codes[0]?.rawValue;
            if (!value || busy) return;
            setBusy(true);
            setScanning(false);
            scanPass.mutate({ eventId, passCode: value });
          }}
        />
      )}
    </div>
  );
}
