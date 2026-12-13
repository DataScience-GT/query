"use client";

import { useState } from "react";
import { READ_ONLY_TITLE, useReadOnly } from "@/lib/use-portal-context";
import { Alert } from "@query/ui/Alert";
import {
  adminPage,
  adminTitle,
  btnDanger,
  btnPrimary,
  btnSecondary,
  fieldLabel,
  input,
  itemTitle,
  label,
  meta,
  pageDek,
} from "@query/ui/classes";
import { FormInput } from "@query/ui/FormInput";
import { venueFormat } from "@/lib/venue-time";
import { confirmDialog } from "@query/ui/ConfirmDialog";
import { EmptyState } from "@query/ui/EmptyState";
import { UnlinkedPayments } from "./UnlinkedPayments";
import {
  useQuery,
  useMutation,
  createConnectQueryKey,
} from "@connectrpc/connect-query";
import { MemberService } from "@query/contract/gen/query/v1/member_pb";
import { useQueryClient } from "@tanstack/react-query";
import { errorText } from "@/lib/rpc/errors";

const HISTORY_ACTIONS: Record<string, string> = {
  joined: "Joined",
  renewed: "Renewed",
  expired: "Expired",
  cancelled: "Ended",
};

/**
 * Membership operations for staff.
 *
 * Cash at a table, a comped officer, a refund that has to be honoured — none of
 * these arrive through Stripe, and until now none had any path but SQL against
 * production. Every action here is audit-logged as critical.
 */
