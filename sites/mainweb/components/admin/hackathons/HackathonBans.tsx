"use client";

import { useState } from "react";
import { trpc } from "@/lib/trpc";
import { venueFormat } from "@/lib/venue-time";
import { READ_ONLY_TITLE, useReadOnly } from "@/lib/use-portal-context";
import { Alert } from "@query/ui/Alert";
import {
  body,
  btnDanger,
  btnSecondary,
  fieldHint,
  meta,
  sectionRule,
  sectionTitle,
} from "@query/ui/classes";
import { EmptyState } from "@query/ui/EmptyState";
import { FormInput } from "@query/ui/FormInput";
import { Skeleton } from "@query/ui/Skeleton";
import { confirmDialog } from "@query/ui/ConfirmDialog";

/**
 * People barred from hackathons. A ban stops registering, the interest list,
 * teams, submitting and applying to judge; club membership is untouched. It
 * is keyed by email, so it also covers an account they create later.
 */
export function HackathonBans() {
  const utils = trpc.useUtils();
  const readOnly = useReadOnly();
  const [email, setEmail] = useState("");
  const [reason, setReason] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);

  const bans = trpc.hackathon.listBans.useQuery();

  const ban = trpc.hackathon.banFromHackathons.useMutation({
    onSuccess: (_row, vars) => {
      setError(null);
      setNotice(`${vars.email} can no longer take part in hackathons.`);
      setEmail("");
      setReason("");
      utils.hackathon.listBans.invalidate();
    },
    onError: (e) => {
      setNotice(null);
      setError(e.message);
    },
  });

  const lift = trpc.hackathon.liftHackathonBan.useMutation({
    onSuccess: (_res, vars) => {
      setError(null);
      setNotice(`Ban lifted for ${vars.email}.`);
      utils.hackathon.listBans.invalidate();
    },
    onError: (e) => {
      setNotice(null);
      setError(e.message);
    },
  });

  const canBan =
    !readOnly &&
    !ban.isPending &&
    email.trim().length > 3 &&
    reason.trim().length >= 3;

  return (
    <section className={`mt-16 ${sectionRule}`}>
      <h2 className={sectionTitle}>Banned from hackathons</h2>
      <p className={`mt-2 max-w-2xl ${body}`}>
        A ban stops someone registering, joining the interest list, forming or
        joining a team, submitting and applying to judge. Their club membership
        is not affected. It applies to the email address, including accounts
        they make later.
      </p>

      <form
        className="mt-6 grid max-w-2xl grid-cols-1 gap-4 sm:grid-cols-[1fr_1.4fr_auto] sm:items-end"
        onSubmit={async (e) => {
          e.preventDefault();
          if (!canBan) return;
          if (
            !await confirmDialog(
              `Ban ${email.trim()} from all hackathons? They will be refused at registration, teams and submission.`,
            )
          )
            return;
          ban.mutate({ email: email.trim(), reason: reason.trim() });
        }}
      >
        <FormInput
          label="Email"
          id="ban-email"
          type="email"
          autoComplete="off"
          spellCheck={false}
          value={email}
          onChange={(e) => setEmail(e.target.value)}
          placeholder="name@gatech.edu"
        />
        <FormInput
          label="Reason"
          id="ban-reason"
          value={reason}
          onChange={(e) => setReason(e.target.value)}
          maxLength={500}
          placeholder="What happened, for the record"
        />
        <button
          type="submit"
          disabled={!canBan}
          title={readOnly ? READ_ONLY_TITLE : undefined}
          className={btnDanger}
        >
          {ban.isPending ? "Banning…" : "Ban"}
        </button>
      </form>
      <p className={fieldHint}>
        Staff see the reason. The person sees only that they can&apos;t take
        part.
      </p>

      {error && <Alert className="mt-4">{error}</Alert>}
      {notice && (
        <p role="status" className="mt-4 text-[15px] text-[var(--success)]">
          {notice}
        </p>
      )}

      <div className="mt-8">
        {bans.isLoading ? (
          <Skeleton className="h-20" />
        ) : bans.error ? (
          <Alert>The ban list didn&apos;t load. Reload the page to try again.</Alert>
        ) : !bans.data?.length ? (
          <EmptyState>Nobody is banned from hackathons.</EmptyState>
        ) : (
          <ul className="border-t border-[var(--border-subtle)]">
            {bans.data.map((b) => (
              <li
                key={b.id}
                className="flex flex-col gap-3 border-b border-[var(--border-subtle)] py-4 sm:flex-row sm:items-start sm:justify-between"
              >
                <div className="min-w-0">
                  <p className="text-[15px] font-semibold text-[var(--text-primary)] break-words">
                    {b.name ? `${b.name} · ` : ""}
                    {b.email}
                  </p>
                  <p className={`mt-1 ${body}`}>{b.reason}</p>
                  <p className={`mt-1 ${meta}`}>
                    Banned{" "}
                    {venueFormat(b.createdAt, {
                      month: "short",
                      day: "numeric",
                      year: "numeric",
                    })}
                    {b.bannedBy ? ` by ${b.bannedBy}` : ""}
                    {b.hasAccount ? "" : " · no account yet"}
                  </p>
                </div>
                <button
                  type="button"
                  disabled={readOnly || lift.isPending}
                  title={readOnly ? READ_ONLY_TITLE : undefined}
                  onClick={async () => {
                    if (
                      await confirmDialog(`Lift the hackathon ban for ${b.email}?`)
                    ) {
                      lift.mutate({ email: b.email });
                    }
                  }}
                  className={`${btnSecondary} shrink-0`}
                >
                  Lift ban
                </button>
              </li>
            ))}
          </ul>
        )}
      </div>
    </section>
  );
}
