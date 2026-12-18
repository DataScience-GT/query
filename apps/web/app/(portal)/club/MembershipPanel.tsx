"use client";

import type { MembershipState } from "@/components/portal/MembershipStatus";
import { useState } from "react";
import LinkStripeAccount, {
  formatPlanPrice,
} from "@/components/portal/LinkStripeAccount";
import { MembershipStatus } from "@/components/portal/MembershipStatus";
import { Panel, panelAction } from "@/components/portal/page/Panel";
import { MEMBERSHIP_CENTS, SEMESTER_MEMBERSHIP_CENTS } from "@/lib/pricing";

import { body, btnSecondary, meta } from "@query/ui/classes";

const RENEW_PROMPT_DAYS = 30;

const PAY_BLOCK_ID = "membership-pay";

/**
 * A link from another page (/club#membership) scrolls here when the page
 * mounts, but this panel can appear a moment later, once its data is in. A
 * ref callback with a stable identity runs once as the panel mounts and
 * finishes the job.
 */
function scrollIfTargeted(marker: HTMLElement | null) {
  if (marker && window.location.hash === "#membership") {
    marker.closest("section")?.scrollIntoView();
  }
}
const payBlock = "mt-5 max-w-md border-t border-[var(--border-subtle)] pt-5";

/**
 * Membership, anchored at /club#membership.
 *
 * A member sees their status and a "Renew" link that opens the payment block.
 * Everyone else sees why to join and what it costs: two short lines and a
 * "Become a member" button, so the plan picker and Pay do not push the rest of
 * the page down. The button (or a /club#membership link) opens the picker in
 * place, at every width, so the page has one teal button until somebody
 * chooses to pay. The picker stays mounted while folded, so a
 * payment made through Stripe but not yet linked still reconciles on load.
 *
 * `joinOpen` is held by the page because other links on it open this block too;
 * it also opens a member's renew block, as a /club#membership link means "pay".
 */
export function MembershipPanel({
  state,
  joinOpen,
  onJoinOpenChange,
}: {
  state: MembershipState;
  joinOpen: boolean;
  onJoinOpenChange: (open: boolean) => void;
}) {
  const endsSoon =
    typeof state.daysRemaining === "number" &&
    state.daysRemaining <= RENEW_PROMPT_DAYS;
  // A member's payment block opens on its own when the term is nearly over or
  // when they arrive from a "Renew" link; their own choice wins after that.
  const [renewChoice, setRenewChoice] = useState<boolean | null>(null);
  const renewing = renewChoice ?? (endsSoon || joinOpen);

  if (!state.isMember) {
    return (
      <Panel
        id="membership"
        title="Membership"
        action={
          joinOpen ? (
            <button
              type="button"
              onClick={() => onJoinOpenChange(false)}
              aria-expanded
              aria-controls={PAY_BLOCK_ID}
              className={panelAction}
            >
              Close
            </button>
          ) : undefined
        }
      >
        <span ref={scrollIfTargeted} hidden />
        <MembershipStatus state={state} />
        {!state.hasLapsed && (
          <p className={`${body} mt-3 max-w-xl`}>
            Members join club projects, subteams and the bootcamp. Check-in is
            open to everyone.
          </p>
        )}

        {!joinOpen && (
          <div className="mt-4">
            <p className={meta}>
              {formatPlanPrice(SEMESTER_MEMBERSHIP_CENTS)} per term ·{" "}
              {formatPlanPrice(MEMBERSHIP_CENTS)} per year
            </p>
            <button
              type="button"
              onClick={() => onJoinOpenChange(true)}
              aria-expanded={false}
              aria-controls={PAY_BLOCK_ID}
              className={`mt-3 w-full sm:w-auto ${btnSecondary}`}
            >
              Become a member
            </button>
          </div>
        )}

        <div
          id={PAY_BLOCK_ID}
          className={`${payBlock} ${joinOpen ? "" : "hidden"}`}
        >
          <LinkStripeAccount />
        </div>
      </Panel>
    );
  }

  return (
    <Panel id="membership" title="Membership">
      <span ref={scrollIfTargeted} hidden />
      <MembershipStatus
        state={state}
        action={
          <button
            type="button"
            onClick={() => setRenewChoice(!renewing)}
            aria-expanded={renewing}
            className={panelAction}
          >
            {renewing ? "Close" : "Renew"}
          </button>
        }
      />
      {renewing && (
        <div className={payBlock}>
          <LinkStripeAccount />
        </div>
      )}
    </Panel>
  );
}
