"use client";

import { use, useState } from "react";
import Link from "next/link";
import {
  ApplicationChip,
  InitiativeChip,
  initiativeState,
  seatLabel,
} from "@/components/portal/initiatives/chips";
import { LoadError } from "@/components/portal/LoadError";
import { PageHeader } from "@/components/portal/page/PageHeader";
import { PageLoading } from "@/components/portal/page/PageLoading";
import { errorText as errorMessage } from "@/lib/rpc/errors";
import { useLoginRedirect } from "@/lib/use-login-redirect";
import {
  createConnectQueryKey,
  useMutation,
  useQuery,
} from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { useSession } from "next-auth/react";

import type { InitiativeServiceGetByIdResponse } from "@query/contract/gen/query/v1/initiative_pb";
import { InitiativeService } from "@query/contract/gen/query/v1/initiative_pb";
import {
  body,
  btnDanger,
  btnPrimary,
  btnSecondary,
  label,
  meta,
  page,
  sectionTitle,
  textLink,
} from "@query/ui/classes";

type Applicant = InitiativeServiceGetByIdResponse["applicants"][number];

const errorText = "text-sm text-[var(--danger)]";
const quietAction =
  "text-sm font-semibold text-[var(--text-subtle)] transition-colors hover:text-[var(--danger)] disabled:opacity-50";
const factRow =
  "grid grid-cols-1 gap-1 border-b border-[var(--border-subtle)] py-3.5 sm:grid-cols-[200px_1fr] sm:gap-6";
const factValue = "text-[15px] font-semibold text-[var(--text-primary)]";

function ApplicantRow({
  initiativeId,
  applicant,
  full,
}: {
  initiativeId: string;
  applicant: Applicant;
  full: boolean;
}) {
  const queryClient = useQueryClient();
  const [confirmRemove, setConfirmRemove] = useState(false);
  const [wantResume, setWantResume] = useState(false);

  // Fetched on click, not with the queue: thirty applicants would otherwise
  // mean thirty PDFs on page load.
  const resume = useQuery(
    InitiativeService.method.applicantResume,
    { initiativeId, userId: applicant.userId },
    { enabled: wantResume },
  );

  const decide = useMutation(InitiativeService.method.decide, {
    onSuccess: async () => {
      await Promise.all([
        queryClient.invalidateQueries({
          queryKey: createConnectQueryKey({
            schema: InitiativeService.method.getById,
            input: { id: initiativeId },
            cardinality: undefined,
          }),
        }),
        // The list row carries the pending count, so leaving it alone keeps
        // offering a queue that is already empty.
        queryClient.invalidateQueries({
          queryKey: createConnectQueryKey({
            schema: InitiativeService.method.listMine,
            cardinality: undefined,
          }),
        }),
      ]);
    },
  });

  const send = (decision: "accepted" | "rejected") =>
    decide.mutate({ initiativeId, userId: applicant.userId, decision });

  return (
    <li className="border-b border-[var(--border-subtle)] py-5">
      <div className="flex flex-wrap items-start justify-between gap-4">
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
            <p className="text-[15px] font-semibold text-[var(--text-primary)]">
              {applicant.name ?? applicant.email}
            </p>
            <ApplicationChip status={applicant.status} side="leader" />
          </div>
          <p className={`${meta} mt-0.5`}>
            <a
              href={`mailto:${applicant.email}`}
              className="transition-colors hover:text-[var(--text-primary)]"
            >
              {applicant.email}
            </a>
          </p>
          {applicant.pitch && (
            <p
              className={`${body} mt-3 max-w-2xl border-l-2 border-[var(--border-medium)] pl-3 whitespace-pre-line`}
            >
              {applicant.pitch}
            </p>
          )}

          {applicant.resumeFileName &&
            (resume.data ? (
              <a
                href={resume.data.dataUrl}
                download={resume.data.fileName}
                className={`min-h-11 ${textLink} mt-3`}
              >
                Download {resume.data.fileName}
              </a>
            ) : (
              <button
                type="button"
                onClick={() => setWantResume(true)}
                disabled={resume.isFetching}
                className={`min-h-11 ${textLink} mt-3 disabled:opacity-50`}
              >
                {resume.isFetching
                  ? "Loading resume…"
                  : `Resume: ${applicant.resumeFileName}`}
              </button>
            ))}
          {resume.error && (
            <p aria-live="polite" className={`${errorText} mt-2`}>
              {errorMessage(resume.error)}
            </p>
          )}
        </div>

        <div className="flex shrink-0 flex-wrap items-center gap-3">
          {applicant.status === "pending" && (
            <>
              <button
                type="button"
                disabled={decide.isPending || full}
                onClick={() => send("accepted")}
                className={`min-h-11 ${btnPrimary}`}
              >
                Accept
              </button>
              <button
                type="button"
                disabled={decide.isPending}
                onClick={() => send("rejected")}
                className={`min-h-11 ${btnDanger}`}
              >
                Reject
              </button>
            </>
          )}

          {applicant.status === "rejected" && (
            <button
              type="button"
              disabled={decide.isPending || full}
              onClick={() => send("accepted")}
              className={`min-h-11 ${btnSecondary}`}
            >
              Accept after all
            </button>
          )}

          {applicant.status === "accepted" &&
            (confirmRemove ? (
              <>
                <span className="text-sm text-[var(--text-muted)]">
                  Take them off the team?
                </span>
                <button
                  type="button"
                  disabled={decide.isPending}
                  onClick={() => {
                    send("rejected");
                    setConfirmRemove(false);
                  }}
                  className={`min-h-11 ${btnDanger}`}
                >
                  Remove
                </button>
                <button
                  type="button"
                  onClick={() => setConfirmRemove(false)}
                  className={`min-h-11 ${btnSecondary}`}
                >
                  Cancel
                </button>
              </>
            ) : (
              <button
                type="button"
                onClick={() => setConfirmRemove(true)}
                className={quietAction}
              >
                Remove
              </button>
            ))}
        </div>
      </div>

      {decide.error && (
        <p className={`${errorText} mt-3`}>{errorMessage(decide.error)}</p>
      )}
    </li>
  );
}

