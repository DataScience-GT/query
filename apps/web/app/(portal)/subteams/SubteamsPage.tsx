"use client";

import { useState } from "react";
import Link from "next/link";
import { PageHeader } from "@/components/portal/page/PageHeader";
import { PageLoading } from "@/components/portal/page/PageLoading";
import {
  shortDate,
  SubteamApplicationChip,
} from "@/components/portal/subteams/chips";
import { errorText as errorMessage } from "@/lib/rpc/errors";
import { useLoginRedirect } from "@/lib/use-login-redirect";
import {
  createConnectQueryKey,
  useMutation,
  useQuery,
} from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { useSession } from "next-auth/react";

import type {
  SubteamServiceListResponse,
  SubteamServiceMyApplicationsResponse,
} from "@query/contract/gen/query/v1/subteam_pb";
import { MemberService } from "@query/contract/gen/query/v1/member_pb";
import { SubteamService } from "@query/contract/gen/query/v1/subteam_pb";
import { Alert } from "@query/ui/Alert";
import {
  body,
  btnDanger,
  btnPrimary,
  btnSecondary,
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

type OpenSubteam = SubteamServiceListResponse["items"][number];
type MyApplication = SubteamServiceMyApplicationsResponse["items"][number];

const errorText = "text-sm text-[var(--danger)]";
const quietAction =
  "inline-flex min-h-11 items-center text-sm font-semibold text-[var(--text-subtle)] transition-colors hover:text-[var(--text-primary)] disabled:opacity-50";
const inlineLink =
  "font-semibold text-[var(--text-primary)] underline decoration-accent underline-offset-4 hover:decoration-[var(--text-primary)]";
const listRow = "border-b border-[var(--border-subtle)] py-5";
const quote = `${body} whitespace-pre-line border-l-2 border-[var(--border-medium)] pl-3`;

// Mirrors the router's limits, so the browser stops the typing rather than the
// server bouncing the whole form.
const MAX_ANSWER = 2000;
const MAX_NOTE = 1000;

function ApplyForm({
  subteam,
  onDone,
}: {
  subteam: OpenSubteam;
  onDone: () => void;
}) {
  const queryClient = useQueryClient();
  const [answers, setAnswers] = useState<Record<string, string>>({});
  const [note, setNote] = useState("");

  const join = useMutation(SubteamService.method.requestToJoin, {
    onSuccess: async () => {
      onDone();
      // Applying moves a subteam from one list to the other; refreshing one
      // alone renders it twice.
      await Promise.all([
        queryClient.invalidateQueries({
          queryKey: createConnectQueryKey({
            schema: SubteamService.method.list,
            cardinality: undefined,
          }),
        }),
        queryClient.invalidateQueries({
          queryKey: createConnectQueryKey({
            schema: SubteamService.method.myApplications,
            cardinality: undefined,
          }),
        }),
      ]);
    },
  });

  const missing = subteam.questions.some(
    (question) => question.required && !answers[question.id]?.trim(),
  );

  return (
    <form
      className="mt-5 space-y-5 border-t border-[var(--border-subtle)] pt-5"
      onSubmit={(event) => {
        event.preventDefault();
        join.mutate({
          subteamId: subteam.id,
          answers: subteam.questions.map((question) => ({
            questionId: question.id,
            answer: (answers[question.id] ?? "").trim(),
          })),
          note: note.trim() || undefined,
        });
      }}
    >
      {subteam.questions.map((question) => {
        const id = `answer-${subteam.id}-${question.id}`;
        return (
          <div key={question.id}>
            <label htmlFor={id} className={fieldLabel}>
              {question.prompt}
              {!question.required && (
                <span className="font-normal text-[var(--text-subtle)]">
                  {" "}
                  (optional)
                </span>
              )}
            </label>
            <textarea
              id={id}
              rows={3}
              required={question.required}
              maxLength={MAX_ANSWER}
              value={answers[question.id] ?? ""}
              onChange={(event) =>
                setAnswers((prev) => ({
                  ...prev,
                  [question.id]: event.target.value,
                }))
              }
              className={input}
            />
          </div>
        );
      })}

      <div>
        <label htmlFor={`note-${subteam.id}`} className={fieldLabel}>
          Anything else we should know?{" "}
          <span className="font-normal text-[var(--text-subtle)]">
            (optional)
          </span>
        </label>
        <textarea
          id={`note-${subteam.id}`}
          rows={2}
          maxLength={MAX_NOTE}
          value={note}
          onChange={(event) => setNote(event.target.value)}
          className={input}
        />
      </div>

      <div className="flex flex-wrap gap-3">
        <button
          type="submit"
          disabled={join.isPending || missing}
          className={`min-h-11 ${btnPrimary}`}
        >
          {join.isPending ? "Sending…" : "Send application"}
        </button>
        <button
          type="button"
          onClick={() => {
            join.reset();
            onDone();
          }}
          className={`min-h-11 ${btnSecondary}`}
        >
          Cancel
        </button>
      </div>

      {join.error && (
        <p aria-live="polite" className={errorText}>
          {errorMessage(join.error)}
        </p>
      )}
    </form>
  );
}

function SubteamCard({
  subteam,
  canApply,
}: {
  subteam: OpenSubteam;
  canApply: boolean;
}) {
  const [writing, setWriting] = useState(false);

  return (
    <li className={`${object} p-5`}>
      <div className="flex flex-wrap items-start justify-between gap-4">
        <div className="min-w-0 flex-1">
          <h3 className={itemTitle}>{subteam.name}</h3>
          {subteam.summary && (
            <p className="mt-1 text-[15px] leading-relaxed text-[var(--text-secondary)]">
              {subteam.summary}
            </p>
          )}
        </div>

        {subteam.myStatus ? (
          <SubteamApplicationChip status={subteam.myStatus} />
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

      {subteam.description && (
        <div className="mt-4">
          <p className={meta}>What you would do</p>
          <p className={`${body} mt-1 whitespace-pre-line`}>
            {subteam.description}
          </p>
        </div>
      )}

      {writing && (
        <ApplyForm subteam={subteam} onDone={() => setWriting(false)} />
      )}
    </li>
  );
}

function ApplicationRow({ application }: { application: MyApplication }) {
  const queryClient = useQueryClient();
  const [confirm, setConfirm] = useState(false);

  const withdraw = useMutation(SubteamService.method.withdraw, {
    onSuccess: async () => {
      await Promise.all([
        queryClient.invalidateQueries({
          queryKey: createConnectQueryKey({
            schema: SubteamService.method.list,
            cardinality: undefined,
          }),
        }),
        queryClient.invalidateQueries({
          queryKey: createConnectQueryKey({
            schema: SubteamService.method.myApplications,
            cardinality: undefined,
          }),
        }),
      ]);
    },
  });

  return (
    <li className={listRow}>
      <div className="flex flex-wrap items-start justify-between gap-4">
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
            <h3 className="text-[15px] font-semibold text-[var(--text-primary)]">
              {application.subteamName}
            </h3>
            <SubteamApplicationChip status={application.status} />
          </div>
          <p className={`${meta} mt-1`}>
            Applied {shortDate(application.appliedAt)}
            {application.subteamArchivedAt ? " · archived" : ""}
          </p>
          {application.decisionNote && (
            <p className={`${quote} mt-3`}>{application.decisionNote}</p>
          )}
          {application.answers.length > 0 && (
            <details className="mt-3">
              <summary className={`${quietAction} cursor-pointer`}>
                Your answers
              </summary>
              <dl className="mt-3 space-y-3">
                {application.answers.map((row) => (
                  <div key={row.questionId}>
                    <dt className={meta}>{row.prompt}</dt>
                    <dd className={`${body} mt-0.5 whitespace-pre-line`}>
                      {row.answer}
                    </dd>
                  </div>
                ))}
              </dl>
            </details>
          )}
        </div>

        {/* Only while nobody has decided: after that it is the admins' record. */}
        {application.status === "pending" &&
          (confirm ? (
            <span className="flex flex-wrap items-center gap-3">
              <span className="text-sm text-[var(--text-muted)]">
                Withdraw your application?
              </span>
              <button
                type="button"
                disabled={withdraw.isPending}
                onClick={() => {
                  withdraw.mutate({ applicationId: application.id });
                  setConfirm(false);
                }}
                className={`min-h-11 ${btnDanger}`}
              >
                Withdraw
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
              Withdraw
            </button>
          ))}
      </div>

      {withdraw.error && (
        <p className={`${errorText} mt-3`}>{errorMessage(withdraw.error)}</p>
      )}
    </li>
  );
}

export default function SubteamsPage() {
  const { data: session, status } = useSession();
  // Queries wait on the session, so a signed-out visitor otherwise sits on
  // the loading screen forever.
  useLoginRedirect(status);

  const open = useQuery(SubteamService.method.list, undefined, {
    enabled: !!session,
  });
  const mine = useQuery(SubteamService.method.myApplications, undefined, {
    enabled: !!session,
  });
  const memberStatus = useQuery(MemberService.method.checkStatus, undefined, {
    enabled: !!session,
  });

  if (status === "loading" || open.isPending || mine.isPending) {
    return <PageLoading />;
  }

  const subteams = open.data?.items ?? [];
  const applications = mine.data?.items ?? [];
  const canApply = !!memberStatus.data?.isActive;
  const loadError = open.error ?? mine.error;

  return (
    <main className={page}>
      <PageHeader
        title="Subteams"
        dek="The groups that run the club. Pick one you want to help with and tell us a little about yourself."
      />

      {loadError && (
        <div className="mb-6 flex flex-wrap items-center gap-3">
          <Alert size={14}>{errorMessage(loadError)}</Alert>
          <button
            type="button"
            onClick={() => {
              void Promise.all([open.refetch(), mine.refetch()]);
            }}
            className={`min-h-11 ${btnSecondary}`}
          >
            Retry
          </button>
        </div>
      )}

      {!canApply && memberStatus.isSuccess && (
        <p className={`${meta} mb-6 flex flex-wrap items-center gap-x-1.5`}>
          Applying needs an active membership.
          <Link
            href="/club#membership"
            className={`${inlineLink} inline-flex min-h-11 items-center`}
          >
            Become a member
          </Link>
        </p>
      )}

      <section>
        <h2 className={sectionTitle}>Taking applications</h2>
        {subteams.length > 0 ? (
          <ul className="mt-5 space-y-4">
            {subteams.map((subteam) => (
              <SubteamCard
                key={subteam.id}
                subteam={subteam}
                canApply={canApply}
              />
            ))}
          </ul>
        ) : (
          <EmptyState
            className="mt-3 max-w-xl"
            title="No subteams are taking applications right now"
            action={
              <span className="flex flex-wrap gap-x-6 gap-y-1">
                <Link href="/initiatives" className={`${textLink} min-h-11`}>
                  Browse club projects
                </Link>
                <Link href="/club#upcoming" className={`${textLink} min-h-11`}>
                  Upcoming meetings
                </Link>
              </span>
            }
          >
            Most subteams open at the start of a semester. Until then, join a
            club project or come to a meeting and ask what is being planned.
          </EmptyState>
        )}
      </section>

      {applications.length > 0 && (
        <section className="mt-12">
          <h2 className={sectionTitle}>Your applications</h2>
          <ul className="mt-4 border-t border-[var(--border-subtle)]">
            {applications.map((application) => (
              <ApplicationRow key={application.id} application={application} />
            ))}
          </ul>
        </section>
      )}
    </main>
  );
}
