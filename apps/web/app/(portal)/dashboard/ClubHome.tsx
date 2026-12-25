"use client";

import type { MembershipState } from "@/components/portal/MembershipStatus";
import type { DateLike } from "@/lib/rpc/time";
import { useState } from "react";
import dynamic from "next/dynamic";
import Link from "next/link";
import { useEventCheckIn } from "@/components/portal/EventCheckIn";
import { daysLeftLabel } from "@/components/portal/MembershipStatus";
import { ClubWave } from "@/components/portal/page/ClubWave";
import { RaisedCard } from "@/components/portal/page/RaisedCard";
import { hackathonSlug } from "@/lib/hackathon-slug";
import { recordingsFrom, termLabel } from "@/lib/public-events";
import { toDate } from "@/lib/rpc/time";
import {
  eventWhen,
  longDate,
  monthDay,
  venueDayNumber,
  venueFormat,
  venueTime,
} from "@/lib/venue-time";
import { useQuery } from "@connectrpc/connect-query";
import { ArrowRight, Check, QrCode, ScanLine } from "lucide-react";
import { useSession } from "next-auth/react";

import { BootcampService } from "@query/contract/gen/query/v1/bootcamp_pb";
import { ClubEventService } from "@query/contract/gen/query/v1/club_event_pb";
import { InitiativeService } from "@query/contract/gen/query/v1/initiative_pb";
import { MemberService } from "@query/contract/gen/query/v1/member_pb";
import { SubteamService } from "@query/contract/gen/query/v1/subteam_pb";
import { page, pillPrimary, pillQuiet, status } from "@query/ui/classes";
import { Skeleton } from "@query/ui/Skeleton";

import type { HomeEdition } from "./HackathonHome";
import { HomeRow } from "./HomeRow";
import { JoinClubButton } from "./JoinClubButton";

// Opened on request, so the code-drawing library stays out of the first load.
const MemberPassCard = dynamic(() =>
  import("@/components/portal/MemberPassCard").then((m) => m.MemberPassCard),
);

const CHECK_INS_SHOWN = 3;

const textAction =
  "focus-visible:outline-accent inline-flex min-h-11 items-center gap-2 font-semibold text-[var(--text-primary)] focus-visible:outline-2 focus-visible:outline-offset-2";

const Arrow = () => (
  <ArrowRight
    aria-hidden="true"
    strokeWidth={1.8}
    className="text-accent h-5 w-5 shrink-0"
  />
);

const time = (date?: DateLike) => (date ? toDate(date).getTime() : 0);

/**
 * The club side of Home: the next club event, the pass and the scanner, then
 * membership, the bootcamp, projects, subteams and check-ins. With `alone` (no
 * hackathon side) the next event is the page's headline. Check-in is open to
 * everyone, member or not.
 */
