"use client";

import Link from "next/link";
import { ApplicationChip } from "@/components/portal/initiatives/chips";
import { Panel, panelAction } from "@/components/portal/page/Panel";
import { SubteamApplicationChip } from "@/components/portal/subteams/chips";
import { recordingsFrom, termLabel } from "@/lib/public-events";
import { toDate } from "@/lib/rpc/time";
import { eventWhen } from "@/lib/venue-time";

import type { BootcampServiceMyProgressResponse } from "@query/contract/gen/query/v1/bootcamp_pb";
import type { InitiativeServiceMyApplicationsResponse } from "@query/contract/gen/query/v1/initiative_pb";
import type { SubteamServiceMyApplicationsResponse } from "@query/contract/gen/query/v1/subteam_pb";
import { body, label, meta, textLink } from "@query/ui/classes";
import { EmptyState } from "@query/ui/EmptyState";

type Progress = BootcampServiceMyProgressResponse;
type ProjectApplication =
  InitiativeServiceMyApplicationsResponse["items"][number];
type SubteamApplication = SubteamServiceMyApplicationsResponse["items"][number];

function BootcampRow({ progress }: { progress?: Progress }) {
  if (!progress?.enrolled) {
    const fall = progress && recordingsFrom(progress.term);
    return (
      <div className="flex flex-wrap items-start justify-between gap-x-6 gap-y-1">
        <div className="min-w-0">
          <p className="text-[15px] font-semibold text-[var(--text-primary)]">
            Bootcamp
          </p>
          <p className={`${body} mt-1 max-w-xl`}>
            {fall
              ? `The ${termLabel(fall)} bootcamp as recordings, one more week each week.`
              : "Nine weeks of Python and data science, taught in person."}
          </p>
        </div>
        <Link href="/club/bootcamp" className={panelAction}>
          See the bootcamp
        </Link>
      </div>
    );
  }

  const next = [...progress.sessions]
    .filter((session) => !session.past)
    .sort(
      (a, b) =>
        (a.eventDate ? toDate(a.eventDate).getTime() : 0) -
        (b.eventDate ? toDate(b.eventDate).getTime() : 0),
    )[0];
  const share =
    progress.held > 0
      ? Math.min(100, Math.round((progress.attended / progress.held) * 100))
      : 0;

  return (
    <div>
      <div className="flex flex-wrap items-start justify-between gap-x-6 gap-y-1">
        <div className="min-w-0">
          <p className="text-[15px] font-semibold text-[var(--text-primary)]">
            Bootcamp
            <span className={`${meta} ml-2 font-normal`}>
              {termLabel(progress.term)}
            </span>
          </p>
          {/* 0 of 0 reads as a failure, so the line waits for a first session. */}
          {progress.held > 0 && (
            <p className={`${body} mt-1`}>
              {progress.attended} of {progress.held} sessions attended
            </p>
          )}
        </div>
        <Link href="/club/bootcamp" className={panelAction}>
          Open bootcamp
        </Link>
      </div>
      {progress.held > 0 && (
        <div
          role="progressbar"
          aria-label="Bootcamp sessions attended"
          aria-valuemin={0}
          aria-valuemax={progress.held}
          aria-valuenow={progress.attended}
          className="mt-3 h-1.5 w-full overflow-hidden rounded-full bg-[var(--bg-secondary)]"
        >
          <div
            className="bg-accent h-full rounded-full"
            style={{ width: `${share}%` }}
          />
        </div>
      )}
      {next && (
        <p className={`${meta} mt-3`}>
          Next: {next.title}
          {next.eventDate ? ` · ${eventWhen(next.eventDate)}` : ""}
        </p>
      )}
    </div>
  );
}

function ApplicationRows({
  projects,
  subteams,
}: {
  projects: ProjectApplication[];
  subteams: SubteamApplication[];
}) {
  if (projects.length === 0 && subteams.length === 0) {
    return (
      <EmptyState
        action={
          <span className="flex flex-wrap gap-x-6 gap-y-2">
            <Link href="/initiatives" className={`${textLink} min-h-11`}>
              Browse club projects
            </Link>
            <Link href="/subteams" className={`${textLink} min-h-11`}>
              See subteams
            </Link>
          </span>
        }
      >
        You have not applied to a project or subteam yet.
      </EmptyState>
    );
  }

  return (
    <ul>
      {projects.map((application) => (
        <li
          key={`project-${application.id}`}
          className="flex flex-wrap items-center justify-between gap-x-4"
        >
          <Link
            href="/initiatives"
            className="inline-flex min-h-11 min-w-0 items-center text-[15px] text-[var(--text-primary)] hover:underline"
          >
            {application.title}
            <span className={`${meta} ml-2`}>Project</span>
          </Link>
          <ApplicationChip status={application.myStatus} />
        </li>
      ))}
      {subteams.map((application) => (
        <li
          key={`subteam-${application.id}`}
          className="flex flex-wrap items-center justify-between gap-x-4"
        >
          <Link
            href="/subteams"
            className="inline-flex min-h-11 min-w-0 items-center text-[15px] text-[var(--text-primary)] hover:underline"
          >
            {application.subteamName}
            <span className={`${meta} ml-2`}>Subteam</span>
          </Link>
          <SubteamApplicationChip status={application.status} />
        </li>
      ))}
    </ul>
  );
}

/**
 * Bootcamp progress, then the member's project and subteam applications.
 * Somebody who is not a member cannot apply, so with nothing sent yet they see
 * where projects and subteams start instead of an empty list and apply links.
 * Membership sits right above it, so the line carries no link of its own.
 */
export function YourClubPanel({
  progress,
  projects,
  subteams,
  isMember,
}: {
  progress?: Progress;
  projects: ProjectApplication[];
  subteams: SubteamApplication[];
  isMember: boolean;
}) {
  const noApplications = projects.length === 0 && subteams.length === 0;

  return (
    <Panel id="your-club" title="Your club">
      <BootcampRow progress={progress} />
      <div className="mt-5 border-t border-[var(--border-subtle)] pt-5">
        {isMember || !noApplications ? (
          <>
            <p className={`${label} mb-2`}>Applications</p>
            <ApplicationRows projects={projects} subteams={subteams} />
          </>
        ) : (
          <p className={body}>
            Club projects and subteams open with membership.
          </p>
        )}
      </div>
    </Panel>
  );
}
