"use client";

import type { DateLike } from "@/lib/rpc/time";
import { PageHeader } from "@/components/portal/page/PageHeader";
import { PageLoading } from "@/components/portal/page/PageLoading";
import { toDate } from "@/lib/rpc/time";
import { useLoginRedirect } from "@/lib/use-login-redirect";
import { useQuery } from "@connectrpc/connect-query";
import { useSession } from "next-auth/react";

import { BootcampService } from "@query/contract/gen/query/v1/bootcamp_pb";
import { ClubEventService } from "@query/contract/gen/query/v1/club_event_pb";
import { InitiativeService } from "@query/contract/gen/query/v1/initiative_pb";
import { MemberService } from "@query/contract/gen/query/v1/member_pb";
import { SubteamService } from "@query/contract/gen/query/v1/subteam_pb";
import { page } from "@query/ui/classes";

import type { Occurrence } from "./EventPanels";
import { CheckInPanel } from "./CheckInPanel";
import { RecentCheckInsPanel, UpcomingPanel, UpNextPanel } from "./EventPanels";
import { MembershipPanel } from "./MembershipPanel";
import { YourClubPanel } from "./YourClubPanel";

const UPCOMING_LIMIT = 5;

const time = (date?: DateLike) => (date ? toDate(date).getTime() : 0);

/**
 * The Club page, for everyone signed in: attending a meeting needs no
 * membership. A member reads top to bottom: what is next, how to check in,
 * membership, your place in the club, what is coming, and what you attended.
 * Somebody who is not a member gets the door job and what is happening first
 * and membership after, so it never sits between them and the scanner.
 * Hackathons are a separate system and appear nowhere here.
 */
export default function ClubPage() {
  const { data: session, status } = useSession();
  useLoginRedirect(status);
  const enabled = !!session;

  const memberStatus = useQuery(MemberService.method.checkStatus, undefined, {
    enabled,
  });
  const pass = useQuery(MemberService.method.myPass, undefined, { enabled });
  const myStats = useQuery(ClubEventService.method.myStats, undefined, {
    enabled,
  });
  const myEvents = useQuery(ClubEventService.method.myEvents, undefined, {
    enabled,
  });
  const allEvents = useQuery(ClubEventService.method.list, undefined, {
    enabled,
  });
  const bootcamp = useQuery(BootcampService.method.myProgress, undefined, {
    enabled,
  });
  const projects = useQuery(
    InitiativeService.method.myApplications,
    undefined,
    {
      enabled,
    },
  );
  const subteams = useQuery(SubteamService.method.myApplications, undefined, {
    enabled,
  });

  if (status === "loading" || !session || memberStatus.isPending) {
    return <PageLoading />;
  }

  // What is still ahead is decided against the clock at render, as on Home.
  // oxlint-disable-next-line react/purity
  const now = Date.now();
  // A meeting that has started stays listed while its door is open ("open" is
  // the server's word for check-in on and under a day old).
  const clubEvents: Occurrence[] = (allEvents.data?.items ?? [])
    .filter(
      (event) =>
        event.kind === "club" &&
        (time(event.eventDate) >= now || event.status === "open"),
    )
    .map((event) => ({
      id: event.id,
      title: event.title,
      date: event.eventDate as DateLike,
      place: event.location,
    }))
    .sort((a, b) => time(a.date) - time(b.date));

  // An enrolled member's next bootcamp session competes with the club events
  // for the "Up next" slot. Everything else is listed once, under it.
  const nextSession = (bootcamp.data?.sessions ?? [])
    .filter((row) => !row.past && row.eventDate)
    .sort((a, b) => time(a.eventDate) - time(b.eventDate))[0];
  const nextBootcamp: Occurrence | undefined = nextSession && {
    id: nextSession.id,
    title: nextSession.title,
    date: nextSession.eventDate as DateLike,
    place: nextSession.location,
    // Session titles usually read "Bootcamp week 6: deep learning" already.
    tag: /bootcamp/i.test(nextSession.title) ? undefined : "Bootcamp",
  };
  const next = [clubEvents[0], nextBootcamp]
    .filter((row): row is Occurrence => !!row)
    .sort((a, b) => time(a.date) - time(b.date))[0];
  const upcoming = clubEvents
    .filter((event) => event.id !== next?.id)
    .slice(0, UPCOMING_LIMIT);

  const checkIns = [...(myEvents.data?.items ?? [])].sort(
    (a, b) => time(b.checkedInAt) - time(a.checkedInAt),
  );

  const isMember = !!memberStatus.data?.isMember;
  // Keyed, so joining reorders these rather than remounting them: a remounted
  // membership status is a new live region, which announces nothing.
  const membership = (
    <MembershipPanel
      key="membership"
      state={{
        isMember,
        hasLapsed: !!memberStatus.data?.hasLapsed,
        expiresAt: memberStatus.data?.expiresAt,
        daysRemaining: memberStatus.data?.daysRemaining,
      }}
      bootcampTerm={bootcamp.data?.enrolled ? undefined : bootcamp.data?.term}
    />
  );
  const yourClub = (
    <YourClubPanel
      key="your-club"
      progress={bootcamp.data}
      projects={projects.data?.items ?? []}
      subteams={subteams.data?.items ?? []}
      isMember={isMember}
    />
  );
  const upcomingEvents = <UpcomingPanel key="upcoming" events={upcoming} />;
  const recentCheckIns = (
    <RecentCheckInsPanel
      key="recent"
      checkIns={checkIns}
      total={myStats.data?.totalEvents ?? 0}
    />
  );

  return (
    <main className={page}>
      <PageHeader
        title="Club"
        dek="Meetings, check-ins, membership, and your place in the club."
      />

      <div className="space-y-5">
        <UpNextPanel next={next} />
        <CheckInPanel hasPass={!!pass.data?.pass?.passCode} />
        {isMember ? (
          <>
            {membership}
            {yourClub}
            {upcomingEvents}
            {recentCheckIns}
          </>
        ) : (
          <>
            {upcomingEvents}
            {recentCheckIns}
            {membership}
            {yourClub}
          </>
        )}
      </div>
    </main>
  );
}