export function ClubHome({
  alone,
  membership,
  edition,
  now,
}: {
  alone: boolean;
  /** `undefined` while the portal context loads. */
  membership: MembershipState | undefined;
  /** An open or announced edition, for the one line that points at it. */
  edition?: HomeEdition;
  now: Date;
}) {
  const { data: session } = useSession();
  const enabled = !!session;
  const events = useQuery(ClubEventService.method.list, undefined, {
    enabled,
  });
  const pass = useQuery(MemberService.method.myPass, undefined, { enabled });
  const myStats = useQuery(ClubEventService.method.myStats, undefined, {
    enabled,
  });
  const myEvents = useQuery(ClubEventService.method.myEvents, undefined, {
    enabled,
  });
  const bootcamp = useQuery(BootcampService.method.myProgress, undefined, {
    enabled,
  });
  const progress = bootcamp.data;
  const fall = progress && recordingsFrom(progress.term);
  const workshops = useQuery(BootcampService.method.workshops, undefined, {
    enabled: enabled && !!progress?.enrolled && !!fall,
  });
  const projects = useQuery(
    InitiativeService.method.myApplications,
    undefined,
    { enabled },
  );
  const subteams = useQuery(SubteamService.method.myApplications, undefined, {
    enabled,
  });

  const checkIn = useEventCheckIn();
  const [showPass, setShowPass] = useState(false);

  // A started meeting stays while its door is open, as on /club.
  const next = (events.data?.items ?? [])
    .filter(
      (event) =>
        event.kind === "club" &&
        (time(event.eventDate) >= now.getTime() || event.status === "open"),
    )
    .sort((a, b) => time(a.eventDate) - time(b.eventDate))[0];
  const date = next?.eventDate;
  // Compared by venue day, like "Today": a meeting from an earlier day is only
  // listed while its door is still open.
  const dayDiff = date ? venueDayNumber(date) - venueDayNumber(now) : 0;
  const soon = dayDiff < 0 ? "Check-in open" : dayDiff === 0 ? "Today" : "";

  const hasPass = !!pass.data?.pass?.passCode;
  const joinLabel =
    !membership || membership.isMember
      ? ""
      : membership.hasLapsed
        ? "Renew"
        : "Join the club";
  const needsJoin = !!joinLabel;

  const actions = (
    <>
      {needsJoin && (
        <JoinClubButton
          label={joinLabel}
          className={`${pillPrimary} h-[58px] md:h-16`}
        />
      )}
      {hasPass && (
        <button
          type="button"
          onClick={() => setShowPass(true)}
          className={`${needsJoin ? pillQuiet : pillPrimary} h-[58px] md:h-16`}
        >
          <QrCode aria-hidden="true" strokeWidth={1.8} className="h-5 w-5" />
          Show pass
        </button>
      )}
      <button
        type="button"
        onClick={checkIn.openScanner}
        disabled={checkIn.scannerOpen}
        className={`${needsJoin || hasPass ? pillQuiet : pillPrimary} h-[58px] md:h-16`}
      >
        <ScanLine aria-hidden="true" strokeWidth={1.8} className="h-5 w-5" />
        Scan code
      </button>
    </>
  );

  const allEvents = (
    <Link href="/events" className={textAction}>
      All events
      <Arrow />
    </Link>
  );

  // Applications still in play; a turned-down one is read on its own page.
  const active = (statusValue: string) =>
    statusValue === "accepted" || statusValue === "pending";
  // Left blank until the read answers: "None" would be a claim.
  const project =
    projects.data &&
    byStanding(
      projects.data.items
        .filter((a) => !a.archivedAt && active(a.myStatus))
        .map((a) => ({ name: a.title, standing: a.myStatus })),
    );
  const subteam =
    subteams.data &&
    byStanding(
      subteams.data.items
        .filter((a) => !a.subteamArchivedAt && active(a.status))
        .map((a) => ({ name: a.subteamName, standing: a.status })),
    );

  const nextWeek = (workshops.data?.items ?? [])
    .filter((w) => w.opensAt && !w.isPublished)
    .sort((a, b) => a.week - b.week)[0];
  const nextSession = (progress?.sessions ?? [])
    .filter((s) => !s.past && s.eventDate)
    .sort((a, b) => time(a.eventDate) - time(b.eventDate))[0];
  const bootcampNote = !progress
    ? ""
    : !progress.enrolled
      ? membership?.isMember
        ? "Join"
        : ""
      : nextWeek?.opensAt
        ? `Week ${nextWeek.week} opens ${monthDay(nextWeek.opensAt)}`
        : !fall && nextSession?.eventDate
          ? eventWhen(nextSession.eventDate)
          : "";

  const rows = (
    <ul>
      <HomeRow
        href="/club/bootcamp"
        label="Bootcamp"
        value={
          fall
            ? `${termLabel(fall)} recordings`
            : progress?.term
              ? termLabel(progress.term)
              : "Bootcamp"
        }
        note={bootcampNote}
      />
      <HomeRow
        href="/initiatives"
        label="Club projects"
        value={project?.name}
        note={project && <Standing standing={project.standing} />}
      />
      <HomeRow
        href="/subteams"
        label="Subteams"
        value={subteam?.name}
        note={subteam && <Standing standing={subteam.standing} />}
      />
    </ul>
  );

  const total = myStats.data?.totalEvents;
  const recent = [...(myEvents.data?.items ?? [])]
    .sort((a, b) => time(b.checkedInAt) - time(a.checkedInAt))
    .slice(0, CHECK_INS_SHOWN);
  const checkIns = (
    <div className="mt-2 md:mt-8">
      <Link
        href="/club#history"
        className="focus-visible:outline-accent flex min-h-[52px] items-center justify-between border-t border-[var(--border-subtle)] focus-visible:outline-2 md:min-h-11 md:border-t-0"
      >
        <span className="text-base font-bold text-[var(--text-primary)] md:text-[23px] md:tracking-[-0.03em]">
          Check-ins
        </span>
        <span className="flex items-center gap-3 text-[var(--text-subtle)]">
          {total}
          <span className="md:hidden">
            <Arrow />
          </span>
        </span>
      </Link>
      <ul className="hidden md:block">
        {recent.map((row) => (
          <li
            key={row.id}
            className="grid min-h-12 grid-cols-[18px_minmax(0,1fr)_auto] items-center gap-3 text-[15px]"
          >
            <Check
              aria-hidden="true"
              strokeWidth={1.8}
              className="h-[18px] w-[18px] text-[var(--text-subtle)]"
            />
            <span className="text-[var(--text-primary)]">
              {row.event?.title}
            </span>
            {row.checkedInAt && (
              <span className="font-mono text-sm text-[var(--text-subtle)]">
                {venueFormat(row.checkedInAt, {
                  month: "short",
                  day: "numeric",
                })}
                , {venueTime(row.checkedInAt)}
              </span>
            )}
          </li>
        ))}
      </ul>
    </div>
  );

  const modals = (
    <>
      {checkIn.modals}
      {showPass && <MemberPassCard onClose={() => setShowPass(false)} />}
    </>
  );

  if (alone) {
    return (
      <main className={page}>
        {modals}
        <div className="flex flex-col gap-4 md:flex-row md:items-start md:justify-between md:gap-8">
          <h1 className="portal-title min-w-0 text-[var(--text-primary)]">
            {events.isLoading ? (
              <Skeleton className="h-24 w-72 max-w-full rounded-[var(--radius-sm)]" />
            ) : (
              (next?.title ?? "Club")
            )}
          </h1>
          <div className="shrink-0 text-base text-[var(--text-primary)] md:pt-2 md:text-right md:text-[19px]">
            {soon && <p className={status("neutral")}>{soon}</p>}
            {date ? (
              <>
                <p>
                  {venueFormat(date, {
                    weekday: "long",
                    month: "long",
                    day: "numeric",
                  })}
                  <span className="md:hidden">, </span>
                  <span className="md:block">{venueTime(date)}</span>
                </p>
                {next?.location && (
                  <p className="text-[var(--text-secondary)]">
                    {next.location}
                  </p>
                )}
              </>
            ) : (
              !events.isLoading && <p>No events yet</p>
            )}
          </div>
        </div>
        <div className="mt-6 flex flex-col gap-2.5 md:mt-10 md:flex-row md:gap-3">
          {actions}
        </div>
        <div className="md:h-44">
          <ClubWave crop="home" />
        </div>

        <div className="flex flex-col items-start gap-2 md:flex-row md:items-center md:justify-between">
          <Membership membership={membership} />
          {allEvents}
        </div>
        <div className="mt-6 md:mt-12">{rows}</div>
        {checkIns}
        {edition && (
          <div className="mt-6 flex flex-col items-start gap-1 md:mt-10 md:flex-row md:items-center md:justify-between">
            <p className="text-[var(--text-subtle)]">
              {edition.name}{" "}
              {edition.status === "announced"
                ? "opens soon"
                : edition.registrationDeadline
                  ? `applications close ${monthDay(edition.registrationDeadline)}`
                  : "applications are open"}
            </p>
            <Link
              href={`/hackathons/${hackathonSlug(edition.name)}`}
              className={textAction}
            >
              {edition.status === "announced" ? "Interest list" : "Register"}
              <Arrow />
            </Link>
          </div>
        )}
      </main>
    );
  }

  return (
    <section
      aria-labelledby="club-title"
      className={`${page} !pt-12 md:!pt-20`}
    >
      {modals}
      <div className="flex flex-col gap-2 md:flex-row md:items-end md:justify-between">
        <h2
          id="club-title"
          className="font-[family-name:var(--font-display)] text-[60px] leading-[0.9] font-extrabold tracking-[-0.042em] text-[var(--text-primary)] md:text-[104px]"
        >
          Club
        </h2>
        <div className="md:text-right">
          <Membership membership={membership} />
        </div>
      </div>

      <div className="mt-6 grid grid-cols-1 items-start gap-6 md:mt-12 lg:grid-cols-[minmax(0,26rem)_minmax(0,1fr)] lg:gap-16">
        <RaisedCard aria-label="Next club event" className="flex flex-col">
          {events.isLoading ? (
            <Skeleton className="h-40 w-full rounded-[var(--radius-sm)]" />
          ) : date ? (
            <>
              <p aria-hidden="true" className="flex items-end gap-3">
                <span className="text-accent -ml-1 text-[92px] leading-[0.8] font-extrabold tracking-[-0.042em] md:text-[150px]">
                  {venueFormat(date, { day: "numeric" })}
                </span>
                <span className="text-2xl leading-none font-semibold text-[var(--text-primary)] md:text-[30px]">
                  {venueFormat(date, { month: "long" })}
                </span>
              </p>
              {soon && <p className={`mt-4 ${status("neutral")}`}>{soon}</p>}
              <h3 className="mt-5 text-2xl leading-tight font-bold tracking-[-0.04em] text-[var(--text-primary)] md:text-[32px]">
                {next?.title}
              </h3>
              <p className="mt-2 text-[var(--text-secondary)] md:text-[17px]">
                <span className="sr-only">{monthDay(date)}, </span>
                {[
                  venueFormat(date, { weekday: "long" }),
                  venueTime(date),
                  next?.location,
                ]
                  .filter(Boolean)
                  .join(", ")}
              </p>
            </>
          ) : (
            <h3 className="text-2xl font-bold tracking-[-0.04em] text-[var(--text-primary)] md:text-[32px]">
              No events yet
            </h3>
          )}
          <div className="mt-6 grid grid-cols-1 gap-2.5 md:grid-cols-[repeat(auto-fit,minmax(10rem,1fr))] [&>*]:!h-12">
            {actions}
          </div>
          <div className="mt-2">{allEvents}</div>
        </RaisedCard>

        <div className="min-w-0">
          {rows}
          {checkIns}
        </div>
      </div>
    </section>
  );
}

