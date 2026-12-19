"use client";

import type { DateLike } from "@/lib/rpc/time";
import Link from "next/link";
import {
  daysLeftLabel,
  membershipLabel,
} from "@/components/portal/MembershipStatus";
import { Panel, panelAction } from "@/components/portal/page/Panel";
import { eventWhen, venueDayNumber } from "@/lib/venue-time";

import {
  body,
  btnSecondary,
  label,
  meta,
  status,
  textLink,
} from "@query/ui/classes";
import { Skeleton } from "@query/ui/Skeleton";

export type NextClubEvent = {
  id: string;
  title: string;
  date: DateLike;
  place?: string | null;
  /** The server says its door is open (on, and started under a day ago). */
  checkInOpen?: boolean;
};

export type ClubMembership = {
  isMember: boolean;
  hasLapsed: boolean;
  expiresAt?: DateLike;
  daysRemaining?: number;
};

/**
 * Club half of Home: the next club event, where membership stands, and the way
 * to check in. Check-in is open to everyone, member or not. Nothing here
 * mentions the hackathon.
 */
export function ClubPanel({
  loading,
  next,
  membership,
  now,
}: {
  loading: boolean;
  next: NextClubEvent | undefined;
  /** `undefined` while the portal context loads. */
  membership: ClubMembership | undefined;
  now: Date;
}) {
  const today = next && venueDayNumber(next.date) === venueDayNumber(now);

  return (
    <Panel id="club" title="Club">
      <h3 className={label}>Next club event</h3>
      {loading ? (
        <div className="mt-2 space-y-2">
          <Skeleton className="h-6 w-2/3 rounded-[var(--radius-sm)]" />
          <Skeleton className="h-4 w-1/2 rounded-[var(--radius-sm)]" />
        </div>
      ) : next ? (
        <div className="mt-1">
          <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-1">
            <p className="min-w-0 text-[17px] font-semibold text-[var(--text-primary)]">
              {next.title}
            </p>
            <span className={status("neutral")}>
              {/* From the server, not the clock, so hydration agrees. */}
              {next.checkInOpen
                ? "Check-in open"
                : today
                  ? "Today"
                  : "Upcoming"}
            </span>
          </div>
          <p className={`mt-1 ${meta}`}>
            {[eventWhen(next.date), next.place].filter(Boolean).join(" · ")}
          </p>
        </div>
      ) : (
        <p className={`mt-1 ${body}`}>No club events are scheduled yet.</p>
      )}

      <div className="mt-5 border-t border-[var(--border-subtle)] pt-5">
        <Membership membership={membership} />
      </div>

      <Link
        href="/club#checkin"
        className={`mt-5 min-h-11 w-full ${btnSecondary}`}
      >
        Check in
      </Link>
      <Link href="/club#upcoming" className={`mt-1 ${panelAction}`}>
        View all club events
      </Link>
    </Panel>
  );
}

function Membership({
  membership,
}: {
  membership: ClubMembership | undefined;
}) {
  if (!membership) {
    return <Skeleton className="h-5 w-1/2 rounded-[var(--radius-sm)]" />;
  }
  const { tone, text } = membershipLabel(membership);
  const daysLeft = daysLeftLabel(membership);

  return (
    <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-1">
      <span className={status(tone)}>{text}</span>
      {membership.isMember ? (
        daysLeft && (
          <span className={`${meta} text-[var(--warning)]`}>{daysLeft}</span>
        )
      ) : (
        <Link href="/club#membership" className={`min-h-11 ${textLink}`}>
          {membership.hasLapsed ? "Renew" : "Join the club"}
        </Link>
      )}
    </div>
  );
}
