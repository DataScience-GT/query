"use client";

import Image from "next/image";
import Link from "next/link";
import { HackerAnnouncements } from "@/components/hackathon/HackerAnnouncements";
import { venueDayTime } from "@/components/hackathon/points/format";
import { Panel, panelAction } from "@/components/portal/page/Panel";
import { eventDayPoll } from "@/lib/event-days";
import { isAdmitted, projectSubmitted } from "@/lib/hackathon-next-step";
import { toDate } from "@/lib/rpc/time";
import { useQuery } from "@connectrpc/connect-query";

import { HackathonCheckInService } from "@query/contract/gen/query/v1/hackathon_checkin_pb";
import { TeamService } from "@query/contract/gen/query/v1/team_pb";
import { body, meta } from "@query/ui/classes";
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
        <p className={body}>No team</p>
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

/** Their filed project. Nothing until there is one: it is not filed here. */
function ProjectPanel({ hackathonId }: { hackathonId: string }) {
  const submission = useQuery(TeamService.method.mySubmission, { hackathonId });
  const project = submission.data?.value;
  if (!project || !projectSubmitted(project)) return null;

  return (
    <Panel id="overview-project" title="Project">
      <p className="text-[17px] font-semibold text-[var(--text-primary)]">
        {project.name}
      </p>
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
  const events = useQuery(
    HackathonCheckInService.method.getEvents,
    { hackathonId },
    { refetchInterval: (query) => eventDayPoll(query.state.data?.items) },
  );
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
          {events.data?.items.length ? "Nothing left" : "No schedule yet"}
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
 * organizers announced and what is on next, as panels. The team is for people
 * who were accepted, the project for those checked in; the other two for
 * anyone registered.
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
      {registration.registrationStatus === "checked_in" && (
        <ProjectPanel hackathonId={hackathonId} />
      )}
      <HackerAnnouncements hackathonId={hackathonId} />
      <SchedulePanel hackathonId={hackathonId} now={now} />
    </div>
  );
}
