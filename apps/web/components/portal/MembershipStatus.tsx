import type { DateLike } from "@/lib/rpc/time";
import type { ReactNode } from "react";
import { longDate } from "@/lib/venue-time";

import { body, meta, status } from "@query/ui/classes";

/** Days left are only worth a line once the term is nearly over. */
const SHOW_DAYS_LEFT_AT = 30;

export type MembershipState = {
  isMember: boolean;
  hasLapsed: boolean;
  expiresAt?: DateLike;
  daysRemaining?: number;
};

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
  const { isMember, hasLapsed, expiresAt, daysRemaining } = state;
  const endsSoon =
    typeof daysRemaining === "number" && daysRemaining <= SHOW_DAYS_LEFT_AT;

  return (
    <div className="flex flex-wrap items-start justify-between gap-x-6 gap-y-2">
      <div className="min-w-0">
        {isMember ? (
          <>
            <p className="flex flex-wrap items-center gap-x-3 gap-y-1">
              <span className={status("success")}>
                {expiresAt ? `Active until ${longDate(expiresAt)}` : "Active"}
              </span>
              {endsSoon && (
                <span className={`${meta} text-[var(--warning)]`}>
                  {daysRemaining} {daysRemaining === 1 ? "day" : "days"} left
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
            <p className={status("warning")}>
              {expiresAt ? `Lapsed on ${longDate(expiresAt)}` : "Lapsed"}
            </p>
            <p className={`${body} mt-1.5 max-w-xl`}>
              Renew to apply to club projects and subteams again.
            </p>
          </>
        ) : (
          <p className={status("neutral")}>Not a member</p>
        )}
      </div>
      {action}
    </div>
  );
}