export default function AdminMembersPage() {
  const queryClient = useQueryClient();
  const readOnly = useReadOnly();

  const [query, setQuery] = useState("");
  const [searched, setSearched] = useState("");
  const [selected, setSelected] = useState<string | null>(null);
  const [months, setMonths] = useState(12);
  const [note, setNote] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);

  const results = useQuery(
    MemberService.method.adminSearch,
    { query: searched },
    { enabled: searched.length > 0 },
  );

  const history = useQuery(
    MemberService.method.adminHistory,
    { userId: selected ?? "" },
    { enabled: !!selected },
  );

  const refresh = () => {
    queryClient.invalidateQueries({
      queryKey: createConnectQueryKey({
        schema: MemberService.method.adminSearch,
        cardinality: undefined,
      }),
    });
    queryClient.invalidateQueries({
      queryKey: createConnectQueryKey({
        schema: MemberService.method.adminHistory,
        cardinality: undefined,
      }),
    });
  };

  const grant = useMutation(MemberService.method.adminGrant, {
    onSuccess: (result) => {
      setError(null);
      setNotice(
        `Done. Membership now ${result.isActive ? "runs to" : "ended"} ${result.membershipEndDate ? venueFormat(result.membershipEndDate) : "—"}.`,
      );
      setNote("");
      refresh();
    },
    onError: (e) => setError(errorText(e)),
  });

  const revoke = useMutation(MemberService.method.adminRevoke, {
    onSuccess: () => {
      setError(null);
      setNotice("Membership ended.");
      setNote("");
      refresh();
    },
    onError: (e) => setError(errorText(e)),
  });

  const busy = grant.isPending || revoke.isPending;
  const selectedRow = results.data?.items.find(
    (row) => row.userId === selected,
  );

  return (
    <div className={adminPage}>
      <h1 className={adminTitle}>Memberships</h1>
      <p className={pageDek}>
        Grant, extend or end a membership. Every change is recorded in the
        audit log and in the member&apos;s own history.
      </p>

      <section className="mt-10">
        <label htmlFor="member-search" className={fieldLabel}>
          Find someone by name or email
        </label>
        <div className="flex flex-col sm:flex-row gap-3">
          <input
            id="member-search"
            type="text"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter") setSearched(query.trim());
            }}
            placeholder="ada@gatech.edu"
            className={`${input} sm:flex-1`}
          />
          <button
            type="button"
            onClick={() => {
              setNotice(null);
              setError(null);
              setSearched(query.trim());
            }}
            disabled={!query.trim()}
            className={btnSecondary}
          >
            Search
          </button>
        </div>

        {searched && results.data?.items.length === 0 && (
          <p className="mt-3 text-[13px] text-[var(--warning)]">
            Nobody matches “{searched}”. They need to have signed in at least
            once.
          </p>
        )}

        {(results.data?.items.length ?? 0) > 0 && (
          <div className="mt-6 border-t border-[var(--border-subtle)] divide-y divide-[var(--border-subtle)]">
            {results.data?.items.map((row) => (
              <button
                key={row.userId}
                type="button"
                onClick={() => {
                  setSelected(row.userId);
                  setNotice(null);
                  setError(null);
                }}
                className={`w-full text-left py-3 px-3 border-l-2 transition-colors ${
                  selected === row.userId
                    ? "border-accent bg-[var(--bg-secondary)]"
                    : "border-transparent hover:bg-[var(--bg-secondary)]"
                }`}
              >
                <p className="text-[15px] font-semibold text-[var(--text-primary)]">
                  {row.name ||
                    `${row.firstName ?? ""} ${row.lastName ?? ""}`.trim() ||
                    "Unnamed account"}
                </p>
                <p className={meta}>
                  {row.email} ·{" "}
                  {row.isCurrentMember
                    ? `member until ${row.membershipEndDate && venueFormat(row.membershipEndDate)}`
                    : row.memberId
                      ? "lapsed"
                      : "not a member"}
                </p>
              </button>
            ))}
          </div>
        )}
      </section>

      {selectedRow && (
        <section className="mt-12 border-t border-[var(--border-subtle)] pt-8 space-y-6">
          <div>
            <h2 className={`${itemTitle} break-all`}>{selectedRow.email}</h2>
            <p className={`${meta} mt-1`}>
              {selectedRow.isCurrentMember
                ? `Active until ${selectedRow.membershipEndDate && venueFormat(selectedRow.membershipEndDate)} · renewed ${selectedRow.renewalCount ?? 0}×`
                : "No current membership"}
            </p>
          </div>

          <div className="grid grid-cols-1 sm:grid-cols-3 gap-4">
            <FormInput
              label="Months"
              id="grant-months"
              type="number"
              min={-24}
              max={24}
              value={months}
              onChange={(e) => setMonths(Number(e.target.value))}
              className="tabular-nums"
              hint="Added to whatever term is left. A negative number takes time away."
            />
            <div className="sm:col-span-2">
              <label htmlFor="grant-note" className={fieldLabel}>
                Reason (recorded)
              </label>
              <input
                id="grant-note"
                type="text"
                value={note}
                onChange={(e) => setNote(e.target.value)}
                placeholder="Comped for running the fall workshop"
                maxLength={500}
                className={input}
              />
            </div>
          </div>

          <div className="flex flex-wrap gap-3">
            <button
              type="button"
              onClick={() =>
                grant.mutate({
                  userId: selectedRow.userId,
                  months,
                  note: note.trim(),
                })
              }
              disabled={readOnly || busy || !note.trim() || months === 0}
              title={readOnly ? READ_ONLY_TITLE : undefined}
              className={btnPrimary}
            >
              {months >= 0
                ? `Add ${months} ${months === 1 ? "month" : "months"}`
                : `Remove ${-months} ${months === -1 ? "month" : "months"}`}
            </button>
            {selectedRow.isCurrentMember && (
              <button
                type="button"
                onClick={async () => {
                  if (
                    !await confirmDialog(
                      `End ${selectedRow.email}'s membership now?\n\nTheir history is kept.`,
                    )
                  )
                    return;
                  revoke.mutate({
                    userId: selectedRow.userId,
                    note: note.trim(),
                  });
                }}
                disabled={readOnly || busy || !note.trim()}
                title={readOnly ? READ_ONLY_TITLE : undefined}
                className={`${btnDanger} sm:ml-auto`}
              >
                End membership
              </button>
            )}
          </div>

          {error && (
            <Alert size={13}>
              {error}
            </Alert>
          )}
          {notice && (
            <p role="status" className="text-[13px] text-[var(--success)]">
              {notice}
            </p>
          )}

          <div className="border-t border-[var(--border-subtle)] pt-6">
            <h3 className={`${label} mb-2`}>History</h3>
            {(history.data?.items.length ?? 0) === 0 ? (
              <EmptyState>
                Nothing recorded yet. Grants and endings will be listed here.
              </EmptyState>
            ) : (
              <ul className="divide-y divide-[var(--border-subtle)]">
                {history.data?.items.map((row) => (
                  <li
                    key={row.id}
                    className="py-2 text-[14px] text-[var(--text-muted)] tabular-nums"
                  >
                    {row.createdAt && venueFormat(row.createdAt)} ·{" "}
                    {HISTORY_ACTIONS[row.action] ?? row.action} ·{" "}
                    {row.startDate && venueFormat(row.startDate)} to{" "}
                    {row.endDate ? venueFormat(row.endDate) : "—"}
                    {row.notes ? ` · ${row.notes}` : ""}
                  </li>
                ))}
              </ul>
            )}
          </div>
        </section>
      )}

      <UnlinkedPayments />
    </div>
  );
}
