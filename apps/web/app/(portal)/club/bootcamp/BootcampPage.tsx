"use client";

import { useState } from "react";
import Link from "next/link";
import { BootcampMaterialsTable } from "@/components/portal/BootcampMaterialsTable";
import { PageHeader } from "@/components/portal/page/PageHeader";
import { PageLoading } from "@/components/portal/page/PageLoading";
import { panelAction } from "@/components/portal/page/Panel";
import { BOOTCAMP_WORKSPACE_URL } from "@/lib/bootcamp-schedule";
import {
  bootcampBreakNote,
  recordingsFrom,
  sessionTitle,
  termLabel,
} from "@/lib/public-events";
import { errorText } from "@/lib/rpc/errors";
import { toDate } from "@/lib/rpc/time";
import { useInvalidateMembership } from "@/lib/use-invalidate-membership";
import { useLoginRedirect } from "@/lib/use-login-redirect";
import { eventWhen, monthDay } from "@/lib/venue-time";
import { useMutation, useQuery } from "@connectrpc/connect-query";
import { ExternalLink } from "lucide-react";
import { useSession } from "next-auth/react";

import type {
  BootcampServiceMyProgressResponse,
  BootcampServiceWorkshop,
} from "@query/contract/gen/query/v1/bootcamp_pb";
import { BootcampService } from "@query/contract/gen/query/v1/bootcamp_pb";
import { MemberService } from "@query/contract/gen/query/v1/member_pb";
import { PublicSiteService } from "@query/contract/gen/query/v1/public_site_pb";
import { Alert } from "@query/ui/Alert";
import {
  body,
  btnDanger,
  btnPrimary,
  btnSecondary,
  fieldHint,
  label,
  meta,
  page,
  sectionRule,
  sectionTitle,
  textLink,
} from "@query/ui/classes";
import { EmptyState } from "@query/ui/EmptyState";
import { Skeleton } from "@query/ui/Skeleton";

const TO_BE_ANNOUNCED = "To be announced";

function Facts({ rows }: { rows: { label: string; value: string }[] }) {
  return (
    <dl className="grid grid-cols-2 gap-x-8 gap-y-4 sm:grid-cols-4">
      {rows.map((row) => (
        <div key={row.label}>
          <dt className={label}>{row.label}</dt>
          <dd className="mt-1 text-[17px] font-semibold text-[var(--text-primary)]">
            {row.value}
          </dd>
        </div>
      ))}
    </dl>
  );
}

/**
 * Where and when it meets, and how far along you are: the things somebody
 * checks walking to class. All of it comes from the posted sessions.
 */
function MeetingCard({
  progress,
}: {
  progress: BootcampServiceMyProgressResponse;
}) {
  const byDate = [...progress.sessions]
    .filter((session) => session.eventDate)
    .sort(
      (a, b) =>
        toDate(a.eventDate ?? 0).getTime() - toDate(b.eventDate ?? 0).getTime(),
    );
  const next = byDate.find((session) => !session.past);
  const last = [...byDate].reverse().find((session) => session.past);

  const rows: { label: string; value: string }[] = next?.eventDate
    ? [
        { label: "Next session", value: eventWhen(next.eventDate) },
        { label: "Room", value: next.location ?? TO_BE_ANNOUNCED },
      ]
    : last?.eventDate
      ? [
          { label: "Last session", value: eventWhen(last.eventDate) },
          { label: "Status", value: "This term's sessions have ended" },
        ]
      : [
          { label: "First session", value: TO_BE_ANNOUNCED },
          { label: "Time", value: TO_BE_ANNOUNCED },
          { label: "Room", value: TO_BE_ANNOUNCED },
        ];
  // 0 of 0 reads as a failure, so attendance waits for a first session.
  if (progress.held > 0) {
    rows.push({
      label: "Attended",
      value: `${progress.attended} of ${progress.held}`,
    });
  }

  return <Facts rows={rows} />;
}

/** Spring's stand-in for the meeting card: how far the recordings have opened. */
function RecordingsCard({
  weeks,
  fall,
}: {
  weeks: BootcampServiceWorkshop[];
  fall: string;
}) {
  if (weeks.length === 0) {
    return (
      <p className={body}>
        No {termLabel(fall)} weeks are posted yet. They open here one a week.
      </p>
    );
  }
  // oxlint-disable-next-line react/purity
  const now = Date.now();
  const later = weeks
    .filter((w) => w.opensAt && toDate(w.opensAt).getTime() > now)
    .sort((a, b) => a.week - b.week);
  const next = later[0];
  const rows = [
    {
      label: "Open so far",
      value: `${weeks.length - later.length} of ${weeks.length} weeks open`,
    },
  ];
  if (next?.opensAt) {
    rows.push({
      label: "Opens next",
      value: `Week ${next.week}, ${monthDay(next.opensAt)}`,
    });
  }

  return <Facts rows={rows} />;
}

