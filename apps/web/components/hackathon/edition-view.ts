import type { DateLike } from "@/lib/rpc/time";
import { registrationOpen } from "@/lib/hackathon-next-step";
import { hackathonStatus } from "@/lib/hackathon-status";

/**
 * What an edition page shows to whom: which tabs, which one opens first, and
 * the chip beside the name. Pure, so the page only draws the answers.
 */

export type TabType =
  "INFO" | "SCHEDULE" | "PROJECTS" | "TEAMS" | "JUDGING" | "POINTS" | "RESULTS";

export const TABS: { id: TabType; label: string }[] = [
  { id: "INFO", label: "Overview" },
  { id: "SCHEDULE", label: "Schedule & pass" },
  { id: "PROJECTS", label: "Projects" },
  { id: "TEAMS", label: "Team" },
  { id: "JUDGING", label: "Judging" },
  { id: "POINTS", label: "Points" },
  { id: "RESULTS", label: "Results" },
];

// Nothing to judge, score or announce before the event runs, so these stay
// out of the strip until it does.
const EVENT_TABS = new Set<TabType>(["JUDGING", "POINTS", "RESULTS"]);
// A team or a points balance only exists for someone who registered.
const REGISTERED_TABS = new Set<TabType>(["TEAMS", "POINTS"]);

export const EVENT_STATUSES = new Set(["in_progress", "completed"]);

/** The tabs this viewer can open on this edition, in order. */
export function visibleTabs({
  eventLive,
  isRegistered,
}: {
  eventLive: boolean;
  isRegistered: boolean;
}) {
  return TABS.filter(
    (t) =>
      (eventLive || !EVENT_TABS.has(t.id)) &&
      (isRegistered || !REGISTERED_TABS.has(t.id)),
  );
}

/**
 * The tab a page opens on with no ?tab=. On the edition's own days an accepted
 * hacker lands on the pass, the one thing they came for; everyone else on the
 * overview.
 */
export function defaultTab({
  admitted,
  onEditionDays,
}: {
  admitted: boolean;
  onEditionDays: boolean;
}): TabType {
  return admitted && onEditionDays ? "SCHEDULE" : "INFO";
}

/**
 * The edition's own chip. A visitor who can no longer apply is told that, not
 * that the event is live; for everyone else a running event is "Happening now"
 * in a neutral tone, so it never reads like the green "Checked in".
 */
export function editionChip(
  hackathon: { status: string; registrationDeadline?: DateLike | null },
  isRegistered: boolean,
  now: Date,
) {
  const lifecycle = hackathon.status;
  if (
    !isRegistered &&
    (lifecycle === "open" ||
      lifecycle === "closed" ||
      lifecycle === "in_progress") &&
    !registrationOpen(hackathon, now)
  ) {
    return { label: "Registration closed", tone: "warning" } as const;
  }
  if (lifecycle === "in_progress") {
    return { label: "Happening now", tone: "neutral" } as const;
  }
  return hackathonStatus(lifecycle);
}
