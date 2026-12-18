"use client";

import { useState } from "react";
import { rowButton } from "@/components/admin/hackathons/RowMenu";
import { PageHeader } from "@/components/portal/page/PageHeader";
import { errorText } from "@/lib/rpc/errors";
import { toDate } from "@/lib/rpc/time";
import { READ_ONLY_TITLE, useReadOnly } from "@/lib/use-portal-context";
import { longDate, venueDate } from "@/lib/venue-time";
import {
  createConnectQueryKey,
  useMutation,
  useQuery,
} from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";

import type { MemberServiceDirectoryEntry } from "@query/contract/gen/query/v1/member_pb";
import { MemberService } from "@query/contract/gen/query/v1/member_pb";
import { Alert } from "@query/ui/Alert";
import {
  adminPage,
  btnDanger,
  btnPrimary,
  btnSecondary,
  fieldLabel,
  input,
  itemTitle,
  label,
  meta,
  table,
  tableRow,
  tableWrap,
  td,
  textLink,
  th,
} from "@query/ui/classes";
import { confirmDialog } from "@query/ui/ConfirmDialog";
import { EmptyState } from "@query/ui/EmptyState";
import { FormInput } from "@query/ui/FormInput";

import type { Person } from "../PersonPicker";
import { personName, PersonPicker } from "../PersonPicker";
import { UnlinkedPayments } from "./UnlinkedPayments";

const HISTORY_ACTIONS: Record<string, string> = {
  joined: "Joined",
  renewed: "Renewed",
  expired: "Expired",
  cancelled: "Ended",
};

const MEMBER_TYPES: Record<string, string> = {
  new: "New",
  continuous: "Continuing",
};

const PAGE_SIZE = 25;

/** Who is being managed, and the search that finds their current membership. */
type Selected = { userId: string; query: string };

const memberName = (entry: MemberServiceDirectoryEntry) =>
  entry.user?.name || `${entry.firstName} ${entry.lastName}`.trim();

/** Where the person's membership stands, in a few words. */
const membershipLine = (person: Person) =>
  person.isCurrentMember
    ? `member until ${person.membershipEndDate ? venueDate(person.membershipEndDate) : "—"}`
    : person.memberId
      ? "lapsed"
      : "not a member";

