"use client";

import { LoadError } from "@/components/portal/LoadError";
import { PageHeader } from "@/components/portal/page/PageHeader";
import { PageLoading } from "@/components/portal/page/PageLoading";
import { isWithinEditionDates } from "@/lib/hackathon-next-step";
import { hackathonSlug } from "@/lib/hackathon-slug";
import { portalNavSections } from "@/lib/portal-nav";
import { toDate } from "@/lib/rpc/time";
import { useLoginRedirect } from "@/lib/use-login-redirect";
import { useNextStep } from "@/lib/use-next-step";
import { usePortalContext } from "@/lib/use-portal-context";
import { venueDayNumber } from "@/lib/venue-time";
import { useQuery } from "@connectrpc/connect-query";
import { ArrowRight } from "lucide-react";
import { useSession } from "next-auth/react";

import type { HackathonServiceRegistration } from "@query/contract/gen/query/v1/hackathon_pb";
import { HackathonService } from "@query/contract/gen/query/v1/hackathon_pb";
import { page } from "@query/ui/classes";

import { ClubHome } from "./ClubHome";
import { HackathonHome, offeredEditions } from "./HackathonHome";
import { JoinClubButton } from "./JoinClubButton";
import { JoinHome } from "./JoinHome";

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

/**
 * Home, by which sides this person is on (the same rule the menu uses):
 * hackathon over club, one of the two alone, or the two ways to join.
 */
export default function Dashboard() {
  const { data: session, status } = useSession();

  const {
    data: portalContext,
    isError: portalFailed,
    refetch: refetchPortal,
  } = usePortalContext();
  const {
    data: myRegs,
    isLoading: loadingRegs,
    isError: regsFailed,
    refetch: refetchRegs,
  } = useQuery(
    HackathonService.method.myRegistrations,
    undefined,
    {
      enabled: !!session,
      // An accepted hacker is waiting on the door scan. While an event runs,
      // re-read so the page flips to checked in without a reload.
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

  useLoginRedirect(status);

  if (status === "loading") return <PageLoading />;
  if (!session) return null;

  const sides = portalNavSections(portalContext, null, myRegs?.items).map(
    (section) => section.id,
  );
  const hackathonSide = sides.includes("hackathon");
  const clubSide = sides.includes("club");
  // Without these, Home would say there is nothing where nothing was read.
  const regsUnread = regsFailed && !myRegs;
  if ((portalFailed && !portalContext) || (regsUnread && !clubSide)) {
    return (
      <main className={page}>
        <PageHeader title="Home" />
        <LoadError
          message="Couldn't load this page"
          onRetry={() => void Promise.all([refetchPortal(), refetchRegs()])}
        />
      </main>
    );
  }
  const list = editions?.items ?? [];

  if (!hackathonSide && !clubSide) {
    return <JoinHome editions={list} loading={loadingEditions} now={now} />;
  }

  const member = portalContext?.member;
  const club = {
    membership: member && {
      isMember: !!member.isMember,
      hasLapsed: !!member.hasLapsed,
      expiresAt: member.expiresAt,
      daysRemaining: member.daysRemaining,
    },
    now,
    onRetry: () => void refetchPortal(),
  };

  if (!hackathonSide) {
    return <ClubHome alone edition={offeredEditions(list, now)[0]} {...club} />;
  }

  return (
    <main>
      {regsUnread ? (
        <div className={page}>
          <PageHeader title="Home" />
          <LoadError
            message="Couldn't load your hackathons"
            onRetry={() => void refetchRegs()}
          />
        </div>
      ) : (
        <HackathonHome
          alone={!clubSide}
          loading={loadingRegs || loadingEditions}
          registration={latestReg}
          venue={list.find((e) => e.id === latestReg?.hackathonId)?.location}
          nextStep={nextStep}
          stepLoading={stepLoading}
          editions={editions?.items}
          pastRegistrations={pastRegs.map((r) => ({
            id: r.id,
            name: r.hackathon.name,
            status: r.registrationStatus,
            slug: hackathonSlug(r.hackathon.name),
          }))}
          now={now}
          footer={
            <div className="mt-6">
              <JoinClubButton
                label="Join the club"
                className="focus-visible:outline-accent inline-flex min-h-11 items-center gap-2 font-semibold text-[var(--text-primary)] focus-visible:outline-2 focus-visible:outline-offset-2"
              >
                <ArrowRight
                  aria-hidden="true"
                  strokeWidth={1.8}
                  className="text-accent h-5 w-5"
                />
              </JoinClubButton>
            </div>
          }
        />
      )}
      {clubSide && <ClubHome alone={false} {...club} />}
    </main>
  );
}
