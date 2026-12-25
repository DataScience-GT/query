"use client";

import { useState } from "react";
import Link from "next/link";
import {
  ApplicationChip,
  InitiativeChip,
  initiativeState,
  leaderLabel,
  seatLabel,
} from "@/components/portal/initiatives/chips";
import {
  emptyDraft,
  InitiativeFields,
  toInput,
} from "@/components/portal/initiatives/form-fields";
import { PageHeader } from "@/components/portal/page/PageHeader";
import { PageLoading } from "@/components/portal/page/PageLoading";
import { StickyActions } from "@/components/portal/StickyActions";
import { termLabel } from "@/lib/public-events";
import { errorText as errorMessage } from "@/lib/rpc/errors";
import { useLoginRedirect } from "@/lib/use-login-redirect";
import { usePortalContext } from "@/lib/use-portal-context";
import {
  createConnectQueryKey,
  useMutation,
  useQuery,
} from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { Check } from "lucide-react";
import { useSession } from "next-auth/react";

import type {
  InitiativeServiceListResponse,
  InitiativeServiceMyApplicationsResponse,
  InitiativeServiceMyProposalsResponse,
} from "@query/contract/gen/query/v1/initiative_pb";
import { InitiativeService } from "@query/contract/gen/query/v1/initiative_pb";
import { MemberService } from "@query/contract/gen/query/v1/member_pb";
import { Alert } from "@query/ui/Alert";
import {
  body,
  btnDanger,
  btnPrimary,
  btnSecondary,
  fieldHint,
  fieldLabel,
  input,
  itemTitle,
  meta,
  object,
  page,
  sectionTitle,
  textLink,
} from "@query/ui/classes";
import { EmptyState } from "@query/ui/EmptyState";

type OpenInitiative = InitiativeServiceListResponse["items"][number];
type MyApplication = InitiativeServiceMyApplicationsResponse["items"][number];
type MyProposal = InitiativeServiceMyProposalsResponse["items"][number];

const errorText = "text-sm text-[var(--danger)]";
const quietAction =
  "inline-flex min-h-11 items-center text-sm font-semibold text-[var(--text-subtle)] transition-colors hover:text-[var(--text-primary)] disabled:opacity-50";
const inlineLink =
  "font-semibold text-[var(--text-primary)] underline decoration-accent underline-offset-4 hover:decoration-[var(--text-primary)]";
const listRow = "border-b border-[var(--border-subtle)] py-5";

/**
 * Proposing something to run, rather than joining something that exists.
 *
 * An admin reviews it; approving turns the proposal into a draft project
 * and makes the proposer a project leader, so this is the one place a member
 * can earn that role.
 */
function ProposeSection({ canPropose }: { canPropose: boolean }) {
  const queryClient = useQueryClient();
  const [open, setOpen] = useState(false);
  const [draft, setDraft] = useState(emptyDraft);

  const propose = useMutation(InitiativeService.method.propose, {
    onSuccess: async () => {
      setOpen(false);
      setDraft(emptyDraft);
      await queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: InitiativeService.method.myProposals,
          cardinality: undefined,
        }),
      });
    },
  });

  if (!canPropose) return null;

  if (!open) {
    return (
      <section className="mt-12 flex flex-col justify-between gap-4 border-t border-[var(--border-subtle)] pt-6 md:flex-row md:items-end">
        <div>
          <h2 className={sectionTitle}>Have something to build?</h2>
          <p className={`${body} mt-2 max-w-xl`}>
            Pitch it. If it is approved you become its project leader and pick
            who joins.
          </p>
        </div>
        <button
          type="button"
          onClick={() => setOpen(true)}
          className={`min-h-11 ${btnSecondary} shrink-0 self-start md:self-auto`}
        >
          Propose a project
        </button>
      </section>
    );
  }

  return (
    <section className="mt-12 border-t border-[var(--border-subtle)] pt-6">
      <form
        onSubmit={(event) => {
          event.preventDefault();
          propose.mutate(toInput(draft));
        }}
      >
        <h2 className={sectionTitle}>Propose a project</h2>
        <p className={`${body} mt-2 mb-5 max-w-xl`}>
          An organizer reviews it. If it is approved you lead it and pick who
          joins.
        </p>
        <InitiativeFields draft={draft} onChange={setDraft} />

        {propose.error && (
          <p aria-live="polite" className={`${errorText} mt-3`}>
            {errorMessage(propose.error)}
          </p>
        )}

        <StickyActions className="mt-5">
          <button
            type="submit"
            disabled={propose.isPending}
            className={`min-h-11 ${btnPrimary}`}
          >
            {propose.isPending ? "Sending…" : "Send for review"}
          </button>
          <button
            type="button"
            onClick={() => {
              setOpen(false);
              propose.reset();
            }}
            className={`min-h-11 ${btnSecondary}`}
          >
            Cancel
          </button>
        </StickyActions>
      </form>
    </section>
  );
}

