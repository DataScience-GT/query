"use client";

import type { BootcampMaterialRow } from "@/components/portal/BootcampMaterialsTable";
import Link from "next/link";
import { BootcampWeeks } from "@/components/portal/BootcampWeeks";
import { ClubHeader } from "@/components/portal/ClubHeader";
import { LoadError } from "@/components/portal/LoadError";
import { PageLoading } from "@/components/portal/page/PageLoading";
import { BOOTCAMP_WORKSPACE_URL } from "@/lib/bootcamp-schedule";
import { recordingsFrom, termLabel } from "@/lib/public-events";
import { errorText } from "@/lib/rpc/errors";
import { toDate } from "@/lib/rpc/time";
import { useInvalidateMembership } from "@/lib/use-invalidate-membership";
import { useLoginRedirect } from "@/lib/use-login-redirect";
import { eventWhen } from "@/lib/venue-time";
import { useMutation, useQuery } from "@connectrpc/connect-query";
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
  fieldHint,
  meta,
  page,
  pillPrimary,
  pillQuiet,
  sectionTitle,
} from "@query/ui/classes";
import { confirmDialog } from "@query/ui/ConfirmDialog";
import { Skeleton } from "@query/ui/Skeleton";

const TO_BE_ANNOUNCED = "To be announced";

const empty = "mt-3 text-base text-[var(--text-muted)]";

const toRow = (w: BootcampServiceWorkshop): BootcampMaterialRow => ({
  ...w,
  eventDate: w.eventDate ? toDate(w.eventDate) : null,
  opensAt: w.opensAt ? toDate(w.opensAt) : null,
});

/**
 * Where and when it meets, and how far along you are: the things somebody
 * checks walking to class. All of it comes from the posted sessions.
 */
function MeetingFacts({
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
          { label: "Sessions", value: "Ended" },
        ]
      : [
          { label: "First session", value: TO_BE_ANNOUNCED },
          { label: "Room", value: TO_BE_ANNOUNCED },
        ];
  // 0 of 0 reads as a failure, so attendance waits for a first session.
  if (progress.held > 0) {
    rows.push({
      label: "Attended",
      value: `${progress.attended} of ${progress.held}`,
    });
  }

  return (
    <dl className="mt-4 flex flex-wrap gap-x-10 gap-y-3">
      {rows.map((row) => (
        <div key={row.label}>
          <dt className={meta}>{row.label}</dt>
          <dd className="mt-0.5 text-[17px] font-semibold text-[var(--text-primary)]">
            {row.value}
          </dd>
        </div>
      ))}
    </dl>
  );
}

/** Spring's heading: how far the recordings have opened. */
function Recordings({
  weeks,
  fall,
}: {
  weeks: BootcampServiceWorkshop[];
  fall: string;
}) {
  // The server leaves a week unpublished until it opens.
  const open = weeks.filter((w) => !w.opensAt || w.isPublished).length;

  return (
    <>
      <h2 className={sectionTitle}>
        {weeks.length > 0 ? `${open} of ${weeks.length} open` : "No weeks yet"}
      </h2>
      <p className={`${meta} mt-2`}>{termLabel(fall)} recordings</p>
    </>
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
      className={`w-full shrink-0 md:w-auto ${pillQuiet}`}
    >
      Open workspace
    </a>
  );
}