/** Hidden until the URL is set — a button that goes nowhere is worse. */
function WorkspaceLink() {
  if (!BOOTCAMP_WORKSPACE_URL) return null;

  return (
    <a
      href={BOOTCAMP_WORKSPACE_URL}
      target="_blank"
      rel="noopener noreferrer"
      className={`min-h-11 ${btnSecondary}`}
    >
      Open bootcamp workspace
      <ExternalLink aria-hidden="true" strokeWidth={1.75} className="h-4 w-4" />
    </a>
  );
}

/** The posted weeks, so somebody can see what they would be adding. */
function WeekList({
  weeks,
}: {
  weeks: { id: string; title: string; week?: number; date: Date }[];
}) {
  return (
    <ol className="mt-5 max-w-xl border-t border-[var(--border-subtle)]">
      {weeks.map((row, index) => (
        <li
          key={row.id}
          className="flex items-baseline gap-4 border-b border-[var(--border-subtle)] py-3"
        >
          <span className={`${meta} w-14 shrink-0 tabular-nums`}>
            Week {row.week ?? index + 1}
          </span>
          <span className="min-w-0 flex-1 text-[15px] text-[var(--text-primary)]">
            {sessionTitle(row.title)}
          </span>
          <span className={`${meta} shrink-0`}>{eventWhen(row.date)}</span>
        </li>
      ))}
    </ol>
  );
}

/**
 * What somebody who has not added this term's bootcamp sees. While the term runs
 * it lists the weeks, or in spring names the fall they were recorded in, and a
 * member adds it here; anyone else joins the club first. Once every posted
 * session is behind us it says so instead. In spring, somebody who added that
 * fall already has every week, so there is nothing to add.
 */
function NotEnrolled({
  term,
  materialsTerm,
}: {
  term: string;
  /** The term whose materials they hold, when they hold any. */
  materialsTerm?: string;
}) {
  const fall = recordingsFrom(term);
  const memberStatus = useQuery(MemberService.method.checkStatus);
  const posted = useQuery(PublicSiteService.method.bootcampSessions, { term });
  const invalidate = useInvalidateMembership();
  const add = useMutation(BootcampService.method.setEnrolled, {
    onSuccess: invalidate,
  });

  if (fall && materialsTerm === fall) {
    return (
      <p className={body}>You already have every {termLabel(fall)} week.</p>
    );
  }

  if (posted.isPending || memberStatus.isPending) {
    return (
      <Skeleton className="h-40 w-full max-w-xl rounded-[var(--radius-md)]" />
    );
  }

  const weeks = (posted.data?.items ?? [])
    .filter((row) => row.eventDate)
    .map((row) => ({
      id: row.id,
      title: row.title,
      week: row.bootcampWeek,
      date: toDate(row.eventDate ?? 0),
    }))
    .sort((a, b) => a.date.getTime() - b.date.getTime());
  // The term is over once every posted session is behind us.
  // oxlint-disable-next-line react/purity
  const now = Date.now();
  const termOver =
    weeks.length > 0 && weeks.every((row) => row.date.getTime() <= now);

  if (termOver) {
    return (
      <EmptyState
        title={`The ${termLabel(term)} bootcamp has ended`}
        action={
          <Link href="/bootcamp" className={`${textLink} min-h-11`}>
            About the bootcamp
          </Link>
        }
      >
        {bootcampBreakNote(true)}
      </EmptyState>
    );
  }

  return (
    <div>
      <h2 className={sectionTitle}>Join the {termLabel(term)} bootcamp</h2>
      <p className={`${body} mt-3 max-w-2xl`}>
        {fall
          ? `These are the recordings and notebooks of the ${termLabel(fall)} bootcamp, with one week opening every week. It is free and optional.`
          : "Nine weeks of Python and data science, taught in person, with the notebooks to keep. It is free, optional and runs for one semester."}
      </p>

      {!fall &&
        (weeks.length > 0 ? (
          <WeekList weeks={weeks} />
        ) : (
          <p className={`${meta} mt-3`}>{bootcampBreakNote(false)}</p>
        ))}

      {memberStatus.data?.isMember ? (
        <>
          <button
            type="button"
            disabled={add.isPending}
            onClick={() => add.mutate({ enrolled: true })}
            className={`${btnPrimary} mt-6 min-h-11`}
          >
            {add.isPending ? "Adding…" : "Add the bootcamp"}
          </button>
          <p className={fieldHint}>
            Free. You can remove it later.
            {materialsTerm &&
              " It replaces the earlier semester's materials below, so download what you want to keep first."}
          </p>
          {add.error && (
            <Alert size={14} className="mt-3">
              {errorText(add.error)}
            </Alert>
          )}
        </>
      ) : (
        <Link href="/club#membership" className={`${btnPrimary} mt-6 min-h-11`}>
          Join the club, it is free
        </Link>
      )}
    </div>
  );
}

