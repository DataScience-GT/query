"use client";

import type { MembershipState } from "@/components/portal/MembershipStatus";
import { useState } from "react";
import Link from "next/link";
import {
  daysLeftLabel,
  MembershipStatus,
} from "@/components/portal/MembershipStatus";
import { Panel } from "@/components/portal/page/Panel";
import { recordingsFrom, termLabel } from "@/lib/public-events";
import { errorText } from "@/lib/rpc/errors";
import { useInvalidateMembership } from "@/lib/use-invalidate-membership";
import { useMutation, useQuery } from "@connectrpc/connect-query";
import { useSession } from "next-auth/react";

import { MemberService } from "@query/contract/gen/query/v1/member_pb";
import { Alert } from "@query/ui/Alert";
import {
  body,
  btnPrimary,
  btnSecondary,
  meta,
  textLink,
} from "@query/ui/classes";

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

/**
 * Joins or renews for free. `bootcampTerm` offers that semester's optional
 * bootcamp beside the button.
 */
function JoinForm({
  action,
  buttonClass,
  bootcampTerm,
}: {
  action: string;
  buttonClass: string;
  bootcampTerm?: string;
}) {
  const [bootcamp, setBootcamp] = useState(false);
  const fall = bootcampTerm && recordingsFrom(bootcampTerm);
  const invalidate = useInvalidateMembership();
  const join = useMutation(MemberService.method.join, {
    onSuccess: invalidate,
  });

  return (
    <>
      {bootcampTerm && (
        <label className="mt-3 flex min-h-11 cursor-pointer items-start gap-3">
          <input
            type="checkbox"
            checked={bootcamp}
            onChange={(e) => setBootcamp(e.target.checked)}
            className="mt-1 h-4 w-4 flex-shrink-0 accent-[var(--accent)]"
          />
          <span className={body}>
            <span className="font-semibold text-[var(--text-primary)]">
              {fall
                ? `Add the ${termLabel(fall)} bootcamp recordings`
                : `Add the ${termLabel(bootcampTerm)} bootcamp`}
            </span>
            <span className={`block ${meta}`}>
              {fall
                ? "One week opens every week. Free and optional."
                : "Free and optional. You can change it later."}
            </span>
          </span>
        </label>
      )}
      <button
        type="button"
        onClick={() => join.mutate({ bootcamp: !!bootcampTerm && bootcamp })}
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
 * An account made by email code has no name, and joined as "Member Member".
 * The line goes once the member row has a name of its own.
 */
function NameReminder() {
  const { data: session } = useSession();
  const nameless = !!session && !session.user?.name;
  const me = useQuery(MemberService.method.me, undefined, {
    enabled: nameless,
  });
  const member = me.data?.member;

  if (
    !nameless ||
    member?.firstName !== "Member" ||
    member.lastName !== "Member"
  ) {
    return null;
  }

  return (
    <p className="mt-3">
      <Link href="/settings?tab=membership" className={`${textLink} min-h-11`}>
        Add your name so officers can recognise you.
      </Link>
    </p>
  );
}

/**
 * Membership, anchored at /club#membership. It is free: somebody who is not a
 * member joins with one button, and a member sees their status until the last
 * 30 days, when they can renew. Only a first join offers the bootcamp: a renewal
 * that added it could replace an earlier semester's materials unwarned.
 * `bootcampTerm` is the semester to offer, undefined while it is unknown or
 * already added.
 */
export function MembershipPanel({
  state,
  bootcampTerm,
}: {
  state: MembershipState;
  bootcampTerm?: string;
}) {
  const { isMember, hasLapsed } = state;
  const neverJoined = !isMember && !hasLapsed;

  return (
    <Panel id="membership" title="Membership">
      <span ref={scrollIfTargeted} hidden />
      <MembershipStatus state={state} />
      {isMember && <NameReminder />}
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
          bootcampTerm={neverJoined ? bootcampTerm : undefined}
        />
      )}
    </Panel>
  );
}
