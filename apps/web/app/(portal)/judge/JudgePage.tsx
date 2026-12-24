"use client";

import type { DateLike } from "@/lib/rpc/time";
import type { ReactNode } from "react";
import { useState } from "react";
import Link from "next/link";
import { DiscordCard } from "@/components/hackathon/DiscordCard";
import { JudgePassCard } from "@/components/judge/JudgeCheckIn";
import { PageHeader } from "@/components/portal/page/PageHeader";
import { PageLoading } from "@/components/portal/page/PageLoading";
import { errorText } from "@/lib/rpc/errors";
import { useIsClient } from "@/lib/use-is-client";
import { useLoginRedirect } from "@/lib/use-login-redirect";
import { usePortalContext } from "@/lib/use-portal-context";
import { venueFormat } from "@/lib/venue-time";
import {
  createConnectQueryKey,
  useMutation,
  useQuery,
} from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { useSession } from "next-auth/react";

import { HackathonService } from "@query/contract/gen/query/v1/hackathon_pb";
import { JudgeService } from "@query/contract/gen/query/v1/judge_pb";
import { JudgingDeskService } from "@query/contract/gen/query/v1/judging_desk_pb";
import {
  btnPrimary,
  btnSecondary,
  fieldHint,
  itemTitle,
  label,
  meta,
  page,
  sectionRule,
  status,
  textLink,
} from "@query/ui/classes";
import { EmptyState } from "@query/ui/EmptyState";
import { FormChipSelect } from "@query/ui/FormChipSelect";

// Statuses that take judge applications; judge.register enforces the same.
const APPLYING = new Set(["announced", "open", "closed", "in_progress"]);

function formatDates(start?: DateLike, end?: DateLike) {
  if (!start || !end) return "";
  const opts: Intl.DateTimeFormatOptions = { month: "short", day: "numeric" };
  return `${venueFormat(start, opts)} – ${venueFormat(end, { ...opts, year: "numeric" })}`;
}

// An approved judge accepts their spot here. A waiting one who applied before the
// in-person question existed is asked it here instead of in the whole form.
// The question comes first: an unanswered one is the thing to do, and editing
// the application is a quiet link under it.
function ApplicationActions({
  hackathonId,
  hackathonName,
  canAttendInPerson,
  approved,
  accepted,
}: {
  hackathonId: string;
  hackathonName: string;
  canAttendInPerson: boolean | null;
  approved: boolean;
  accepted: boolean;
}) {
  const queryClient = useQueryClient();
  const [answer, setAnswer] = useState("");
  const [error, setError] = useState("");
  const save = useMutation(JudgeService.method.setMyAttendance, {
    onSuccess: () =>
      queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: JudgeService.method.myApplications,
          cardinality: undefined,
        }),
      }),
    onError: (e) => setError(errorText(e)),
  });

  const send = (value: string, canAttend: boolean) => {
    // Two answers in flight could land in the wrong order.
    if (save.isPending) return;
    setAnswer(value);
    setError("");
    save.mutate({ hackathonId, canAttendInPerson: canAttend });
  };
  const card =
    "rounded-[var(--radius-md)] border border-[var(--border-subtle)] bg-[var(--bg-card)] p-4";
  const failed = error && (
    <p role="alert" className={`mt-2 ${fieldHint}`}>
      {error}
    </p>
  );

  return (
    <div className="mt-3 space-y-3">
      {approved && accepted && (
        <p className={status("success")}>Spot accepted</p>
      )}
      {approved && !accepted && canAttendInPerson === false && (
        <div className={card}>
          <p className={fieldHint}>
            You told us you can&apos;t make it. Changed your mind?
          </p>
          <button
            type="button"
            disabled={save.isPending}
            onClick={() => send("", true)}
            className={`${btnSecondary} mt-3 min-h-11`}
          >
            Yes, I&apos;ll be there
          </button>
          {failed}
        </div>
      )}
      {approved && !accepted && canAttendInPerson !== false && (
        <div className={card}>
          <p className={itemTitle}>Accept your spot</p>
          <p className={`mt-2 mb-3 ${fieldHint}`}>
            Judging is in person at Georgia Tech in Atlanta, on Sunday only. We
            can&apos;t pay for travel or lodging.
          </p>
          <FormChipSelect
            label="Can you make it?"
            options={["Yes, I'll be there", "I can't make it"]}
            value={answer}
            onChange={(value) => send(value, value === "Yes, I'll be there")}
          />
          {failed}
        </div>
      )}
      {!approved && canAttendInPerson == null && (
        <div className={card}>
          <FormChipSelect
            label={`Can you attend ${hackathonName} in person? Please answer so organizers can plan.`}
            options={["Yes", "No"]}
            value={answer}
            onChange={(value) => send(value, value === "Yes")}
          />
          <p className={`mt-2 ${fieldHint}`}>
            Judging is in person at Georgia Tech in Atlanta, on Sunday only. We
            can&apos;t pay for travel or lodging. You&apos;re welcome to join us
            earlier in the weekend, but nothing is scheduled for judges before
            Sunday.
          </p>
          {failed}
        </div>
      )}
      <Link
        href={`/judge/register?hackathonId=${hackathonId}&edit=1`}
        className={`${textLink} min-h-11`}
      >
        Edit application
      </Link>
    </div>
  );
}