/** The people who are members now, a page at a time: what the page opens on. */
function ActiveMembers({
  onManage,
}: {
  /** Absent for read-only admins: the directory is a list, nothing to open. */
  onManage?: (selected: Selected) => void;
}) {
  const [offset, setOffset] = useState(0);
  const members = useQuery(MemberService.method.list, {
    limit: PAGE_SIZE,
    offset,
  });
  const items = members.data?.items ?? [];

  return (
    <section aria-labelledby="active-members" className="mt-12">
      <h2 id="active-members" className={`${itemTitle} mb-5`}>
        Active members
      </h2>

      {members.isPending ? (
        <p className={meta}>Loading members…</p>
      ) : members.isError ? (
        <Alert size={13}>{errorText(members.error)}</Alert>
      ) : items.length === 0 && offset === 0 ? (
        <EmptyState title="No active members yet">
          {onManage
            ? "Members appear here once they join. Use the search above to give someone a membership."
            : "Members appear here once they join."}
        </EmptyState>
      ) : (
        <>
          <div className={tableWrap}>
            <table className={table}>
              <caption className="sr-only">
                Active members, oldest membership first.
              </caption>
              <thead className="border-b border-[var(--border-subtle)]">
                <tr>
                  <th scope="col" className={th}>
                    Name
                  </th>
                  <th scope="col" className={`${th} hidden md:table-cell`}>
                    School
                  </th>
                  <th scope="col" className={`${th} hidden sm:table-cell`}>
                    Type
                  </th>
                  <th scope="col" className={`${th} hidden md:table-cell`}>
                    Joined
                  </th>
                  {onManage && (
                    <th scope="col" className={`${th} text-right`}>
                      <span className="sr-only">Actions</span>
                    </th>
                  )}
                </tr>
              </thead>
              <tbody>
                {items.map((entry) => (
                  <tr key={entry.id} className={tableRow}>
                    <td className={`${td} min-w-0`}>
                      <p className="font-semibold text-[var(--text-primary)]">
                        {memberName(entry)}
                      </p>
                      <p className={`${meta} md:hidden`}>
                        {entry.school ?? "No school given"}
                      </p>
                    </td>
                    <td
                      className={`${td} hidden text-[var(--text-muted)] md:table-cell`}
                    >
                      {entry.school ?? "—"}
                    </td>
                    <td
                      className={`${td} hidden whitespace-nowrap text-[var(--text-muted)] sm:table-cell`}
                    >
                      {MEMBER_TYPES[entry.memberType] ?? entry.memberType}
                    </td>
                    <td
                      className={`${td} hidden whitespace-nowrap text-[var(--text-muted)] tabular-nums md:table-cell`}
                    >
                      {entry.joinedAt ? venueDate(toDate(entry.joinedAt)) : "—"}
                    </td>
                    {onManage && (
                      <td className={`${td} text-right`}>
                        <button
                          type="button"
                          onClick={() =>
                            entry.user &&
                            onManage({
                              userId: entry.user.id,
                              query: memberName(entry),
                            })
                          }
                          aria-label={`Manage ${memberName(entry)}`}
                          className={rowButton}
                        >
                          Manage
                        </button>
                      </td>
                    )}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>

          <div className="mt-4 flex items-center justify-between gap-3">
            <p className={`${meta} tabular-nums`}>
              {items.length === 0
                ? "No more members"
                : `Showing ${offset + 1} to ${offset + items.length}`}
            </p>
            <div className="flex gap-2">
              <button
                type="button"
                onClick={() => setOffset(Math.max(0, offset - PAGE_SIZE))}
                disabled={offset === 0}
                className={`${btnSecondary} min-h-11`}
              >
                Previous
              </button>
              <button
                type="button"
                onClick={() => setOffset(offset + PAGE_SIZE)}
                disabled={items.length < PAGE_SIZE}
                className={`${btnSecondary} min-h-11`}
              >
                Next
              </button>
            </div>
          </div>
        </>
      )}
    </section>
  );
}

/** One person's membership: add or take away time, end it, read its history. */
function ManageMember({
  selected,
  onClose,
}: {
  selected: Selected;
  onClose: () => void;
}) {
  const queryClient = useQueryClient();
  const readOnly = useReadOnly();
  const [months, setMonths] = useState(12);
  const [note, setNote] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);

  // The search is how the person's current membership is read, and what the
  // grant and revoke below refresh.
  const found = useQuery(MemberService.method.adminSearch, {
    query: selected.query,
  });
  const person = found.data?.items.find((p) => p.userId === selected.userId);

  const history = useQuery(MemberService.method.adminHistory, {
    userId: selected.userId,
  });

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
    queryClient.invalidateQueries({
      queryKey: createConnectQueryKey({
        schema: MemberService.method.list,
        cardinality: undefined,
      }),
    });
  };

  const grant = useMutation(MemberService.method.adminGrant, {
    onSuccess: (result) => {
      setError(null);
      setNotice(
        result.isActive && result.membershipEndDate
          ? `Done. The membership now runs to ${longDate(result.membershipEndDate)}.`
          : "Done. The membership has ended.",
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

  return (
    <section aria-label="Manage membership" className="mt-8 space-y-6">
      <button
        type="button"
        onClick={onClose}
        className={`${textLink} min-h-11`}
      >
        <span aria-hidden="true">&larr;</span>
        All members
      </button>

      {found.isPending ? (
        <p className={meta}>Loading…</p>
      ) : !person ? (
        <EmptyState
          title="Could not open this member"
          action={
            <button
              type="button"
              onClick={onClose}
              className={`${btnSecondary} min-h-11`}
            >
              Back to members
            </button>
          }
        >
          Search for them by email instead.
        </EmptyState>
      ) : (
        <>
          <div>
            <h2 className={`${itemTitle} break-words`}>{personName(person)}</h2>
            <p className={`${meta} mt-1 break-all`}>
              {person.email}
              {" · "}
              {person.isCurrentMember
                ? `Active until ${person.membershipEndDate ? longDate(person.membershipEndDate) : "—"} · renewed ${person.renewalCount ?? 0} ${person.renewalCount === 1 ? "time" : "times"}`
                : "No current membership"}
            </p>
          </div>

          <div className="grid grid-cols-1 gap-4 sm:grid-cols-3">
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
                className={`${input} min-h-11`}
              />
            </div>
          </div>

          <div className="flex flex-wrap gap-3">
            <button
              type="button"
              onClick={() =>
                grant.mutate({
                  userId: person.userId,
                  months,
                  note: note.trim(),
                })
              }
              disabled={readOnly || busy || !note.trim() || months === 0}
              title={readOnly ? READ_ONLY_TITLE : undefined}
              className={`${btnPrimary} min-h-11`}
            >
              {months >= 0
                ? `Add ${months} ${months === 1 ? "month" : "months"}`
                : `Remove ${-months} ${months === -1 ? "month" : "months"}`}
            </button>
            {person.isCurrentMember && (
              <button
                type="button"
                onClick={async () => {
                  if (
                    !(await confirmDialog(
                      `End ${person.email}'s membership now?\n\nTheir history is kept.`,
                    ))
                  )
                    return;
                  revoke.mutate({
                    userId: person.userId,
                    note: note.trim(),
                  });
                }}
                disabled={readOnly || busy || !note.trim()}
                title={readOnly ? READ_ONLY_TITLE : undefined}
                className={`${btnDanger} min-h-11 sm:ml-auto`}
              >
                End membership
              </button>
            )}
          </div>

          {error && <Alert size={13}>{error}</Alert>}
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
                    className="py-2 text-[15px] text-[var(--text-muted)] tabular-nums"
                  >
                    {row.createdAt && venueDate(row.createdAt)} ·{" "}
                    {HISTORY_ACTIONS[row.action] ?? row.action} ·{" "}
                    {row.startDate && venueDate(row.startDate)} to{" "}
                    {row.endDate ? venueDate(row.endDate) : "—"}
                    {row.notes ? ` · ${row.notes}` : ""}
                  </li>
                ))}
              </ul>
            )}
          </div>
        </>
      )}
    </section>
  );
}

