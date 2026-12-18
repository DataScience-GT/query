import type { DateLike } from "@/lib/rpc/time";

import type { Tone } from "@query/ui/classes";
import { status as statusClass } from "@query/ui/classes";

type ApplicationStatus = "pending" | "accepted" | "rejected" | "withdrawn";
type InitiativeStatus = "proposed" | "declined" | "draft" | "open" | "closed";

/**
 * One definition of each state, shared by the member list, the leader's queue
 * and the admin screen — defining them per screen is how "Accepted" ends up
 * green in one place and grey in another.
 */

const applicationTones: Record<
  ApplicationStatus,
  { member: string; leader: string; tone: Tone }
> = {
  pending: {
    member: "Waiting on the leader",
    leader: "Undecided",
    tone: "warning",
  },
  accepted: {
    member: "On the team",
    leader: "Accepted",
    tone: "success",
  },
  rejected: {
    member: "Not this time",
    leader: "Rejected",
    tone: "neutral",
  },
  withdrawn: {
    member: "Withdrawn",
    leader: "Withdrawn",
    tone: "neutral",
  },
};

// The contract carries a status as a plain string.
const isApplicationStatus = (status: string): status is ApplicationStatus =>
  status in applicationTones;

export function ApplicationChip({
  status,
  side = "member",
}: {
  status: string;
  side?: "member" | "leader";
}) {
  if (!isApplicationStatus(status)) return null;
  const tone = applicationTones[status];
  return (
    <span className={`${statusClass(tone.tone)} shrink-0`}>{tone[side]}</span>
  );
}

/** Archived is a timestamp, not a status, but it outranks the other three. */
type InitiativeState = InitiativeStatus | "archived";

const initiativeTones: Record<InitiativeState, { label: string; tone: Tone }> =
  {
    proposed: {
      label: "Waiting on review",
      tone: "warning",
    },
    declined: { label: "Not approved", tone: "neutral" },
    draft: { label: "Draft", tone: "neutral" },
    open: {
      label: "Taking applications",
      tone: "accent",
    },
    closed: { label: "Applications closed", tone: "neutral" },
    archived: { label: "Archived", tone: "neutral" },
  };

const isInitiativeState = (state: string): state is InitiativeState =>
  state in initiativeTones;

export function initiativeState(initiative: {
  status: string;
  archivedAt?: DateLike | null;
}) {
  return initiative.archivedAt != null ? "archived" : initiative.status;
}

export function InitiativeChip({ state }: { state: string }) {
  if (!isInitiativeState(state)) return null;
  const tone = initiativeTones[state];
  return (
    <span className={`${statusClass(tone.tone)} shrink-0`}>{tone.label}</span>
  );
}

/**
 * A null cap is uncapped, not zero: "4 of 0 seats" reads as nobody can join. The
 * count stays, so leads and members can still see how big the team is.
 */
export function seatLabel(accepted: number, maxMembers?: number | null) {
  return maxMembers == null
    ? `${accepted} on the team · no cap`
    : `${accepted} of ${maxMembers} ${maxMembers === 1 ? "seat" : "seats"}`;
}

/**
 * Who runs it. Every project has a leader row, so a missing name means the
 * name is not available, not that nobody leads it.
 */
export function leaderLabel(leaderName?: string | null) {
  return `Led by ${leaderName || "a project leader"}`;
}
