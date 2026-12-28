"use client";

import { useState } from "react";
import Link from "next/link";
import { ApplicationCard } from "@/components/portal/ApplicationCard";
import { ClubHeader, openRow } from "@/components/portal/ClubHeader";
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
  fieldLabel,
  input,
  itemTitle,
  meta,
  page,
  pillPrimary,
  pillQuiet,
  sectionTitle,
} from "@query/ui/classes";

type OpenSubteam = SubteamServiceListResponse["items"][number];
type MyApplication = SubteamServiceMyApplicationsResponse["items"][number];

const errorText = "text-sm text-[var(--danger)]";
const quietAction =
  "inline-flex min-h-11 items-center text-sm font-semibold text-[var(--text-subtle)] transition-colors hover:text-[var(--text-primary)] disabled:opacity-50";
const inlineLink =
  "font-semibold text-[var(--text-primary)] underline decoration-accent underline-offset-4 hover:decoration-[var(--text-primary)]";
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
      className="mt-4 space-y-5"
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
          Anything else?{" "}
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
          className={pillPrimary}
        >
          {join.isPending ? "Sending…" : "Send"}
        </button>
        <button
          type="button"
          onClick={() => {
            join.reset();
            onDone();
          }}
          className={pillQuiet}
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

function OpenSubteamRow({
  subteam,
  canApply,
}: {
  subteam: OpenSubteam;
  canApply: boolean;
}) {
  const [writing, setWriting] = useState(false);
  // The summary leads, or the description without one; the rest of the
  // description is under "Details".
  const summary = subteam.summary?.trim();
  const description = subteam.description?.trim();
  const blurb = summary || description;
  const details = description && description !== summary ? description : null;

  return (
    <li className={openRow}>
      <div className="flex items-center justify-between gap-4">
        <div className="min-w-0">
          <h3 className={`${itemTitle} break-words`}>{subteam.name}</h3>
          {blurb && (
            <p className="mt-1 line-clamp-2 text-[15px] leading-normal text-[var(--text-muted)] md:text-base">
              {blurb}
            </p>
          )}
        </div>

        {!writing && canApply && (
          <button
            type="button"
            onClick={() => setWriting(true)}
            className={`shrink-0 ${pillQuiet}`}
          >
            Apply
          </button>
        )}
      </div>

      {details && (
        <details>
          <summary className={`${quietAction} cursor-pointer`}>Details</summary>
          <p className={`${body} whitespace-pre-line`}>{details}</p>
        </details>
      )}

      {writing && (
        <ApplyForm subteam={subteam} onDone={() => setWriting(false)} />
      )}
    </li>
  );
}

function OwnSubteam({ application }: { application: MyApplication }) {
  const queryClient = useQueryClient();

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
    <ApplicationCard
      title={application.subteamName}
      status={<SubteamApplicationChip status={application.status} />}
      // Only while nobody has decided: after that it is the admins' record.
      leave={
        application.status === "pending"
          ? {
              label: "Withdraw",
              question: "Withdraw your application?",
              pending: withdraw.isPending,
              run: () => withdraw.mutate({ applicationId: application.id }),
            }
          : undefined
      }
      error={withdraw.error ? errorMessage(withdraw.error) : undefined}
    >
      <p className={`${meta} mt-1`}>
        Applied {shortDate(application.appliedAt)}
        {application.subteamArchivedAt ? " · archived" : ""}
      </p>
      {application.decisionNote && (
        <p className={`${quote} mt-3`}>{application.decisionNote}</p>
      )}
      {application.answers.length > 0 && (
        <details className="mt-1">
          <summary className={`${quietAction} cursor-pointer`}>
            Your answers
          </summary>
          <dl className="mt-2 space-y-3">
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
    </ApplicationCard>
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

  const applications = mine.data?.items ?? [];
  // Already applied leads the page, so it is not offered a second time below.
  const subteams = (open.data?.items ?? []).filter((row) => !row.myStatus);
  const canApply = !!memberStatus.data?.isActive;
  const loadError =
    open.error ??
    mine.error ??
    (memberStatus.data ? null : memberStatus.error);

  return (
    <main className={page}>
      <ClubHeader current="/subteams" />

      {loadError && (
        <div className="mb-6 flex flex-wrap items-center gap-3">
          <Alert size={14}>{errorMessage(loadError)}</Alert>
          <button
            type="button"
            onClick={() => {
              void Promise.all([
                open.refetch(),
                mine.refetch(),
                memberStatus.refetch(),
              ]);
            }}
            className={pillQuiet}
          >
            Retry
          </button>
        </div>
      )}

      {/* Always here, so an application that lands in it is announced. */}
      <div aria-live="polite">
        {applications.length > 0 && (
          <section
            aria-label="Your subteams"
            className="mb-10 space-y-3 md:mb-14"
          >
            {applications.map((application) => (
              <OwnSubteam key={application.id} application={application} />
            ))}
          </section>
        )}
      </div>

      <section>
        <h2 className={sectionTitle}>Open</h2>

        {!canApply && memberStatus.isSuccess && (
          <p className={`${body} mt-2`}>
            Members only.{" "}
            <Link
              href="/club#membership"
              className={`${inlineLink} inline-flex min-h-11 items-center`}
            >
              Join the club
            </Link>
          </p>
        )}

        {subteams.length > 0 ? (
          <ul className="mt-2 grid grid-cols-1 items-start lg:grid-cols-2 lg:gap-x-12">
            {subteams.map((subteam) => (
              <OpenSubteamRow
                key={subteam.id}
                subteam={subteam}
                canApply={canApply}
              />
            ))}
          </ul>
        ) : open.isError && !open.data ? null : (
          <p className="mt-3 text-base text-[var(--text-muted)]">
            {applications.length > 0 ? "Nothing else open" : "No open subteams"}
          </p>
        )}
      </section>
    </main>
  );
}