function ProposalRow({ proposal }: { proposal: MyProposal }) {
  const queryClient = useQueryClient();

  const withdraw = useMutation(InitiativeService.method.withdrawProposal, {
    onSuccess: async () => {
      await queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: InitiativeService.method.myProposals,
          cardinality: undefined,
        }),
      });
    },
  });

  const state = initiativeState(proposal);

  return (
    <li className={listRow}>
      <div className="flex flex-wrap items-start justify-between gap-4">
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
            <h3 className="text-[15px] font-semibold text-[var(--text-primary)]">
              {proposal.title}
            </h3>
            <InitiativeChip state={state} />
          </div>
          {proposal.summary && (
            <p className={`${body} mt-1`}>{proposal.summary}</p>
          )}

          {/* The reviewer's note is the whole point of a decline — without it a
              member has no idea what to change before pitching again. */}
          {proposal.reviewNote && (
            <p
              className={`${body} mt-3 border-l-2 border-[var(--border-medium)] pl-3`}
            >
              {proposal.reviewNote}
            </p>
          )}

          {proposal.status === "draft" && (
            <p className={`${body} mt-2`}>
              Approved. Finish writing it and open it to members from{" "}
              <Link href="/lead" className={inlineLink}>
                your projects
              </Link>
              .
            </p>
          )}
        </div>

        {proposal.status === "proposed" && (
          <button
            type="button"
            disabled={withdraw.isPending}
            onClick={() => withdraw.mutate({ id: proposal.id })}
            className={`${quietAction} shrink-0`}
          >
            Withdraw
          </button>
        )}
      </div>

      {withdraw.error && (
        <p className={`${errorText} mt-3`}>{errorMessage(withdraw.error)}</p>
      )}
    </li>
  );
}

