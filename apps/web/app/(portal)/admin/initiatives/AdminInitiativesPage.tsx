"use client";

import { useState } from "react";
import { PageHeader } from "@/components/portal/page/PageHeader";
import { PageLoading } from "@/components/portal/page/PageLoading";
import { errorText } from "@/lib/rpc/errors";
import { READ_ONLY_TITLE, useReadOnly } from "@/lib/use-portal-context";
import {
  createConnectQueryKey,
  useMutation,
  useQuery,
} from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { useSession } from "next-auth/react";

import type { InitiativeServiceListProposalsResponse } from "@query/contract/gen/query/v1/initiative_pb";
import { InitiativeService } from "@query/contract/gen/query/v1/initiative_pb";
import { Alert } from "@query/ui/Alert";
import {
  adminPage,
  body,
  btnDanger,
  btnInk,
  btnPrimary,
  btnSecondary,
  fieldLabel,
  input,
  itemTitle,
  meta,
  sectionTitle,
  status as statusDot,
  table,
  tableRow,
  tableWrap,
  td,
  th,
} from "@query/ui/classes";
import { EmptyState } from "@query/ui/EmptyState";

import type { Person } from "../PersonPicker";
import { personName, PersonPicker } from "../PersonPicker";
import ClubProjectsSection from "./ClubProjectsSection";

/** One member's project pitch, with the two ways to answer it. */
function ProposalRow({
  proposal,
}: {
  proposal: InitiativeServiceListProposalsResponse["items"][number];
}) {
  const queryClient = useQueryClient();
  const readOnly = useReadOnly();
  const [note, setNote] = useState("");
  const [declining, setDeclining] = useState(false);

  const review = useMutation(InitiativeService.method.reviewProposal, {
    onSuccess: async () => {
      await Promise.all([
        queryClient.invalidateQueries({
          queryKey: createConnectQueryKey({
            schema: InitiativeService.method.listProposals,
            cardinality: undefined,
          }),
        }),
        // Approving mints a project leader, so that list moves too.
        queryClient.invalidateQueries({
          queryKey: createConnectQueryKey({
            schema: InitiativeService.method.listLeaders,
            cardinality: undefined,
          }),
        }),
      ]);
    },
  });

  return (
    <div className="py-6">
      <div className="flex flex-wrap items-start justify-between gap-4">
        <div className="min-w-0 flex-1">
          <h3 className={itemTitle}>{proposal.title}</h3>
          <p className={`${meta} mt-0.5 break-all`}>
            {proposal.proposerName ?? proposal.proposerEmail} ·{" "}
            {proposal.proposerEmail}
          </p>
          {proposal.summary && (
            <p className="mt-3 text-[15px] text-[var(--text-secondary)]">
              {proposal.summary}
            </p>
          )}
          {proposal.description && (
            <p className={`${body} mt-2 whitespace-pre-line`}>
              {proposal.description}
            </p>
          )}
          <p className={`${meta} mt-3`}>
            {proposal.commitment ?? "No commitment given"} ·{" "}
            {proposal.maxMembers === undefined
              ? "no team cap"
              : `cap ${proposal.maxMembers}`}
          </p>
        </div>

        <div className="flex shrink-0 flex-wrap items-center gap-2">
          <button
            type="button"
            disabled={readOnly || review.isPending}
            title={readOnly ? READ_ONLY_TITLE : undefined}
            onClick={() =>
              review.mutate({ id: proposal.id, decision: "approve" })
            }
            className={`${btnInk} min-h-11`}
          >
            Approve
          </button>
          <button
            type="button"
            disabled={readOnly || review.isPending}
            title={readOnly ? READ_ONLY_TITLE : undefined}
            onClick={() => setDeclining((prev) => !prev)}
            className={`${btnSecondary} min-h-11`}
          >
            Decline
          </button>
        </div>
      </div>

      {/* A decline without a reason is the thing a member can do nothing with,
          so the note is asked for at the moment of declining. */}
      {declining && (
        <div className="mt-4 border-t border-[var(--border-subtle)] pt-4">
          <label htmlFor={`note-${proposal.id}`} className={fieldLabel}>
            Why (shown to them)
          </label>
          <textarea
            id={`note-${proposal.id}`}
            rows={2}
            maxLength={1000}
            value={note}
            onChange={(event) => setNote(event.target.value)}
            placeholder="Too close to an existing project, needs a clearer scope, …"
            className={`${input} min-h-11`}
          />
          <button
            type="button"
            disabled={readOnly || review.isPending}
            title={readOnly ? READ_ONLY_TITLE : undefined}
            onClick={() =>
              review.mutate({
                id: proposal.id,
                decision: "decline",
                note: note.trim() || undefined,
              })
            }
            className={`${btnDanger} mt-3 min-h-11`}
          >
            Confirm decline
          </button>
        </div>
      )}

      {review.error && (
        <Alert size={13} className="mt-3">
          {errorText(review.error)}
        </Alert>
      )}
    </div>
  );
}