function Group({
  title,
  rows,
  render,
}: {
  title: string;
  rows: Applicant[];
  render: (applicant: Applicant) => React.ReactNode;
}) {
  if (rows.length === 0) return null;
  return (
    <section className="mt-12">
      <div className="flex items-baseline justify-between gap-4">
        <h2 className={sectionTitle}>{title}</h2>
        <span className={`${meta} tabular-nums`}>{rows.length}</span>
      </div>
      <ul className="mt-4 border-t border-[var(--border-subtle)]">
        {rows.map(render)}
      </ul>
    </section>
  );
}

export default function LeadInitiativePage({
  params,
}: {
  params: Promise<{ id: string }>;
}) {
  const { id } = use(params);
  const { data: session, status } = useSession();
  // The query waits on the session, so a signed-out visitor is sent to sign in.
  useLoginRedirect(status);
  const detail = useQuery(
    InitiativeService.method.getById,
    { id },
    { enabled: !!session },
  );

  if (status === "loading" || detail.isPending) return <PageLoading />;

  const initiative = detail.data?.initiative;
  if (!detail.data || !initiative) {
    return (
      <main className={page}>
        <PageHeader
          title="This project did not load"
          back={{ href: "/lead", label: "Projects you lead" }}
          dek={detail.error ? undefined : "Project not found."}
        />
        {detail.error && (
          <LoadError
            message={errorMessage(detail.error)}
            onRetry={() => void detail.refetch()}
          />
        )}
      </main>
    );
  }

  const { applicants, accepted } = detail.data;
  const state = initiativeState(initiative);
  const full =
    initiative.maxMembers !== undefined && accepted >= initiative.maxMembers;

  const inState = (...wanted: string[]) =>
    applicants.filter((row) => wanted.includes(row.status));

  const row = (applicant: Applicant) => (
    <ApplicantRow
      key={applicant.userId}
      initiativeId={initiative.id}
      applicant={applicant}
      full={full}
    />
  );

  return (
    <main className={page}>
      {/* The dek says once, at the top, why every Accept below is off: the
          reason has to be readable without hovering a disabled button. */}
      <PageHeader
        title={initiative.title}
        back={{ href: "/lead", label: "Projects you lead" }}
        dek={
          [
            full &&
              "Every spot is taken. Raise the team size or remove somebody to accept more.",
            state === "draft" &&
              "This is a draft. Members can't see it or apply.",
          ]
            .filter(Boolean)
            .join(" ") || undefined
        }
      />

      <dl className="max-w-3xl border-t border-[var(--border-subtle)]">
        <div className={factRow}>
          <dt className={label}>Status</dt>
          <dd>
            <InitiativeChip state={state} />
          </dd>
        </div>
        <div className={factRow}>
          <dt className={label}>Team</dt>
          <dd className={factValue}>
            {seatLabel(accepted, initiative.maxMembers)}
          </dd>
        </div>
        {initiative.commitment && (
          <div className={factRow}>
            <dt className={label}>Commitment</dt>
            <dd className={factValue}>{initiative.commitment}</dd>
          </div>
        )}
      </dl>

      {applicants.length === 0 ? (
        <section className="mt-12">
          <h2 className={sectionTitle}>Applications</h2>
          <p className={`${body} mt-3 max-w-xl`}>Nobody has applied yet.</p>
          {state !== "open" && (
            <Link href="/lead" className={`${textLink} mt-4 min-h-11`}>
              Your projects
            </Link>
          )}
        </section>
      ) : (
        <>
          <Group
            title="Waiting on you"
            rows={inState("pending")}
            render={row}
          />
          <Group title="On the team" rows={inState("accepted")} render={row} />
          <Group
            title="Turned down and withdrawn"
            rows={inState("rejected", "withdrawn")}
            render={row}
          />
        </>
      )}
    </main>
  );
}
