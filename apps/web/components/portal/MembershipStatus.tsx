import type { DateLike } from "@/lib/rpc/time";
import type { ReactNode } from "react";
import { longDate } from "@/lib/venue-time";

import type { Tone } from "@query/ui/classes";
import { body, meta, status } from "@query/ui/classes";

/** Days left are only worth a line once the term is nearly over. */
export const DAYS_LEFT_NOTICE = 30;

export type MembershipState = {
  isMember: boolean;
  hasLapsed: boolean;
  expiresAt?: DateLike;
  daysRemaining?: number;
};

/**
 * The status line, as words and a colour. Home and the Club page both draw
 * membership from this, so they never say it two ways.
 */
export function membershipLabel({
  isMember,
  hasLapsed,
  expiresAt,
}: MembershipState): { tone: Tone; text: string } {
  if (isMember) {
    return {
      tone: "success",
      text: expiresAt ? `Active until ${longDate(expiresAt)}` : "Active",
    };
  }
  if (hasLapsed) {
    return {
      tone: "warning",
      text: expiresAt ? `Lapsed on ${longDate(expiresAt)}` : "Lapsed",
    };
  }
  return { tone: "neutral", text: "Not a member" };
}

/** "12 days left" for a member whose term is nearly over, otherwise null. */
export function daysLeftLabel({
  isMember,
  daysRemaining,
}: MembershipState): string | null {
  if (
    !isMember ||
    typeof daysRemaining !== "number" ||
    daysRemaining > DAYS_LEFT_NOTICE
  ) {
    return null;
  }
  return `${daysRemaining} ${daysRemaining === 1 ? "day" : "days"} left`;
}

/**
 * The one place membership status is drawn: a status dot, the end date in long
 * form, and days left when the term is nearly over. The Club page owns it;
 * every other page links to /club#membership instead of drawing its own.
 * `action` sits on the right (a "Renew" link).
 */
export function MembershipStatus({
  state,
  action,
}: {
  state: MembershipState;
  action?: ReactNode;
}) {
  const { isMember, hasLapsed } = state;
  const { tone, text } = membershipLabel(state);
  const daysLeft = daysLeftLabel(state);

  return (
    <div className="flex flex-wrap items-start justify-between gap-x-6 gap-y-2">
      <div className="min-w-0">
        {isMember ? (
          <>
            <p className="flex flex-wrap items-center gap-x-3 gap-y-1">
              <span className={status(tone)}>{text}</span>
              {daysLeft && (
                <span className={`${meta} text-[var(--warning)]`}>
                  {daysLeft}
                </span>
              )}
            </p>
            <p className={`${body} mt-1.5 max-w-xl`}>
              Renew any time. The new term starts when this one ends, so nothing
              is lost by paying early.
            </p>
          </>
        ) : hasLapsed ? (
          <>
            <p className={status(tone)}>{text}</p>
            <p className={`${body} mt-1.5 max-w-xl`}>
              Renew to apply to club projects and subteams again.
            </p>
          </>
        ) : (
          <p className={status(tone)}>{text}</p>
        )}
      </div>
      {action}
    </div>
  );
}
