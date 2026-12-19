"use client";

import type { DateLike } from "@/lib/rpc/time";
import { useEffect, useRef } from "react";
import { PageHeader } from "@/components/portal/page/PageHeader";
import { PageLoading } from "@/components/portal/page/PageLoading";
import {
  isWithinEditionDates,
  projectSubmitted,
} from "@/lib/hackathon-next-step";
import { hackathonSlug } from "@/lib/hackathon-slug";
import { toDate } from "@/lib/rpc/time";
import { useLoginRedirect } from "@/lib/use-login-redirect";
import { useNextStep } from "@/lib/use-next-step";
import {
  useInvalidatePortalContext,
  usePortalContext,
} from "@/lib/use-portal-context";
import { venueDayNumber } from "@/lib/venue-time";
import {
  createConnectQueryKey,
  useMutation,
  useQuery,
} from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { useSession } from "next-auth/react";

import type { HackathonServiceRegistration } from "@query/contract/gen/query/v1/hackathon_pb";
import { ClubEventService } from "@query/contract/gen/query/v1/club_event_pb";
import { HackathonService } from "@query/contract/gen/query/v1/hackathon_pb";
import { MemberService } from "@query/contract/gen/query/v1/member_pb";
import { StripeService } from "@query/contract/gen/query/v1/stripe_pb";
import { TeamService } from "@query/contract/gen/query/v1/team_pb";
import { page } from "@query/ui/classes";

import type { NextClubEvent } from "./ClubPanel";
import { ClubPanel } from "./ClubPanel";
import { HackathonPanel } from "./HackathonPanel";

// A message field is optional in the contract, but Go always sets a
// registration's edition and its dates.
function datedRegistrations(items: HackathonServiceRegistration[] = []) {
  return items.flatMap((r) => {
    const { hackathon } = r;
    return hackathon?.startDate && hackathon.endDate
      ? [
          {
            ...r,
            hackathon: {
              ...hackathon,
              startDate: hackathon.startDate,
              endDate: hackathon.endDate,
            },
          },
        ]
      : [];
  });
}

const time = (date?: DateLike) => (date ? toDate(date).getTime() : 0);

/**
 * Home. Two panels, hackathon first and club second, that never mix: the
 * hackathon is open to anyone with an account, the club is the paid
 * membership. Each leads with what this person does next.
 */
export default function Dashboard() {
  const { data: session, status } = useSession();

  const { data: portalContext } = usePortalContext();
  const { data: myRegs, isLoading: loadingRegs } = useQuery(
    HackathonService.method.myRegistrations,
    undefined,
    {
      enabled: !!session,
      // An accepted hacker is waiting on the door scan. While an event runs,
      // re-read so the panel flips to checked in without a reload.
      refetchInterval: (query) => {
        const today = venueDayNumber(new Date());
        return datedRegistrations(query.state.data?.items).some(
          (r) =>
            r.registrationStatus === "approved" &&
            venueDayNumber(r.hackathon.startDate) <= today &&
            today <= venueDayNumber(r.hackathon.endDate),
        )
          ? 30_000
          : false;
      },
    },
  );
  // The public list holds each edition's venue and what a newcomer can join.
  const { data: editions, isLoading: loadingEditions } = useQuery(
    HackathonService.method.list,
    {},
    { enabled: !!session },
  );
  const { data: clubEvents, isLoading: loadingClubEvents } = useQuery(
    ClubEventService.method.list,
    undefined,
    { enabled: !!session },
  );

  // oxlint-disable-next-line react/purity
  const now = new Date();
  // Somebody accepted to an event that is on today sees that one: it is the
  // one with their next step. Else the latest registration still on the
  // calendar.
  const regs = datedRegistrations(myRegs?.items);
  const eventReg = regs.find(
    (r) =>
      (r.registrationStatus === "approved" ||
        r.registrationStatus === "checked_in") &&
      r.hackathon.status !== "cancelled" &&
      isWithinEditionDates(r.hackathon, now),
  );
  const activeRegs = regs.filter((r) => toDate(r.hackathon.endDate) >= now);
  const pastRegs = regs.filter((r) => toDate(r.hackathon.endDate) < now);
  const latestReg = eventReg ?? activeRegs[0];

  const { step: nextStep, loading: stepLoading } = useNextStep({
    now,
    hackathon: latestReg?.hackathon,
    registration: latestReg,
  });

  // Same read the next step makes, so it costs nothing twice. The flag on the
  // registration covers a project filed before this page was opened.
  const mySubmission = useQuery(
    TeamService.method.mySubmission,
    { hackathonId: latestReg?.hackathonId ?? "" },
    { enabled: latestReg?.registrationStatus === "checked_in" },
  );
  const submitted =
    !!latestReg?.hasSubmittedProject ||
    projectSubmitted(mySubmission.data?.value);

  // A link made here changes membership, so the page has to re-read it, or
  // the club panel keeps offering to join to somebody who has already paid.
  const queryClient = useQueryClient();
  const invalidatePortalContext = useInvalidatePortalContext();
  const { mutate: attemptAutoLink } = useMutation(
    StripeService.method.attemptAutoLink,
    {
      onSuccess: (data) => {
        if (!data.success) return;
        void queryClient.invalidateQueries({
          queryKey: createConnectQueryKey({
            schema: MemberService.method.checkStatus,
            cardinality: undefined,
          }),
        });
        invalidatePortalContext();
      },
    },
  );
  // Once per visit. `session` changes identity on every refetch (window focus),
  // and each re-fire past the first only hits the server's 10s throttle.
  const autoLinkFired = useRef(false);
  useEffect(() => {
    if (status !== "authenticated" || autoLinkFired.current) return;
    autoLinkFired.current = true;
    attemptAutoLink({});
  }, [status, attemptAutoLink]);
  useLoginRedirect(status);

  if (status === "loading") return <PageLoading />;
  if (!session) return null;

  const nowMs = now.getTime();
  const nextClubEvent = (clubEvents?.items ?? [])
    // A started meeting stays while its door is open, as on /club.
    .filter(
      (event) =>
        event.kind === "club" &&
        (time(event.eventDate) >= nowMs || event.status === "open"),
    )
    .sort((a, b) => time(a.eventDate) - time(b.eventDate))
    .map((event): NextClubEvent => ({
      id: event.id,
      title: event.title,
      date: event.eventDate as DateLike,
      place: event.location,
      checkInOpen: event.status === "open",
    }))[0];

  const member = portalContext?.member;
  const venue = editions?.items.find(
    (e) => e.id === latestReg?.hackathonId,
  )?.location;

  return (
    <main className={page}>
      <PageHeader
        title="Home"
        dek="Your hackathon and club activity, kept separate."
      />

      <div className="grid grid-cols-1 gap-5 lg:grid-cols-2">
        <HackathonPanel
          loading={loadingRegs || loadingEditions}
          registration={latestReg}
          projectSubmitted={submitted}
          venue={venue}
          nextStep={nextStep}
          stepLoading={stepLoading}
          editions={editions?.items ?? []}
          pastRegistrations={pastRegs.map((r) => ({
            id: r.id,
            name: r.hackathon.name,
            status: r.registrationStatus,
            slug: hackathonSlug(r.hackathon.name),
          }))}
          now={now}
        />
        <ClubPanel
          loading={loadingClubEvents}
          next={nextClubEvent}
          membership={
            member && {
              isMember: !!member.isMember,
              hasLapsed: !!member.hasLapsed,
              expiresAt: member.expiresAt,
              daysRemaining: member.daysRemaining,
            }
          }
          now={now}
        />
      </div>
    </main>
  );
}