/**
 * Who runs club projects: the proposals waiting for an answer, and the people
 * allowed to lead one. A leader is found by name or email, never by an id.
 */
export default function AdminInitiativesPage() {
  const { data: session, status } = useSession();
  const queryClient = useQueryClient();
  const readOnly = useReadOnly();
  const [chosen, setChosen] = useState<Person | null>(null);

  const leaders = useQuery(InitiativeService.method.listLeaders, undefined, {
    enabled: !!session,
  });
  const proposals = useQuery(
    InitiativeService.method.listProposals,
    undefined,
    {
      enabled: !!session,
    },
  );

  const setLeader = useMutation(InitiativeService.method.setLeader, {
    onSuccess: async () => {
      setChosen(null);
      await queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: InitiativeService.method.listLeaders,
          cardinality: undefined,
        }),
      });
    },
  });

  if (status === "loading" || leaders.isPending) {
    return <PageLoading variant="admin" />;
  }

  if (leaders.error) {
    return (
      <main className={adminPage}>
        <PageHeader variant="admin" title="Club projects" />
        <Alert className="mt-3">{errorText(leaders.error)}</Alert>
      </main>
    );
  }

  const rows = leaders.data?.items ?? [];
  const queued = proposals.data?.items ?? [];
  const activeLeaders = new Set(
    rows.filter((leader) => leader.isActive).map((leader) => leader.userId),
  );

  return (
    <main className={adminPage}>
      <PageHeader
        variant="admin"
        title="Club projects"
        dek="Answer the projects members propose and choose who can lead them. A project leader can post projects and pick who joins them. It grants nothing else; admin screens stay admin-only."
      />

      <section aria-labelledby="proposals-heading">
        <h2 id="proposals-heading" className={sectionTitle}>
          Proposals
          {queued.length > 0 ? (
            <span className="ml-2 text-[var(--text-subtle)] tabular-nums">
              {queued.length}
            </span>
          ) : null}
        </h2>
        {proposals.error ? (
          <Alert size={13} className="mt-3">
            {errorText(proposals.error)}
          </Alert>
        ) : queued.length > 0 ? (
          <div className="mt-2 divide-y divide-[var(--border-subtle)]">
            {queued.map((proposal) => (
              <ProposalRow key={proposal.id} proposal={proposal} />
            ))}
          </div>
        ) : (
          <EmptyState title="Nothing waiting on you" className="mt-4">
            Members pitch projects from their Club projects page. Approving one
            makes them a project leader.
          </EmptyState>
        )}
      </section>

      <section
        aria-labelledby="leaders-heading"
        className="mt-14 border-t border-[var(--border-subtle)] pt-8"
      >
        <h2 id="leaders-heading" className={sectionTitle}>
          Current leaders
        </h2>
        {!readOnly && (
          <p className={`${body} mt-2 max-w-2xl`}>
            Add someone without a proposal, for a project that already exists.
            The role takes effect on their next request.
          </p>
        )}

        {!readOnly && (
          <div className="mt-6 max-w-xl">
            {chosen ? (
              <div className="flex flex-col gap-4 sm:flex-row sm:items-center sm:justify-between">
                <div className="min-w-0">
                  <p className="text-[15px] font-semibold text-[var(--text-primary)]">
                    {personName(chosen)}
                  </p>
                  <p className={`${meta} break-all`}>{chosen.email}</p>
                </div>
                <div className="flex shrink-0 flex-wrap gap-3">
                  <button
                    type="button"
                    onClick={() =>
                      setLeader.mutate({
                        userId: chosen.userId,
                        isLeader: true,
                      })
                    }
                    disabled={readOnly || setLeader.isPending}
                    title={readOnly ? READ_ONLY_TITLE : undefined}
                    className={`${btnPrimary} min-h-11`}
                  >
                    {setLeader.isPending ? "Saving…" : "Make leader"}
                  </button>
                  <button
                    type="button"
                    onClick={() => setChosen(null)}
                    disabled={setLeader.isPending}
                    className={`${btnSecondary} min-h-11`}
                  >
                    Choose someone else
                  </button>
                </div>
              </div>
            ) : (
              <PersonPicker
                id="leader-search"
                label="Add a project leader"
                onSelect={setChosen}
                unavailable={(person) =>
                  activeLeaders.has(person.userId)
                    ? "Already a leader"
                    : undefined
                }
              />
            )}
          </div>
        )}

        {setLeader.error && (
          <Alert size={13} className="mt-3">
            {errorText(setLeader.error)}
          </Alert>
        )}

        {rows.length > 0 ? (
          <div className={`${tableWrap} mt-8`}>
            <table className={table}>
              <caption className="sr-only">Project leaders</caption>
              <thead className="border-b border-[var(--border-subtle)]">
                <tr>
                  <th scope="col" className={th}>
                    Person
                  </th>
                  <th scope="col" className={`${th} hidden sm:table-cell`}>
                    Role
                  </th>
                  <th scope="col" className={`${th} text-right`}>
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {rows.map((leader) => (
                  <tr key={leader.id} className={tableRow}>
                    <td className={`${td} min-w-0`}>
                      <p className="font-semibold text-[var(--text-primary)]">
                        {leader.name ?? leader.email}
                      </p>
                      <p className={`${meta} break-all`}>{leader.email}</p>
                      <span
                        className={`mt-1 sm:hidden ${statusDot(
                          leader.isActive ? "success" : "neutral",
                        )}`}
                      >
                        {leader.isActive ? "Leader" : "Revoked"}
                      </span>
                    </td>
                    <td
                      className={`${td} hidden whitespace-nowrap sm:table-cell`}
                    >
                      <span
                        className={statusDot(
                          leader.isActive ? "success" : "neutral",
                        )}
                      >
                        {leader.isActive ? "Leader" : "Revoked"}
                      </span>
                    </td>
                    <td className={`${td} text-right`}>
                      <button
                        type="button"
                        disabled={readOnly || setLeader.isPending}
                        title={readOnly ? READ_ONLY_TITLE : undefined}
                        onClick={() =>
                          setLeader.mutate({
                            userId: leader.userId,
                            isLeader: !leader.isActive,
                          })
                        }
                        aria-label={`${leader.isActive ? "Revoke" : "Restore"} ${leader.name ?? leader.email}`}
                        className={`${leader.isActive ? btnDanger : btnSecondary} min-h-11`}
                      >
                        {leader.isActive ? "Revoke" : "Restore"}
                      </button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        ) : (
          <EmptyState title="No project leaders yet" className="mt-8">
            Search for a member above to make them one.
          </EmptyState>
        )}
      </section>

      <ClubProjectsSection />
    </main>
  );
}