function OpenRow({
  initiative,
  canApply,
  onApplied,
}: {
  initiative: OpenInitiative;
  canApply: boolean;
  onApplied: (initiative: OpenInitiative) => void;
}) {
  const queryClient = useQueryClient();
  const [writing, setWriting] = useState(false);
  const [pitch, setPitch] = useState("");

  // Both lists move together: applying takes a project out of one and puts
  // it into the other, so refreshing one alone renders it twice.
  const refresh = async () => {
    await Promise.all([
      queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: InitiativeService.method.list,
          cardinality: undefined,
        }),
      }),
      queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: InitiativeService.method.myApplications,
          cardinality: undefined,
        }),
      }),
    ]);
  };

  const [resume, setResume] = useState<{
    fileName: string;
    dataUrl: string;
  } | null>(null);
  const [resumeError, setResumeError] = useState<string | null>(null);

  const join = useMutation(InitiativeService.method.requestToJoin, {
    onSuccess: async () => {
      setWriting(false);
      setPitch("");
      setResume(null);
      // Said before the row leaves this list: it moves to "Your applications"
      // as soon as the lists refresh.
      onApplied(initiative);
      await refresh();
    },
  });

  // 2 MB is the server's whole-payload cap; catching it here saves a round
  // trip and says which file was too big.
  const readResume = (file: File | undefined) => {
    setResumeError(null);
    // Cleared first: a rejected pick must not leave the previous file attached
    // and submitted under the error.
    setResume(null);
    if (!file) return;
    if (file.type !== "application/pdf") {
      return setResumeError(
        "Your resume must be a PDF. Export it as one and try again.",
      );
    }
    if (file.size > 1.4 * 1024 * 1024) {
      return setResumeError(
        "That PDF is over 1.4 MB. Compress it and try again.",
      );
    }
    const reader = new FileReader();
    reader.onload = () =>
      setResume({ fileName: file.name, dataUrl: String(reader.result) });
    reader.onerror = () =>
      setResumeError("Could not read that file. Try choosing it again.");
    reader.readAsDataURL(file);
  };

  // The summary leads. The description sits behind a disclosure, and only when
  // it says something the summary does not (a card used to print both, and in
  // most cards they were the same text).
  const summary = initiative.summary?.trim();
  const description = initiative.description?.trim();
  const blurb = summary || description;
  const details =
    summary && description && description !== summary ? description : null;

  return (
    <li className={`${object} p-5`}>
      <div className="flex flex-wrap items-start justify-between gap-4">
        <div className="min-w-0 flex-1">
          <h3 className={itemTitle}>{initiative.title}</h3>
          <p className={`${meta} mt-1`}>
            {leaderLabel(initiative.leaderName)} ·{" "}
            {seatLabel(initiative.accepted, initiative.maxMembers)}
            {initiative.commitment ? ` · ${initiative.commitment}` : ""}
          </p>
        </div>

        {initiative.isFull ? (
          <span className="shrink-0 text-sm font-semibold text-[var(--text-subtle)]">
            Full
          </span>
        ) : (
          !writing &&
          canApply && (
            <button
              type="button"
              onClick={() => setWriting(true)}
              className={`min-h-11 ${btnSecondary} shrink-0`}
            >
              Apply
            </button>
          )
        )}
      </div>

      {blurb && (
        <p className="mt-3 text-[15px] leading-relaxed text-[var(--text-secondary)]">
          {blurb}
        </p>
      )}
      {details && (
        <details className="mt-2">
          <summary
            className={`${quietAction} inline-flex min-h-11 cursor-pointer items-center`}
          >
            Details
          </summary>
          <p className={`${body} whitespace-pre-line`}>{details}</p>
        </details>
      )}

      {!canApply && !initiative.isFull && (
        <p className={`${meta} mt-3 flex flex-wrap items-center gap-x-1.5`}>
          Joining needs an active membership.
          <Link
            href="/club#membership"
            className={`${inlineLink} inline-flex min-h-11 items-center`}
          >
            Join the club
          </Link>
        </p>
      )}

      {writing && (
        <form
          className="mt-5 border-t border-[var(--border-subtle)] pt-5"
          onSubmit={(event) => {
            event.preventDefault();
            join.mutate({
              initiativeId: initiative.id,
              pitch: pitch.trim(),
              resume: resume ?? undefined,
            });
          }}
        >
          <label htmlFor={`pitch-${initiative.id}`} className={fieldLabel}>
            Why do you want to join?
          </label>
          <textarea
            id={`pitch-${initiative.id}`}
            rows={3}
            required
            maxLength={1000}
            value={pitch}
            onChange={(event) => setPitch(event.target.value)}
            placeholder="What you want to work on, and what you have built before."
            className={input}
          />

          <label
            htmlFor={`resume-${initiative.id}`}
            className={`${fieldLabel} mt-5`}
          >
            Resume (PDF, optional)
          </label>
          <input
            id={`resume-${initiative.id}`}
            type="file"
            accept="application/pdf,.pdf"
            onChange={(event) => readResume(event.target.files?.[0])}
            className="block w-full text-sm text-[var(--text-muted)] file:mr-3 file:cursor-pointer file:rounded-[var(--radius-sm)] file:border file:border-solid file:border-[var(--border-medium)] file:bg-transparent file:px-4 file:py-2 file:text-sm file:font-semibold file:text-[var(--text-primary)] hover:file:bg-[var(--bg-secondary)]"
          />
          {resume && <p className={fieldHint}>Attached: {resume.fileName}</p>}
          {resumeError && (
            <p aria-live="polite" className={`${errorText} mt-1.5`}>
              {resumeError}
            </p>
          )}

          <div className="mt-5 flex flex-wrap gap-3">
            <button
              type="submit"
              disabled={join.isPending || !pitch.trim()}
              className={`min-h-11 ${btnPrimary}`}
            >
              {join.isPending ? "Sending…" : "Send application"}
            </button>
            <button
              type="button"
              onClick={() => {
                setWriting(false);
                join.reset();
              }}
              className={`min-h-11 ${btnSecondary}`}
            >
              Cancel
            </button>
          </div>

          {join.error && (
            <p aria-live="polite" className={`${errorText} mt-3`}>
              {errorMessage(join.error)}
            </p>
          )}
        </form>
      )}
    </li>
  );
}