/**
 * What somebody who has not added this term's bootcamp sees. While the term runs
 * it shows the weeks, or in spring names the fall they were recorded in, and a
 * member joins here; anyone else joins the club first. It can be added all
 * term, since officers may post dates one week at a time. In spring, somebody
 * who added that fall already has every week, so there is nothing to add.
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
  const posted = useQuery(
    PublicSiteService.method.bootcampSessions,
    { term },
    { enabled: !fall },
  );
  const invalidate = useInvalidateMembership();
  const add = useMutation(BootcampService.method.setEnrolled, {
    onSuccess: invalidate,
  });

  if (fall && materialsTerm === fall) {
    return (
      <p className={body}>You already have every {termLabel(fall)} week.</p>
    );
  }

  // A disabled query stays pending, so spring does not wait on it.
  if ((!fall && posted.isPending) || memberStatus.isPending) {
    return (
      <Skeleton className="h-40 w-full max-w-xl rounded-[var(--radius-md)]" />
    );
  }

  // Or a member is told to join, and posted dates read as none.
  if (
    (posted.isError && !posted.data) ||
    (memberStatus.isError && !memberStatus.data)
  ) {
    return (
      <LoadError
        message="Couldn't load the bootcamp"
        onRetry={() => {
          void memberStatus.refetch();
          if (!fall) void posted.refetch();
        }}
      />
    );
  }

  const weeks: BootcampMaterialRow[] = (posted.data?.items ?? [])
    .filter((row) => row.eventDate)
    .sort(
      (a, b) =>
        toDate(a.eventDate ?? 0).getTime() - toDate(b.eventDate ?? 0).getTime(),
    )
    .map((row, index) => ({
      id: row.id,
      title: row.title,
      week: row.bootcampWeek ?? index + 1,
      eventDate: toDate(row.eventDate ?? 0),
      isPublished: false,
    }));

  return (
    <div>
      <h2 className={sectionTitle}>{termLabel(term)} bootcamp</h2>
      <p className={`${body} mt-3`}>
        {fall
          ? `${termLabel(fall)} recordings. Free.`
          : "8 weeks, in person. Free."}
      </p>

      {memberStatus.data?.isMember ? (
        <>
          <button
            type="button"
            disabled={add.isPending}
            onClick={() => add.mutate({ enrolled: true })}
            className={`mt-5 w-full md:w-auto ${pillPrimary}`}
          >
            {add.isPending ? "Joining…" : "Join bootcamp"}
          </button>
          {materialsTerm && (
            <p className={fieldHint}>
              This replaces the materials below, so download them first.
            </p>
          )}
          {add.error && (
            <Alert size={14} className="mt-3">
              {errorText(add.error)}
            </Alert>
          )}
        </>
      ) : (
        <Link
          href="/club#membership"
          className={`mt-5 w-full md:w-auto ${pillPrimary}`}
        >
          Join the club
        </Link>
      )}

      {!fall &&
        (weeks.length > 0 ? (
          <div className="mt-8">
            <BootcampWeeks
              rows={weeks}
              label={`${termLabel(term)} bootcamp weeks`}
              files={false}
            />
          </div>
        ) : (
          <p className={empty}>No dates yet</p>
        ))}
    </div>
  );
}

/** Takes this term's bootcamp off, once confirmed. */
function LeaveBootcamp({ term }: { term: string }) {
  const invalidate = useInvalidateMembership();
  const remove = useMutation(BootcampService.method.setEnrolled, {
    onSuccess: invalidate,
  });
  // Spring has no attendance to keep.
  const effect = recordingsFrom(term)
    ? "Its materials are hidden. You can add it again this term."
    : "Its materials are hidden and your attendance is kept. You can add it again this term.";

  return (
    <div>
      <button
        type="button"
        disabled={remove.isPending}
        onClick={async () => {
          if (
            !(await confirmDialog({
              title: `Leave the ${termLabel(term)} bootcamp?`,
              body: effect,
              confirmLabel: "Leave",
              tone: "danger",
            }))
          )
            return;
          remove.mutate({ enrolled: false });
        }}
        className="inline-flex min-h-11 items-center text-base font-medium text-[var(--text-primary)] underline underline-offset-4 disabled:opacity-50"
      >
        {remove.isPending ? "Leaving…" : "Leave bootcamp"}
      </button>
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
  const materials = workshops.data?.items ?? [];
  const materialsTerm = materials[0]?.term;
  const loadError = progress.error ?? workshops.error;

  return (
    <main className={page}>
      <ClubHeader current="/club/bootcamp" />

      {loadError && (
        <LoadError
          className="mb-6"
          message={errorText(loadError)}
          onRetry={() =>
            void Promise.all([progress.refetch(), workshops.refetch()])
          }
        />
      )}

      {/* Enrolled members came for the room and time, or in spring for what has
          opened; everyone else, the add-on. */}
      {data &&
        (enrolled ? (
          <div className="flex flex-col gap-4 md:flex-row md:items-end md:justify-between">
            <div className="min-w-0">
              {fall ? (
                workshops.data && <Recordings weeks={materials} fall={fall} />
              ) : (
                <>
                  <h2 className={sectionTitle}>{termLabel(data.term)}</h2>
                  <MeetingFacts progress={data} />
                </>
              )}
            </div>
            <WorkspaceLink />
          </div>
        ) : (
          <NotEnrolled term={data.term} materialsTerm={materialsTerm} />
        ))}

      {/* Scoped to the member's own cohort by the server, so a past cohort's
          files stay here after the term rolls. */}
      {materialsTerm ? (
        <section className="mt-8">
          {!enrolled && (
            <h2 className={`${sectionTitle} mb-3`}>
              {termLabel(materialsTerm)} materials
            </h2>
          )}
          <BootcampWeeks
            rows={materials.map(toRow)}
            label={`Bootcamp workshop materials for ${termLabel(materialsTerm)}`}
          />
        </section>
      ) : (
        enrolled &&
        !fall &&
        !workshops.error && <p className={empty}>No materials yet</p>
      )}

      <div className="mt-7 flex flex-col items-start gap-4">
        {!enrolled && <WorkspaceLink />}
        {data && enrolled && <LeaveBootcamp term={data.term} />}
      </div>
    </main>
  );
}
