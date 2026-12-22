"use client";

import type { MembershipState } from "@/components/portal/MembershipStatus";
import { useState } from "react";
import {
  daysLeftLabel,
  MembershipStatus,
} from "@/components/portal/MembershipStatus";
import { Panel } from "@/components/portal/page/Panel";
import { errorText } from "@/lib/rpc/errors";
import { useInvalidateMembership } from "@/lib/use-invalidate-membership";
import { useMutation } from "@connectrpc/connect-query";

import { MemberService } from "@query/contract/gen/query/v1/member_pb";
import { Alert } from "@query/ui/Alert";
import { body, btnPrimary, btnSecondary, meta } from "@query/ui/classes";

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

/** Joins or renews for free, with the optional bootcamp beside the button. */
function JoinForm({
  action,
  buttonClass,
  offerBootcamp,
}: {
  action: string;
  buttonClass: string;
  offerBootcamp: boolean;
}) {
  const [bootcamp, setBootcamp] = useState(false);
  const invalidate = useInvalidateMembership();
  const join = useMutation(MemberService.method.join, {
    onSuccess: invalidate,
  });

  return (
    <>
      {offerBootcamp && (
        <label className="mt-3 flex min-h-11 cursor-pointer items-start gap-3">
          <input
            type="checkbox"
            checked={bootcamp}
            onChange={(e) => setBootcamp(e.target.checked)}
            className="mt-1 h-4 w-4 flex-shrink-0 accent-[var(--accent)]"
          />
          <span className={body}>
            <span className="font-semibold text-[var(--text-primary)]">
              Add this semester&apos;s bootcamp
            </span>
            <span className={`block ${meta}`}>
              Free and optional. You can change it later.
            </span>
          </span>
        </label>
      )}
      <button
        type="button"
        onClick={() => join.mutate({ bootcamp })}
        disabled={join.isPending}
        className={`mt-3 w-full sm:w-auto ${buttonClass}`}
      >
        {join.isPending ? "Saving…" : action}
      </button>
      {join.error && (
        <Alert size={14} className="mt-3">
          {errorText(join.error)}
        </Alert>
      )}
    </>
  );
}

/**
 * Membership, anchored at /club#membership. It is free: somebody who is not a
 * member joins with one button, and a member sees their status until the last
 * 30 days, when they can renew. `bootcampAdded` hides the bootcamp checkbox
 * from somebody who already has this semester's.
 */
export function MembershipPanel({
  state,
  bootcampAdded,
}: {
  state: MembershipState;
  bootcampAdded: boolean;
}) {
  const { isMember, hasLapsed } = state;
  const neverJoined = !isMember && !hasLapsed;

  return (
    <Panel id="membership" title="Membership">
      <span ref={scrollIfTargeted} hidden />
      <MembershipStatus state={state} />
      {neverJoined && (
        <>
          <p className={`${body} mt-3 max-w-xl`}>
            Members join club projects, subteams and the bootcamp. Check-in is
            open to everyone.
          </p>
          <p className={`${meta} mt-4`}>Free for everyone</p>
        </>
      )}
      {(!isMember || daysLeftLabel(state)) && (
        <JoinForm
          action={neverJoined ? "Join the club" : "Renew for free"}
          // A member's "Show my pass" stays the page's teal button.
          buttonClass={isMember ? btnSecondary : btnPrimary}
          offerBootcamp={!bootcampAdded}
        />
      )}
    </Panel>
  );
}