function ApplicationRow({ application }: { application: MyApplication }) {
  const queryClient = useQueryClient();
  const [confirm, setConfirm] = useState(false);

  const withdraw = useMutation(InitiativeService.method.withdraw, {
    onSuccess: async () => {
      await Promise.all([
        queryClient.invalidateQueries({
          queryKey: createConnectQueryKey({
            schema: InitiativeService.method.list,
            cardinality: undefined,
          }),
        }),
        queryClient.invalidateQueries({
          queryKey: createConnectQueryKey({
            schema: InitiativeService.method.myApplications,
            cardinality: undefined,
          }),
        }),
      ]);
    },
  });

  // Nothing to leave once the leader has said no, and an archived project is
  // over — the control would change nothing either way.
  const canWithdraw =
    application.myStatus !== "rejected" && !application.archivedAt;
  const leaving = application.myStatus === "accepted";

  return (
    <li className={listRow}>
      <div className="flex flex-wrap items-start justify-between gap-4">
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
            <h3 className="text-[15px] font-semibold text-[var(--text-primary)]">
              {application.title}
            </h3>
            <ApplicationChip status={application.myStatus} />
          </div>
          <p className={`${meta} mt-1`}>
            {leaderLabel(application.leaderName)}
            {application.archivedAt ? " · archived" : ""}
          </p>
          {application.leaderEmail && (
            <p className={`${body} mt-1`}>
              Reach them at{" "}
              <a
                href={`mailto:${application.leaderEmail}`}
                className={inlineLink}
              >
                {application.leaderEmail}
              </a>
            </p>
          )}
        </div>

        {canWithdraw &&
          (confirm ? (
            <span className="flex flex-wrap items-center gap-3">
              <span className="text-sm text-[var(--text-muted)]">
                {leaving ? "Leave this project?" : "Withdraw your application?"}
              </span>
              <button
                type="button"
                disabled={withdraw.isPending}
                onClick={() => {
                  withdraw.mutate({ initiativeId: application.id });
                  setConfirm(false);
                }}
                className={`min-h-11 ${btnDanger}`}
              >
                {leaving ? "Leave" : "Withdraw"}
              </button>
              <button
                type="button"
                onClick={() => setConfirm(false)}
                className={`min-h-11 ${btnSecondary}`}
              >
                Cancel
              </button>
            </span>
          ) : (
            <button
              type="button"
              onClick={() => setConfirm(true)}
              className={`${quietAction} shrink-0`}
            >
              {leaving ? "Leave" : "Withdraw"}
            </button>
          ))}
      </div>

      {withdraw.error && (
        <p className={`${errorText} mt-3`}>{errorMessage(withdraw.error)}</p>
      )}
    </li>
  );
}