/**
 * Membership operations for staff.
 *
 * Cash at a table, a comped officer, a refund that has to be honoured — none of
 * these arrive through Stripe, and until now none had any path but SQL against
 * production. Every action here is audit-logged as critical.
 */
export default function AdminMembersPage() {
  const [selected, setSelected] = useState<Selected | null>(null);
  // Searching and managing a member are refused server-side for bug testers,
  // so they see the directory without the controls.
  const readOnly = useReadOnly();

  return (
    <main className={adminPage}>
      <PageHeader
        variant="admin"
        title="Members"
        dek={
          readOnly
            ? "Who is a member right now. Changing a membership needs an admin."
            : "Add, extend or end a membership. Every change is recorded in the audit log and in the member's own history."
        }
      />

      {selected ? (
        // Keyed by person, so the form starts clean for each one.
        <ManageMember
          key={selected.userId}
          selected={selected}
          onClose={() => setSelected(null)}
        />
      ) : (
        <>
          {!readOnly && (
            <section aria-label="Find someone">
              <div className="max-w-xl">
                <PersonPicker
                  id="member-search"
                  label="Find someone by name or email"
                  describe={membershipLine}
                  onSelect={(person) =>
                    setSelected({ userId: person.userId, query: person.email })
                  }
                />
              </div>
            </section>
          )}
          <ActiveMembers onManage={readOnly ? undefined : setSelected} />
          <UnlinkedPayments />
        </>
      )}
    </main>
  );
}