/** A page section: the first has no rule above it, the rest start with one. */
function Block({ index, children }: { index: number; children: ReactNode }) {
  return (
    <div className={index === 0 ? "" : `mt-10 ${sectionRule}`}>{children}</div>
  );
}

export default function JudgePage() {
  const { data: session, status: authStatus } = useSession();
  const mounted = useIsClient();

  // isJudge covers a judge an organiser added by email, who has no application;
  // myApplications covers every edition the user applied to, approved or not.
  const { data: judgeStatus, isLoading: checkingJudge } = useQuery(
    JudgeService.method.isJudge,
    undefined,
    { enabled: !!session },
  );
  const { data: applications, isLoading: applicationsLoading } = useQuery(
    JudgeService.method.myApplications,
    undefined,
    { enabled: !!session },
  );
  const { data: hackathons, isLoading: hackathonsLoading } = useQuery(
    HackathonService.method.list,
    { limit: 50 },
  );
  // Staff can judge any edition without applying.
  const { data: portal } = usePortalContext();

  // The judge's own pass, from the desk context of the hackathon isJudge names.
  // Polled only while they are not checked in, so it clears once staff scan it.
  const deskHackathonId = judgeStatus?.isJudge ? judgeStatus.hackathonId : "";
  const { data: desk } = useQuery(
    JudgingDeskService.method.context,
    { hackathonId: deskHackathonId ?? "" },
    {
      enabled: !!session && !!deskHackathonId,
      refetchInterval: (query) =>
        query.state.data?.checkIn && !query.state.data.checkIn.checkedIn
          ? 15_000
          : false,
    },
  );

  // The approval email points here, so a signed-out visitor goes to sign in.
  useLoginRedirect(authStatus);

  if (
    !mounted ||
    authStatus === "loading" ||
    checkingJudge ||
    applicationsLoading ||
    hackathonsLoading
  ) {
    return <PageLoading />;
  }

  if (!session) return null;

  const byId = new Map((hackathons?.items ?? []).map((h) => [h.id, h]));

  const judgingIds = new Set(
    (applications?.items ?? [])
      .filter((a) => a.approved)
      .map((a) => a.hackathonId),
  );
  if (judgeStatus?.isJudge && judgeStatus.hackathonId) {
    judgingIds.add(judgeStatus.hackathonId);
  }
  if (portal?.isAdmin) {
    for (const h of hackathons?.items ?? []) {
      if (h.status === "in_progress") judgingIds.add(h.id);
    }
  }
  const waitingIds = new Set(
    (applications?.items ?? [])
      .filter((a) => !a.approved && !judgingIds.has(a.hackathonId))
      .map((a) => a.hackathonId),
  );
  const notApplied = (hackathons?.items ?? []).filter(
    (h) =>
      APPLYING.has(h.status) && !judgingIds.has(h.id) && !waitingIds.has(h.id),
  );
  const canApply = notApplied.filter((h) => !h.judgeApplicationsClosed);
  const full = notApplied.filter((h) => h.judgeApplicationsClosed);

  const applicationById = new Map(
    (applications?.items ?? []).map((a) => [a.hackathonId, a]),
  );
  // Editing is refused once the edition is over, so offer it only before then.
  const editable = (id: string) => {
    const h = byId.get(id);
    return !!h && APPLYING.has(h.status) && applicationById.has(id);
  };

  const actionsFor = (id: string) => {
    const application = applicationById.get(id);
    if (!application || !editable(id)) return null;
    return (
      <ApplicationActions
        hackathonId={id}
        hackathonName={byId.get(id)?.name ?? "this hackathon"}
        canAttendInPerson={application.canAttendInPerson ?? null}
        approved={application.approved}
        accepted={!!application.spotAcceptedAt}
      />
    );
  };

  const judging = [...judgingIds];
  const waiting = [...waitingIds];

  // The pass shows until staff have checked the judge in; the server sends no
  // pass id to staff with no roster row, who have nothing to scan.
  const passId = desk?.checkIn?.passId;
  const showPass =
    !!desk?.hackathon && !!passId && desk.checkIn?.checkedIn === false;
  // The row that gets the one filled button: judging day, with no pass to show first.
  const openNow = showPass
    ? undefined
    : judging.find((id) => byId.get(id)?.status === "in_progress");
  // With nothing else on the page, the first open application is the next step.
  const applyFirst = judging.length === 0 && waiting.length === 0;

  const blocks: ReactNode[] = [];

  if (showPass && desk?.hackathon && passId) {
    blocks.push(
      <JudgePassCard
        key="pass"
        hackathonId={desk.hackathon.id}
        hackathonName={desk.hackathon.name}
        passId={passId}
      />,
    );
  }

  if (judging.length > 0) {
    blocks.push(
      <section key="judging">
        <h2 className={label}>You are judging</h2>
        <ul className="mt-3 border-t border-[var(--border-subtle)]">
          {judging.map((id) => {
            const h = byId.get(id);
            const application = applicationById.get(id);
            // An unaccepted spot is the first thing to do, so it goes above the
            // Open judging button on a phone.
            const toAccept =
              !!application?.approved && !application.spotAcceptedAt;
            return (
              <li key={id} className="border-b border-[var(--border-subtle)]">
                <div
                  className={`flex flex-col gap-3 py-4 sm:flex-row sm:gap-4 ${toAccept ? "sm:items-start" : "sm:items-center"}`}
                >
                  <div className="min-w-0 flex-1">
                    <p className={`${itemTitle} truncate`}>
                      {h?.name ?? "Hackathon"}
                    </p>
                    {h && (
                      <p className={`mt-1 ${meta}`}>
                        {formatDates(h.startDate, h.endDate)}
                        {h.location ? ` · ${h.location}` : ""}
                      </p>
                    )}
                    {desk?.hackathon?.id === id &&
                      desk.checkIn?.checkedIn === true && (
                        <p className={`mt-2 ${status("success")}`}>
                          Checked in
                        </p>
                      )}
                    {toAccept && actionsFor(id)}
                  </div>
                  <Link
                    href={`/judge/${id}`}
                    className={`${id === openNow ? btnPrimary : btnSecondary} min-h-11 shrink-0`}
                  >
                    Open judging
                  </Link>
                </div>
                {!toAccept && editable(id) && (
                  <div className="pb-4">{actionsFor(id)}</div>
                )}
              </li>
            );
          })}
        </ul>
        {/* The card shows itself only to an approved judge, for the newest
            live hackathon. It can render an empty box, so this opens only when
            the box has something in it. */}
        <div className="mt-6 hidden has-[>div>*]:block">
          <DiscordCard secondary />
        </div>
      </section>,
    );
  }

  if (waiting.length > 0) {
    blocks.push(
      <section key="waiting">
        <h2 className={label}>Waiting for approval</h2>
        <ul className="mt-3 border-t border-[var(--border-subtle)]">
          {waiting.map((id) => (
            <li
              key={id}
              className="border-b border-[var(--border-subtle)] py-4"
            >
              <div className="flex items-center justify-between gap-4">
                <p className={`${itemTitle} truncate`}>
                  {byId.get(id)?.name ?? "Hackathon"}
                </p>
                <span className={`shrink-0 ${status("warning")}`}>
                  Under review
                </span>
              </div>
              {actionsFor(id)}
            </li>
          ))}
        </ul>
        <p className={`mt-3 ${meta}`}>
          You will get an email when an organizer approves you.
        </p>
      </section>,
    );
  }

  if (canApply.length > 0) {
    blocks.push(
      <section key="apply">
        <h2 className={label}>Taking judge applications</h2>
        <ul className="mt-3 border-t border-[var(--border-subtle)]">
          {canApply.map((h, i) => (
            <li
              key={h.id}
              className="flex flex-col gap-3 border-b border-[var(--border-subtle)] py-4 sm:flex-row sm:items-center sm:gap-4"
            >
              <div className="min-w-0 flex-1">
                <p className={`${itemTitle} truncate`}>{h.name}</p>
                <p className={`mt-1 ${meta}`}>
                  {formatDates(h.startDate, h.endDate)}
                </p>
              </div>
              <Link
                href={`/judge/register?hackathonId=${h.id}`}
                className={`${applyFirst && i === 0 ? btnPrimary : btnSecondary} min-h-11 shrink-0`}
              >
                Apply to judge
              </Link>
            </li>
          ))}
        </ul>
      </section>,
    );
  }

  if (full.length > 0) {
    blocks.push(
      <section key="full">
        <h2 className={label}>Judge applications closed</h2>
        <ul className="mt-3 border-t border-[var(--border-subtle)]">
          {full.map((h) => (
            <li
              key={h.id}
              className="border-b border-[var(--border-subtle)] py-4"
            >
              <p className={`${itemTitle} truncate`}>{h.name}</p>
              <p className={`mt-1 ${meta}`}>
                Judge applications are closed. We already have the maximum
                number of judges.
              </p>
            </li>
          ))}
        </ul>
      </section>,
    );
  }

  if (blocks.length === 0) {
    blocks.push(
      <EmptyState
        key="empty"
        title="Nothing to judge yet"
        action={
          <Link href="/hackathons" className={`${btnSecondary} min-h-11`}>
            See hackathons
          </Link>
        }
      >
        No hackathon is taking judge applications right now. When one opens, you
        can apply here, and an organizer approves you before judging day.
      </EmptyState>,
    );
  }

  return (
    <main className={page}>
      <PageHeader
        title="Judging"
        dek={
          judging.length > 0
            ? "On judging day, open your hackathon and scan the QR code at your room or table to take your seat."
            : canApply.length === 0 && full.length > 0
              ? "An organizer approves each judge before judging day."
              : "Apply to judge a hackathon. An organizer approves you before judging day."
        }
      />

      {blocks.map((block, i) => (
        <Block key={i} index={i}>
          {block}
        </Block>
      ))}
    </main>
  );
}
