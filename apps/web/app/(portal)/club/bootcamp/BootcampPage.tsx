"use client";

import Link from "next/link";
import { BootcampAddOn } from "@/components/portal/BootcampAddOn";
import { BootcampMaterialsTable } from "@/components/portal/BootcampMaterialsTable";
import { PageHeader } from "@/components/portal/page/PageHeader";
import { PageLoading } from "@/components/portal/page/PageLoading";
import {
  BOOTCAMP_MEETING_TIME,
  BOOTCAMP_ROOM,
  BOOTCAMP_START_DATE,
  BOOTCAMP_WORKSPACE_URL,
} from "@/lib/bootcamp-schedule";
import {
  BOOTCAMP_ADDON_CENTS,
  formatCents,
  MEMBERSHIP_CENTS,
  SEMESTER_MEMBERSHIP_CENTS,
} from "@/lib/pricing";
import {
  bootcampBreakNote,
  sessionTitle,
  termLabel,
} from "@/lib/public-events";
import { errorText } from "@/lib/rpc/errors";
import { toDate } from "@/lib/rpc/time";
import { useLoginRedirect } from "@/lib/use-login-redirect";
import { eventWhen } from "@/lib/venue-time";
import { useQuery } from "@connectrpc/connect-query";
import { ExternalLink } from "lucide-react";
import { useSession } from "next-auth/react";

import type { BootcampServiceMyProgressResponse } from "@query/contract/gen/query/v1/bootcamp_pb";
import { BootcampService } from "@query/contract/gen/query/v1/bootcamp_pb";
import { MemberService } from "@query/contract/gen/query/v1/member_pb";
import { PublicSiteService } from "@query/contract/gen/query/v1/public_site_pb";
import { Alert } from "@query/ui/Alert";
import {
  body,
  btnPrimary,
  btnSecondary,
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

/**
 * Where and when it meets, and how far along you are: the things somebody
 * checks walking to class. Dates and the room come from the posted sessions;
 * the constants only stand in before a schedule is posted.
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
        {
          label: "Room",
          value: next.location ?? BOOTCAMP_ROOM ?? TO_BE_ANNOUNCED,
        },
      ]
    : last?.eventDate
      ? [
          { label: "Last session", value: eventWhen(last.eventDate) },
          { label: "Status", value: "This term's sessions have ended" },
        ]
      : [
          {
            label: "First session",
            value: BOOTCAMP_START_DATE ?? TO_BE_ANNOUNCED,
          },
          { label: "Time", value: BOOTCAMP_MEETING_TIME ?? TO_BE_ANNOUNCED },
          { label: "Room", value: BOOTCAMP_ROOM ?? TO_BE_ANNOUNCED },
        ];
  // 0 of 0 reads as a failure, so attendance waits for a first session.
  if (progress.held > 0) {
    rows.push({
      label: "Attended",
      value: `${progress.attended} of ${progress.held}`,
    });
  }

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

/** The posted weeks, so the offer can be judged before paying for it. */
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
 * What a member who is not in this term's bootcamp sees. While the term runs it
 * is the offer, with its weeks listed. Once every posted session is behind us it
 * says so instead of selling a term that is over.
 */
function NotEnrolled({ term }: { term: string }) {
  const memberStatus = useQuery(MemberService.method.checkStatus);
  const posted = useQuery(PublicSiteService.method.bootcampSessions, { term });
  const isMember = !!memberStatus.data?.isActive;

  if (posted.isPending) {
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
        Nine weeks of Python and data science, taught in person, with the
        notebooks to keep. It runs for one semester, so joining covers this term
        {isMember
          ? ""
          : ` — ${formatCents(BOOTCAMP_ADDON_CENTS)} on top of a membership (${formatCents(MEMBERSHIP_CENTS)} a year or ${formatCents(SEMESTER_MEMBERSHIP_CENTS)} a semester)`}
        .
      </p>

      {weeks.length > 0 && <WeekList weeks={weeks} />}

      {isMember ? (
        <BootcampAddOn term={termLabel(term)} />
      ) : (
        <Link href="/club#membership" className={`${btnPrimary} mt-6 min-h-11`}>
          Become a member
        </Link>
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

  return (
    <main className={page}>
      <PageHeader
        title="Bootcamp"
        kicker={
          data
            ? `${termLabel(data.term)}${enrolled ? " · Enrolled" : ""}`
            : undefined
        }
        dek={
          enrolled && data
            ? `Meeting details, notebooks, datasets, solutions and recordings for the ${termLabel(data.term)} cohort. Solutions and recordings go up after each in-person workshop.`
            : "Weekly in-person workshops in Python and data science."
        }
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

      {/* Enrolled members came for the room and time; everyone else needs the offer. */}
      {data && (
        <section className={sectionRule}>
          {enrolled ? (
            <MeetingCard progress={data} />
          ) : (
            <NotEnrolled term={data.term} />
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

      <div className="mt-10">
        <WorkspaceLink />
      </div>
    </main>
  );
}
