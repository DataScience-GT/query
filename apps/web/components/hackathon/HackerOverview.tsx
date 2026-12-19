"use client";

import Image from "next/image";
import Link from "next/link";
import { HackerAnnouncements } from "@/components/hackathon/HackerAnnouncements";
import { venueDayTime } from "@/components/hackathon/points/format";
import { Panel, panelAction } from "@/components/portal/page/Panel";
import { isAdmitted, projectSubmitted } from "@/lib/hackathon-next-step";
import { toDate } from "@/lib/rpc/time";
import { eventWhen } from "@/lib/venue-time";
import { useQuery } from "@connectrpc/connect-query";

import { HackathonCheckInService } from "@query/contract/gen/query/v1/hackathon_checkin_pb";
import { TeamService } from "@query/contract/gen/query/v1/team_pb";
import {
  body,
  btnSecondary,
  label,
  meta,
  status,
  textLink,
} from "@query/ui/classes";
import { Skeleton } from "@query/ui/Skeleton";

const initials = (name?: string | null) =>
  (name ?? "?")
    .split(/\s+/)
    .map((part) => part[0])
    .filter(Boolean)
    .slice(0, 2)
    .join("")
    .toUpperCase();

/** How many upcoming events the schedule panel lists. */
export const UPCOMING_SHOWN = 3;

type Registration = {
  registrationStatus: string;
  teamId?: string | null;
  hasSubmittedProject?: boolean;
  team?: { name: string; currentMembers: number } | null;
};

function TeamPanel({
  hackathonId,
  registration,
}: {
  hackathonId: string;
  registration: Registration;
}) {
  const teamId = registration.teamId;
  // Every team of the edition comes back, with who sits on it; the page's
  // Team tab reads the same list, so opening it afterwards costs nothing.
  const teams = useQuery(
    TeamService.method.list,
    { hackathonId },
    { enabled: !!teamId },
  );
  const team = teams.data?.items.find((t) => t.id === teamId);
  const count = team?.currentMembers ?? registration.team?.currentMembers;

  if (!teamId) {
    return (
      <Panel
        id="overview-team"
        title="Team"
        action={
          <Link href="?tab=TEAMS" className={panelAction}>
            Find a team
          </Link>
        }
      >
        <p className={body}>
          You&apos;re not on a team yet. Join one, start your own, or submit on
          your own once submissions open.
        </p>
      </Panel>
    );
  }

  return (
    <Panel
      id="overview-team"
      title="Team"
      action={
        <Link href="?tab=TEAMS" className={panelAction}>
          Manage team
        </Link>
      }
    >
      <p className="text-[17px] leading-snug font-semibold text-[var(--text-primary)]">
        {team?.name ?? registration.team?.name}
      </p>
      {count !== undefined && (
        <p className={`mt-0.5 ${meta}`}>
          {count} {count === 1 ? "member" : "members"}
        </p>
      )}
      {team ? (
        <ul className="mt-4 space-y-3 border-t border-[var(--border-subtle)] pt-4">
          {team.participants.map((p) => (
            <li key={p.userId} className="flex items-center gap-3">
              {p.user?.image ? (
                <Image
                  unoptimized
                  src={p.user.image}
                  alt=""
                  width={32}
                  height={32}
                  className="rounded-full"
                />
              ) : (
                <div
                  aria-hidden="true"
                  className="flex h-8 w-8 shrink-0 items-center justify-center rounded-full bg-[var(--border-subtle)] text-[12px] font-semibold text-[var(--text-secondary)]"
                >
                  {initials(p.user?.name)}
                </div>
              )}
              <span className="min-w-0 flex-1">
                <span className="block truncate text-[15px] text-[var(--text-primary)]">
                  {p.user?.name ?? "Unknown"}
                </span>
                {p.user?.school && (
                  <span className={`block truncate ${meta}`}>
                    {p.user.school}
                  </span>
                )}
              </span>
              {p.userId === team.captainId && (
                <span className={meta}>Captain</span>
              )}
            </li>
          ))}
        </ul>
      ) : (
        teams.isLoading && (
          <div className="mt-4 space-y-3 border-t border-[var(--border-subtle)] pt-4">
            <Skeleton className="h-8 w-full rounded-full" />
            <Skeleton className="h-8 w-full rounded-full" />
          </div>
        )
      )}
    </Panel>
  );
}