/** The application that says most: accepted over pending, then the count. */
function byStanding(items: { name: string; standing: string }[]) {
  const sorted = [...items].sort(
    (a, b) =>
      Number(b.standing === "accepted") - Number(a.standing === "accepted"),
  );
  const first = sorted[0];
  if (!first) return { name: "None", standing: "" };
  return {
    name:
      sorted.length > 1 ? `${first.name} +${sorted.length - 1}` : first.name,
    standing: first.standing,
  };
}

function Standing({ standing }: { standing: string }) {
  if (standing === "accepted") {
    return <span className={status("success")}>Joined</span>;
  }
  if (standing === "pending") {
    return <span className={status("warning")}>Pending</span>;
  }
  return null;
}

/** Where membership stands, and the renewal once the term is nearly over. */
function Membership({
  membership,
}: {
  membership: MembershipState | undefined;
}) {
  if (!membership) {
    return <Skeleton className="h-5 w-48 rounded-[var(--radius-sm)]" />;
  }
  const { isMember, hasLapsed, expiresAt } = membership;
  const daysLeft = daysLeftLabel(membership);

  return (
    <div role="status" className="text-[var(--text-subtle)]">
      <p>
        <b className="font-semibold text-[var(--text-primary)]">
          {isMember ? "Member" : hasLapsed ? "Lapsed" : "Not a member"}
        </b>
        {expiresAt && (isMember || hasLapsed) && (
          <span>
            {" "}
            {isMember ? "active until" : "on"} {longDate(expiresAt)}
          </span>
        )}
      </p>
      {daysLeft && (
        <p className="flex flex-wrap items-center gap-x-4">
          <span className="text-[var(--warning)]">{daysLeft}</span>
          <JoinClubButton label="Renew" className={textAction} />
        </p>
      )}
    </div>
  );
}