// A stable identity, so it runs once as the confirm step appears and keeps
// keyboard users there.
const focusOnMount = (button: HTMLButtonElement | null) => button?.focus();

/** Takes this term's bootcamp off, after a confirm step in place of the button. */
function RemoveBootcamp({ term }: { term: string }) {
  const [confirming, setConfirming] = useState(false);
  const invalidate = useInvalidateMembership();
  const remove = useMutation(BootcampService.method.setEnrolled, {
    onSuccess: invalidate,
  });

  if (!confirming) {
    return (
      <button
        type="button"
        onClick={() => setConfirming(true)}
        className={panelAction}
      >
        Remove bootcamp
      </button>
    );
  }

  return (
    <div className="w-full max-w-xl">
      <p className={body}>
        Remove the {termLabel(term)} bootcamp?{" "}
        {recordingsFrom(term)
          ? "Its materials are hidden."
          : "Its materials are hidden and your attendance is kept."}{" "}
        You can add it again while the term is running.
      </p>
      <div className="mt-3 flex flex-wrap gap-3">
        <button
          type="button"
          disabled={remove.isPending}
          onClick={() => remove.mutate({ enrolled: false })}
          className={`min-h-11 ${btnDanger}`}
        >
          {remove.isPending ? "Removing…" : "Yes, remove it"}
        </button>
        <button
          type="button"
          ref={focusOnMount}
          onClick={() => {
            setConfirming(false);
            remove.reset();
          }}
          className={`min-h-11 ${btnSecondary}`}
        >
          Keep it
        </button>
      </div>
      {remove.error && (
        <Alert size={14} className="mt-3">
          {errorText(remove.error)}
        </Alert>
      )}
    </div>
  );
}

export default function BootcampPortalPage() {
  const { data: session, status: sessionStatus } = useSession();
  // Queries wait on the session, so a signed-out visitor otherwise sits on
  // the loading screen forever.
  useLoginRedirect(sessionStatus);
  const progress = useQuery(BootcampService.method.myProgress, undefined, {
    enabled: !!session,
  });
  const workshops = useQuery(BootcampService.method.workshops, undefined, {
    enabled: !!session,
  });

  if (
    sessionStatus === "loading" ||
    progress.isPending ||
    workshops.isPending
  ) {
    return <PageLoading />;
  }

  const data = progress.data;
  const enrolled = !!data?.enrolled;
  const fall = data && recordingsFrom(data.term);

  let dek = "Weekly in-person workshops in Python and data science.";
  if (fall) {
    dek = enrolled
      ? `Recordings, notebooks and solutions from the ${termLabel(fall)} bootcamp. One more week opens every week, and open weeks stay open.`
      : `The ${termLabel(fall)} bootcamp in Python and data science, as recordings and notebooks.`;
  } else if (enrolled && data) {
    dek = `Meeting details, notebooks, datasets, solutions and recordings for the ${termLabel(data.term)} cohort. Solutions and recordings go up after each in-person workshop.`;
  }

  return (
    <main className={page}>
      <PageHeader
        title="Bootcamp"
        kicker={
          data
            ? `${termLabel(data.term)}${enrolled ? " · Enrolled" : ""}`
            : undefined
        }
        dek={dek}
      />

      {progress.error && (
        <Alert size={14} className="mb-6">
          {errorText(progress.error)}
        </Alert>
      )}

      {workshops.error && (
        <Alert size={14} className="mb-6">
          {errorText(workshops.error)}
        </Alert>
      )}

      {/* Enrolled members came for the room and time, or in spring for what has
          opened; everyone else, the add-on. */}
      {data && (
        <section className={sectionRule}>
          {!enrolled ? (
            <NotEnrolled
              term={data.term}
              materialsTerm={workshops.data?.items[0]?.term}
            />
          ) : !fall ? (
            <MeetingCard progress={data} />
          ) : (
            workshops.data && (
              <RecordingsCard weeks={workshops.data.items} fall={fall} />
            )
          )}
        </section>
      )}

      {/* Scoped to the member's own cohort by the server, so a past cohort's
          files stay here after the term rolls. */}
      {(enrolled || (workshops.data?.items.length ?? 0) > 0) && (
        <section className="mt-12">
          <h2 className={sectionTitle}>Weekly materials</h2>
          <div className="mt-4">
            <BootcampMaterialsTable
              rows={(workshops.data?.items ?? []).map((w) => ({
                ...w,
                eventDate: w.eventDate ? toDate(w.eventDate) : null,
                opensAt: w.opensAt ? toDate(w.opensAt) : null,
              }))}
              term={
                data
                  ? termLabel(workshops.data?.items[0]?.term ?? data.term)
                  : ""
              }
            />
          </div>
        </section>
      )}

      <div className="mt-10 flex flex-wrap items-center justify-between gap-4">
        <WorkspaceLink />
        {data && enrolled && <RemoveBootcamp term={data.term} />}
      </div>
    </main>
  );
}
