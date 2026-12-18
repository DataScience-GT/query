"use client";

import { useState } from "react";
import { errorText } from "@/lib/rpc/errors";
import { READ_ONLY_TITLE, useReadOnly } from "@/lib/use-portal-context";
import { venueFormat } from "@/lib/venue-time";
import {
  createConnectQueryKey,
  useMutation,
  useQuery,
} from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";

import { HackathonAdminService } from "@query/contract/gen/query/v1/hackathon_admin_pb";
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
import { confirmDialog } from "@query/ui/ConfirmDialog";
import { EmptyState } from "@query/ui/EmptyState";
import { FormInput } from "@query/ui/FormInput";
import { Skeleton } from "@query/ui/Skeleton";

/**
 * People barred from hackathons. A ban stops registering, the interest list,
 * teams, submitting and applying to judge; club membership is untouched. It
 * is keyed by email, so it also covers an account they create later.
 */
export function HackathonBans() {
  const queryClient = useQueryClient();
  const readOnly = useReadOnly();
  const [email, setEmail] = useState("");
  const [reason, setReason] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  // The form is a rare tool, so it stays folded until asked for: the section is
  // mostly the list of who is banned.
  const [adding, setAdding] = useState(false);

  const bans = useQuery(HackathonAdminService.method.listBans);

  const ban = useMutation(HackathonAdminService.method.banFromHackathons, {
    onSuccess: (_row, vars) => {
      setError(null);
      setNotice(`${vars.email} can no longer take part in hackathons.`);
      setEmail("");
      setReason("");
      setAdding(false);
      queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: HackathonAdminService.method.listBans,
          cardinality: undefined,
        }),
      });
    },
    onError: (e) => {
      setNotice(null);
      setError(errorText(e));
    },
  });

  const lift = useMutation(HackathonAdminService.method.liftHackathonBan, {
    onSuccess: (_res, vars) => {
      setError(null);
      setNotice(`Ban lifted for ${vars.email}.`);
      queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: HackathonAdminService.method.listBans,
          cardinality: undefined,
        }),
      });
    },
    onError: (e) => {
      setNotice(null);
      setError(errorText(e));
    },
  });

  const canBan =
    !readOnly &&
    !ban.isPending &&
    email.trim().length > 3 &&
    reason.trim().length >= 3;

  return (
    <section className={`mt-16 ${sectionRule}`}>
      <div className="flex flex-col gap-4 sm:flex-row sm:items-start sm:justify-between">
        <div>
          <h2 className={sectionTitle}>
            Banned from hackathons
            {bans.data ? (
              <span className="ml-3 text-[var(--text-subtle)] tabular-nums">
                {bans.data.items.length}
              </span>
            ) : null}
          </h2>
          <p className={`mt-2 max-w-2xl ${body}`}>
            A ban stops someone registering, joining the interest list, forming
            or joining a team, submitting and applying to judge. It applies to
            the email address, including accounts they make later. It does not
            touch club membership.
          </p>
        </div>
        {!adding && (
          <button
            type="button"
            onClick={() => setAdding(true)}
            disabled={readOnly}
            title={readOnly ? READ_ONLY_TITLE : undefined}
            className={`${btnSecondary} shrink-0`}
          >
            Ban someone
          </button>
        )}
      </div>

      {adding && (
        <form
          className="mt-6 max-w-3xl border-l-2 border-[var(--border-medium)] pl-5"
          onSubmit={async (e) => {
            e.preventDefault();
            if (!canBan) return;
            if (
              !(await confirmDialog(
                `Ban ${email.trim()} from all hackathons? They will be refused at registration, teams and submission.`,
              ))
            )
              return;
            ban.mutate({ email: email.trim(), reason: reason.trim() });
          }}
        >
          <div className="grid grid-cols-1 gap-4 sm:grid-cols-[1fr_1.4fr]">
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
          </div>
          <p className={fieldHint}>
            Staff see the reason. The person sees only that they can&apos;t take
            part.
          </p>
          <div className="mt-4 flex flex-wrap items-center gap-3">
            {/* Disabled is the neutral button, not a dimmed red one: dark red
                on black reads as broken rather than waiting for input. */}
            <button
              type="submit"
              disabled={!canBan}
              title={readOnly ? READ_ONLY_TITLE : undefined}
              className={canBan ? btnDanger : btnSecondary}
            >
              {ban.isPending ? "Banning…" : "Ban"}
            </button>
            <button
              type="button"
              onClick={() => {
                setAdding(false);
                setEmail("");
                setReason("");
                setError(null);
              }}
              className={btnSecondary}
            >
              Cancel
            </button>
          </div>
        </form>
      )}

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
          <Alert>
            The ban list didn&apos;t load. Reload the page to try again.
          </Alert>
        ) : !bans.data?.items.length ? (
          <EmptyState>
            Nobody is banned from hackathons. Use Ban someone if that changes.
          </EmptyState>
        ) : (
          <ul className="border-t border-[var(--border-subtle)]">
            {bans.data.items.map((b) => (
              <li
                key={b.id}
                className="flex flex-col gap-3 border-b border-[var(--border-subtle)] py-4 sm:flex-row sm:items-start sm:justify-between"
              >
                <div className="min-w-0">
                  <p className="text-[15px] font-semibold break-words text-[var(--text-primary)]">
                    {b.name ? `${b.name} · ` : ""}
                    {b.email}
                  </p>
                  <p className={`mt-1 ${body}`}>{b.reason}</p>
                  <p className={`mt-1 ${meta}`}>
                    Banned{" "}
                    {b.createdAt &&
                      venueFormat(b.createdAt, {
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
                      await confirmDialog(
                        `Lift the hackathon ban for ${b.email}?`,
                      )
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