export default function InitiativesPage() {
  const { data: session, status } = useSession();
  // Queries wait on the session, so a signed-out visitor otherwise sits on
  // the loading screen forever.
  useLoginRedirect(status);
  // The project just applied to and where it sat in the list, so a confirmation
  // can hold its place there for a few seconds instead of the row vanishing.
  const [justApplied, setJustApplied] = useState<{
    initiative: OpenInitiative;
    index: number;
  } | null>(null);

  const open = useQuery(InitiativeService.method.list, undefined, {
    enabled: !!session,
  });
  const mine = useQuery(InitiativeService.method.myApplications, undefined, {
    enabled: !!session,
  });
  const memberStatus = useQuery(MemberService.method.checkStatus, undefined, {
    enabled: !!session,
  });
  const proposals = useQuery(InitiativeService.method.myProposals, undefined, {
    enabled: !!session,
  });
  const { data: portalContext } = usePortalContext();

  if (
    status === "loading" ||
    open.isPending ||
    mine.isPending ||
    proposals.isPending
  ) {
    return <PageLoading />;
  }

  const applications = mine.data?.items ?? [];
  const myProposals = proposals.data?.items ?? [];
  // Already applied belongs in the member's own list, not in the one offering
  // them a chance to apply again.
  const joinable = (open.data?.items ?? []).filter((row) => !row.myStatus);
  const canApply = !!memberStatus.data?.isActive;
  // Closed for the season. An empty term is a backend without seasons.
  const reopens =
    open.data?.term && !open.data.open ? termLabel(open.data.term) : undefined;
  const loadError = open.error ?? mine.error ?? proposals.error;

  // Confirms an application for a few seconds, in the spot the row left, so
  // the member sees what happened where they were looking.
  const confirmApplied = (initiative: OpenInitiative) => {
    setJustApplied({
      initiative,
      index: joinable.findIndex((row) => row.id === initiative.id),
    });
    setTimeout(
      () =>
        setJustApplied((current) =>
          current?.initiative.id === initiative.id ? null : current,
        ),
      4000,
    );
  };

  const rows: { sent: boolean; initiative: OpenInitiative }[] = joinable.map(
    (initiative) => ({ sent: false, initiative }),
  );
  if (
    justApplied &&
    !joinable.some((row) => row.id === justApplied.initiative.id)
  ) {
    rows.splice(Math.min(justApplied.index, rows.length), 0, {
      sent: true,
      initiative: justApplied.initiative,
    });
  }

  return (
    <main className={page}>
      <PageHeader
        title="Club projects"
        dek={
          joinable.length > 0
            ? `${joinable.length} ${joinable.length === 1 ? "project is" : "projects are"} taking members. Leaders post what they are building and pick who joins.`
            : "Projects the club runs year-round. Leaders post what they are building and pick who joins."
        }
        actions={
          portalContext?.isProjectLeader ? (
            <Link href="/lead" className={`${btnSecondary} min-h-11`}>
              Projects you lead
            </Link>
          ) : undefined
        }
      />

      {loadError && (
        <div className="mb-6 flex flex-wrap items-center gap-3">
          <Alert size={14}>{errorMessage(loadError)}</Alert>
          <button
            type="button"
            onClick={() => {
              void Promise.all([
                open.refetch(),
                mine.refetch(),
                proposals.refetch(),
              ]);
            }}
            className={`min-h-11 ${btnSecondary}`}
          >
            Retry
          </button>
        </div>
      )}

      {applications.length > 0 && (
        <section id="your-applications" className="scroll-mt-6">
          <h2 className={sectionTitle}>Your applications</h2>
          <ul className="mt-4 border-t border-[var(--border-subtle)]">
            {applications.map((application) => (
              <ApplicationRow key={application.id} application={application} />
            ))}
          </ul>
        </section>
      )}

      <section className={applications.length > 0 ? "mt-12" : undefined}>
        <h2 className={sectionTitle}>Open to join</h2>
        {rows.length > 0 ? (
          <ul aria-live="polite" className="mt-5 space-y-4">
            {rows.map(({ sent, initiative }) =>
              sent ? (
                <li
                  key={`sent-${initiative.id}`}
                  className={`${object} flex flex-wrap items-center justify-between gap-x-6 gap-y-1 p-5`}
                >
                  <p className="flex items-center gap-2 text-[15px] font-semibold text-[var(--success)]">
                    <Check
                      aria-hidden="true"
                      strokeWidth={1.75}
                      className="h-4 w-4 shrink-0"
                    />
                    Application sent to{" "}
                    {initiative.leaderName ?? "the project team"} for{" "}
                    {initiative.title}.
                  </p>
                  <a
                    href="#your-applications"
                    className={`${textLink} min-h-11`}
                  >
                    See your applications
                  </a>
                </li>
              ) : (
                <OpenRow
                  key={initiative.id}
                  initiative={initiative}
                  canApply={canApply}
                  onApplied={confirmApplied}
                />
              ),
            )}
          </ul>
        ) : (
          <EmptyState
            className="mt-3 max-w-xl"
            title={
              reopens
                ? `Projects reopen for ${reopens}`
                : applications.length > 0
                  ? "Nothing else is open right now"
                  : "No projects are taking applications right now"
            }
          >
            {reopens
              ? "Applications open here then. Check back, or ask at a general meeting what is being planned."
              : "Leaders open them through the year, so check back or ask at a general meeting what is being planned."}
          </EmptyState>
        )}
      </section>

      {myProposals.length > 0 && (
        <section className="mt-12">
          <h2 className={sectionTitle}>What you proposed</h2>
          <ul className="mt-4 border-t border-[var(--border-subtle)]">
            {myProposals.map((proposal) => (
              <ProposalRow key={proposal.id} proposal={proposal} />
            ))}
          </ul>
        </section>
      )}

      <ProposeSection canPropose={canApply} />
    </main>
  );
}