function ProjectPanel({
  hackathonId,
  registration,
}: {
  hackathonId: string;
  registration: Registration;
}) {
  const checkedIn = registration.registrationStatus === "checked_in";
  // Both are held back until the hacker is through the door: before that the
  // registration's own flag is all there is to say. The edition's next step
  // reads the same two, so this costs no extra request.
  const submission = useQuery(
    TeamService.method.mySubmission,
    { hackathonId },
    { enabled: checkedIn },
  );
  const timing = useQuery(
    TeamService.method.submissionWindow,
    { hackathonId },
    { enabled: checkedIn },
  );

  if (checkedIn && (submission.isLoading || timing.isLoading)) {
    return (
      <Panel id="overview-project" title="Project">
        <Skeleton className="h-5 w-32" />
        <Skeleton className="mt-3 h-4 w-full" />
        <Skeleton className="mt-5 h-11 w-full rounded-[var(--radius-sm)]" />
      </Panel>
    );
  }

  const project = submission.data?.value;
  const submitted =
    registration.hasSubmittedProject || projectSubmitted(project);
  const times = timing.data;
  const open = times?.isOpen !== false;
  const closesAt = times?.closesAt ? toDate(times.closesAt) : null;
  const canSubmit = checkedIn && !submitted && open && !times?.notYetOpen;

  const hint = submitted
    ? (project?.name ?? "Your team's project is filed.")
    : !checkedIn
      ? "Submissions open once you're checked in at the door."
      : times?.cancelled
        ? "This hackathon was cancelled."
        : times?.notYetOpen
          ? `Submissions open ${times.opensAt ? eventWhen(times.opensAt) : "soon"}.`
          : open
            ? "Submissions are open."
            : "Submissions are closed.";

  return (
    <Panel id="overview-project" title="Project">
      <p className={status(submitted ? "success" : "neutral")}>
        {submitted ? "Submitted" : "Not submitted"}
      </p>
      <p
        className={`mt-2 ${submitted ? "text-[15px] font-semibold text-[var(--text-primary)]" : body}`}
      >
        {hint}
      </p>
      {closesAt && !submitted && (
        <dl className="mt-4 flex items-baseline justify-between gap-4 border-t border-[var(--border-subtle)] pt-4">
          <dt className={label}>Deadline</dt>
          <dd className="text-[15px] text-[var(--text-primary)]">
            {eventWhen(closesAt)}
          </dd>
        </dl>
      )}
      {canSubmit && (
        <Link
          href={`/submit?id=${hackathonId}`}
          className={`mt-5 min-h-11 w-full ${btnSecondary}`}
        >
          Submit project
        </Link>
      )}
      {submitted && times?.canEditExisting && (
        <Link
          href={`/submit?id=${hackathonId}`}
          className={`mt-3 min-h-11 ${textLink}`}
        >
          Edit submission
        </Link>
      )}
    </Panel>
  );
}

function SchedulePanel({
  hackathonId,
  now,
}: {
  hackathonId: string;
  now: Date;
}) {
  const events = useQuery(HackathonCheckInService.method.getEvents, {
    hackathonId,
  });
  // The query returns them in start order. Go always sets both times; an event
  // without them has nothing to show.
  const upcoming: {
    id: string;
    name: string;
    location: string;
    startsAt: Date;
  }[] = [];
  for (const e of events.data?.items ?? []) {
    if (!e.startTime || !e.endTime || toDate(e.endTime) <= now) continue;
    upcoming.push({
      id: e.id,
      name: e.name,
      location: e.location,
      startsAt: toDate(e.startTime),
    });
    if (upcoming.length === UPCOMING_SHOWN) break;
  }

  return (
    <Panel
      id="overview-schedule"
      title="Schedule"
      action={
        <Link href="?tab=SCHEDULE" className={panelAction}>
          Full schedule
        </Link>
      }
    >
      {events.isLoading ? (
        <div className="space-y-3">
          <Skeleton className="h-10 w-full" />
          <Skeleton className="h-10 w-full" />
        </div>
      ) : upcoming.length === 0 ? (
        <p className={body}>
          {events.data?.items.length
            ? "Nothing left on the schedule."
            : "The schedule hasn't been posted yet."}
        </p>
      ) : (
        <ul className="-my-3 divide-y divide-[var(--border-subtle)]">
          {upcoming.map((event) => (
            <li key={event.id} className="py-3">
              <p className="text-[15px] font-semibold text-[var(--text-primary)]">
                {event.name}
              </p>
              <p className={`mt-0.5 ${meta}`}>
                {venueDayTime(event.startsAt)}
                {event.location ? ` · ${event.location}` : ""}
              </p>
            </li>
          ))}
        </ul>
      )}
    </Panel>
  );
}

/**
 * The overview of a registered hacker: their team, their project, what
 * organizers announced and what is on next, as panels. The team and project
 * are for people who were accepted; the other two for anyone registered.
 */
export function HackerOverview({
  hackathonId,
  registration,
  now,
}: {
  hackathonId: string;
  registration: Registration;
  now: Date;
}) {
  const admitted = isAdmitted(registration.registrationStatus);
  return (
    <div className="grid grid-cols-1 items-start gap-5 lg:grid-cols-2">
      {admitted && (
        <TeamPanel hackathonId={hackathonId} registration={registration} />
      )}
      {admitted && (
        <ProjectPanel hackathonId={hackathonId} registration={registration} />
      )}
      <HackerAnnouncements hackathonId={hackathonId} />
      <SchedulePanel hackathonId={hackathonId} now={now} />
    </div>
  );
}
