"use client";

import { useState } from "react";
import Link from "next/link";
import { ApplicationCard } from "@/components/portal/ApplicationCard";
import { ClubHeader, openRow } from "@/components/portal/ClubHeader";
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
  fieldHint,
  fieldLabel,
  input,
  itemTitle,
  meta,
  page,
  pillPrimary,
  pillQuiet,
  sectionTitle,
  status as statusClass,
  textLink,
} from "@query/ui/classes";

type OpenInitiative = InitiativeServiceListResponse["items"][number];
type MyApplication = InitiativeServiceMyApplicationsResponse["items"][number];
type MyProposal = InitiativeServiceMyProposalsResponse["items"][number];

/** How many projects one person can be on, pending applications included. */
const PROJECT_LIMIT = 2;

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
      <button
        type="button"
        onClick={() => setOpen(true)}
        className={`mt-4 w-full md:col-start-2 md:row-start-1 md:mt-0 md:w-auto ${pillQuiet}`}
      >
        Propose a project
      </button>
    );
  }

  return (
    <section className="mt-6 min-w-0 border-t border-[var(--border-subtle)] pt-6 md:col-span-2 md:row-start-2">
      <form
        onSubmit={(event) => {
          event.preventDefault();
          propose.mutate(toInput(draft));
        }}
      >
        <h3 className={itemTitle}>Propose a project</h3>
        <p className={`${body} mt-2 mb-5`}>If approved, you lead it.</p>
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
            className={pillPrimary}
          >
            {propose.isPending ? "Sending…" : "Send"}
          </button>
          <button
            type="button"
            onClick={() => {
              setOpen(false);
              propose.reset();
            }}
            className={pillQuiet}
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
              Approved, not open yet.{" "}
              <Link
                href="/lead"
                className={`${inlineLink} inline-flex min-h-11 items-center`}
              >
                Finish setup
              </Link>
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

  // The summary leads, or the start of the description without one. Who leads
  // it, the seats and the rest of the description are under "Details".
  const summary = initiative.summary?.trim();
  const description = initiative.description?.trim();
  const blurb = summary || description;
  const details = description && description !== summary ? description : null;

  return (
    <li className={openRow}>
      <div className="flex items-center justify-between gap-4">
        <div className="min-w-0">
          <h3 className={`${itemTitle} break-words`}>{initiative.title}</h3>
          {blurb && (
            <p className="mt-1 line-clamp-2 text-[15px] leading-normal text-[var(--text-muted)] md:text-base">
              {blurb}
            </p>
          )}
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
              className={`shrink-0 ${pillQuiet}`}
            >
              Apply
            </button>
          )
        )}
      </div>

      <details>
        <summary className={`${quietAction} cursor-pointer`}>Details</summary>
        <p className={meta}>
          {leaderLabel(initiative.leaderName)} ·{" "}
          {seatLabel(initiative.accepted, initiative.maxMembers)}
          {initiative.commitment ? ` · ${initiative.commitment}` : ""}
        </p>
        {details && (
          <p className={`${body} mt-2 whitespace-pre-line`}>{details}</p>
        )}
      </details>

      {writing && canApply && (
        <form
          className="mt-4"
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
            className="block min-h-11 w-full text-sm text-[var(--text-muted)] file:mr-3 file:min-h-11 file:cursor-pointer file:rounded-full file:border-0 file:bg-[var(--bg-button)] file:px-4 file:text-sm file:font-semibold file:text-[var(--text-primary)] hover:file:bg-[var(--bg-button-hover)]"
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
              className={pillPrimary}
            >
              {join.isPending ? "Sending…" : "Send"}
            </button>
            <button
              type="button"
              onClick={() => {
                setWriting(false);
                join.reset();
              }}
              className={pillQuiet}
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

function OwnProject({ application }: { application: MyApplication }) {
  const queryClient = useQueryClient();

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
    <ApplicationCard
      title={application.title}
      status={
        // Nobody answers an archived project's queue.
        application.archivedAt && application.myStatus === "pending" ? (
          <span className={`${statusClass("neutral")} shrink-0`}>Closed</span>
        ) : (
          <ApplicationChip status={application.myStatus} />
        )
      }
      leave={
        canWithdraw
          ? {
              label: leaving ? "Leave" : "Withdraw",
              question: leaving
                ? "Leave this project?"
                : "Withdraw your application?",
              pending: withdraw.isPending,
              run: () => withdraw.mutate({ initiativeId: application.id }),
            }
          : undefined
      }
      error={withdraw.error ? errorMessage(withdraw.error) : undefined}
    >
      <div className="mt-1 flex flex-wrap items-center gap-x-4">
        <p className={`${meta} break-words`}>
          {leaderLabel(application.leaderName)}
          {application.archivedAt ? " · archived" : ""}
        </p>
        {application.leaderEmail && (
          <a
            href={`mailto:${application.leaderEmail}`}
            className={`${inlineLink} inline-flex min-h-11 items-center text-[15px] break-all`}
          >
            {application.leaderEmail}
          </a>
        )}
      </div>
    </ApplicationCard>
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
  const loadError =
    open.error ??
    mine.error ??
    proposals.error ??
    (memberStatus.data ? null : memberStatus.error);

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

  // What counts against the limit: the server ignores an archived project.
  // Unknown while the read has no data, which is not the same as none.
  const held = mine.data
    ? applications.filter(
        (row) =>
          (row.myStatus === "pending" || row.myStatus === "accepted") &&
          !row.archivedAt,
      ).length
    : undefined;
  const hasRoom = held !== undefined && held < PROJECT_LIMIT;

  return (
    <main className={page}>
      <ClubHeader
        current="/initiatives"
        actions={
          portalContext?.isProjectLeader ? (
            <Link href="/lead" className={pillQuiet}>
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
                memberStatus.refetch(),
              ]);
            }}
            className={pillQuiet}
          >
            Retry
          </button>
        </div>
      )}

      {applications.length > 0 && (
        <section
          id="your-applications"
          aria-label="Your projects"
          className="mb-10 scroll-mt-6 space-y-3 md:mb-14"
        >
          {applications.map((application) => (
            <OwnProject key={application.id} application={application} />
          ))}
        </section>
      )}

      <div className="grid grid-cols-1 md:grid-cols-[minmax(0,1fr)_auto] md:items-center md:gap-x-6">
        <div className="flex flex-wrap items-baseline gap-x-4 gap-y-1 md:col-start-1 md:row-start-1">
          <h2 className={sectionTitle}>Open</h2>
          {held !== undefined && (
            <p className="text-base text-[var(--text-muted)]">
              {held} of {PROJECT_LIMIT} projects
            </p>
          )}
        </div>

        {!canApply && memberStatus.isSuccess && (
          <p className={`${body} mt-2 md:col-span-2 md:row-start-2`}>
            Members only.{" "}
            <Link
              href="/club#membership"
              className={`${inlineLink} inline-flex min-h-11 items-center`}
            >
              Join the club
            </Link>
          </p>
        )}

        {rows.length > 0 ? (
          <ul
            aria-live="polite"
            className="mt-2 grid grid-cols-1 items-start md:col-span-2 md:row-start-3 lg:grid-cols-2 lg:gap-x-12"
          >
            {rows.map(({ sent, initiative }) =>
              sent ? (
                <li key={`sent-${initiative.id}`} className={openRow}>
                  <p className="text-[15px] font-semibold text-[var(--success)]">
                    Applied to {initiative.title}
                  </p>
                  <a
                    href="#your-applications"
                    className={`${textLink} min-h-11`}
                  >
                    View
                  </a>
                </li>
              ) : (
                <OpenRow
                  key={initiative.id}
                  initiative={initiative}
                  canApply={canApply && hasRoom}
                  onApplied={confirmApplied}
                />
              ),
            )}
          </ul>
        ) : open.isError && !open.data ? null : (
          <p className="mt-3 text-base text-[var(--text-muted)] md:col-span-2 md:row-start-3">
            {reopens
              ? `Reopens ${reopens}`
              : applications.length > 0
                ? "Nothing else open"
                : "No open projects"}
          </p>
        )}

        <ProposeSection canPropose={canApply} />
      </div>

      {myProposals.length > 0 && (
        <section className="mt-12">
          <h2 className={sectionTitle}>Your proposals</h2>
          <ul className="mt-4 border-t border-[var(--border-subtle)]">
            {myProposals.map((proposal) => (
              <ProposalRow key={proposal.id} proposal={proposal} />
            ))}
          </ul>
        </section>
      )}
    </main>
  );
}
