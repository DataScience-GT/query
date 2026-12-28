"use client";

import type { DateLike } from "@/lib/rpc/time";
import { ClubHeader } from "@/components/portal/ClubHeader";
import { LoadError } from "@/components/portal/LoadError";
import { PageLoading } from "@/components/portal/page/PageLoading";
import { toDate } from "@/lib/rpc/time";
import { useLoginRedirect } from "@/lib/use-login-redirect";
import { useQuery } from "@connectrpc/connect-query";
import { useSession } from "next-auth/react";

import { BootcampService } from "@query/contract/gen/query/v1/bootcamp_pb";
import { ClubEventService } from "@query/contract/gen/query/v1/club_event_pb";
import { MemberService } from "@query/contract/gen/query/v1/member_pb";
import { page } from "@query/ui/classes";

import type { Occurrence } from "./EventPanels";
import { CheckInPanel } from "./CheckInPanel";
import { RecentCheckInsPanel, UpcomingPanel, UpNextPanel } from "./EventPanels";
import { MembershipPanel } from "./MembershipPanel";

const UPCOMING_LIMIT = 5;

const time = (date?: DateLike) => (date ? toDate(date).getTime() : 0);

/**
 * The Club page, for everyone signed in: attending a meeting needs no
 * membership. What is next, how to check in, what else is coming, what you
 * attended, and membership. On a phone they stack in that order; from `lg` the
 * check-in and membership cards sit in a column on the right.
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
  // for the "Next event" slot. Everything else is listed once, under it.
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

  // A failed read must not read as "no events" or "never attended".
  const eventsFailed = allEvents.isError && !allEvents.data;
  const historyFailed =
    (myEvents.isError && !myEvents.data) || (myStats.isError && !myStats.data);
  const retry = () =>
    void Promise.all([
      memberStatus.refetch(),
      allEvents.refetch(),
      myEvents.refetch(),
      myStats.refetch(),
    ]);

  return (
    <main className={page}>
      <ClubHeader current="/club" />

      {/* The cards span both rows from lg, so neither column leaves a hole
          beside the other. */}
      <div className="flex flex-col gap-y-10 lg:grid lg:grid-cols-[minmax(0,1fr)_340px] lg:grid-rows-[auto_1fr] lg:gap-x-16 lg:gap-y-5 xl:grid-cols-[minmax(0,1fr)_400px]">
        {eventsFailed && !next ? (
          <LoadError message="Couldn't load events" onRetry={retry} />
        ) : (
          <UpNextPanel next={next} />
        )}
        <div className="flex flex-col gap-y-10 lg:col-start-2 lg:row-span-2 lg:row-start-1 lg:gap-y-5">
          <CheckInPanel hasPass={!!pass.data?.pass?.passCode} />
          {memberStatus.isError && !memberStatus.data ? (
            <LoadError
              message="Couldn't load your membership"
              onRetry={retry}
            />
          ) : (
            <MembershipPanel
              state={{
                isMember: !!memberStatus.data?.isMember,
                hasLapsed: !!memberStatus.data?.hasLapsed,
                expiresAt: memberStatus.data?.expiresAt,
                daysRemaining: memberStatus.data?.daysRemaining,
              }}
              bootcampTerm={
                bootcamp.data?.enrolled ? undefined : bootcamp.data?.term
              }
            />
          )}
        </div>
        <div className="flex min-w-0 flex-col gap-y-10 lg:gap-y-5">
          {eventsFailed ? (
            // With a bootcamp session on top, the error goes here instead.
            next && (
              <LoadError message="Couldn't load events" onRetry={retry} />
            )
          ) : (
            <UpcomingPanel events={upcoming} />
          )}
          {historyFailed ? (
            <LoadError message="Couldn't load your check-ins" onRetry={retry} />
          ) : (
            <RecentCheckInsPanel
              checkIns={checkIns}
              total={myStats.data?.totalEvents ?? 0}
            />
          )}
        </div>
      </div>
    </main>
  );
}
