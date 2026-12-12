import { venueFormat } from "@/lib/venue-time";
import type { DateLike } from "@/lib/rpc/time";
export type SubteamApplicationStatus =
  | "pending"
  | "accepted"
  | "rejected"
  | "withdrawn"
  | "removed";
import { status as statusClass } from "@query/ui/classes";
import type { Tone } from "@query/ui/classes";

/**
 * One definition of each subteam state, shared by the member page and the
 * admin screen, so "Accepted" cannot end up green in one and grey in the other.
 */

const applicationTones: Record<
  SubteamApplicationStatus,
  { member: string; admin: string; tone: Tone }
> = {
  pending: { member: "Waiting on review", admin: "Waiting", tone: "warning" },
  accepted: { member: "On the team", admin: "Accepted", tone: "success" },
  rejected: { member: "Not this time", admin: "Rejected", tone: "neutral" },
  withdrawn: { member: "Withdrawn", admin: "Withdrawn", tone: "neutral" },
  removed: {
    member: "No longer on the team",
    admin: "Removed",
    tone: "neutral",
  },
};

// The contract carries a status as a plain string.
const isApplicationStatus = (
  status: string,
): status is SubteamApplicationStatus => status in applicationTones;

export function SubteamApplicationChip({
  status,
  side = "member",
}: {
  status: string;
  side?: "member" | "admin";
}) {
  if (!isApplicationStatus(status)) return null;
  const tone = applicationTones[status];
  return (
    <span className={`${statusClass(tone.tone)} shrink-0`}>{tone[side]}</span>
  );
}

/** Archived outranks open/closed: an archived subteam is closed whatever the flag says. */
export function SubteamChip({
  isOpen,
  archivedAt,
}: {
  isOpen: boolean;
  archivedAt?: DateLike | null;
}) {
  const [label, tone]: [string, Tone] =
    archivedAt != null
      ? ["Archived", "neutral"]
      : isOpen
        ? ["Taking applications", "accent"]
        : ["Applications closed", "neutral"];
  return <span className={`${statusClass(tone)} shrink-0`}>{label}</span>;
}

export const shortDate = (value?: DateLike) =>
  value
    ? venueFormat(value, {
        month: "short",
        day: "numeric",
        year: "numeric",
      })
    : "—";
