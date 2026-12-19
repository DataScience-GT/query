import type { DateLike } from "@/lib/rpc/time";
import { toDate } from "@/lib/rpc/time";

import type {
  JudgingDeskServiceAccess,
  JudgingDeskServiceChallenge,
  JudgingDeskServiceContextResponse,
  JudgingDeskServiceEntry,
  JudgingDeskServiceItineraryItem,
  JudgingDeskServiceProjectItem,
  JudgingDeskServiceProjectResponse,
  JudgingDeskServiceSection,
  JudgingDeskServiceSubmitted,
} from "@query/contract/gen/query/v1/judging_desk_pb";
import type { Tone } from "@query/ui/classes";

export type DeskContext = JudgingDeskServiceContextResponse;
export type StationKind = string;
export type ListedProject = JudgingDeskServiceProjectItem;
/** A project sheet with the three parts every editor reads: a message field is optional in TypeScript. */
export type ProjectSheet = JudgingDeskServiceProjectResponse & {
  entry: JudgingDeskServiceEntry;
  challenge: JudgingDeskServiceChallenge;
  access: JudgingDeskServiceAccess;
};
export type Submission = JudgingDeskServiceSubmitted;
export type ShortlistSection = JudgingDeskServiceSection;
export type Assignment = JudgingDeskServiceItineraryItem;
export function isProjectSheet(
  data: JudgingDeskServiceProjectResponse,
): data is ProjectSheet {
  return !!data.entry && !!data.challenge && !!data.access;
}
export type JudgingState = "draft" | "open" | "closed";

/** The edition's judging state; one the desk does not know reads as not yet open. */
export function judgingState(state: string): JudgingState {
  return state === "open" || state === "closed" ? state : "draft";
}

/**
 * The desk's column. Narrower than the member pages: it is read on a phone
 * held in one hand, and on a laptop a long line of rubric text is no easier.
 */
export const deskPage =
  "mx-auto w-full max-w-3xl px-5 sm:px-8 pt-6 pb-10 md:pt-12";

/** A bare 44px icon button for list controls. */
export const iconButton =
  "inline-flex h-11 w-11 shrink-0 items-center justify-center rounded-[var(--radius-sm)] text-[var(--text-muted)] transition-colors hover:bg-[var(--bg-secondary)] hover:text-[var(--text-primary)] disabled:opacity-40 disabled:cursor-not-allowed focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent";

export const ICON_STROKE = 1.75;

const timeOfDay = new Intl.DateTimeFormat("en-US", {
  hour: "numeric",
  minute: "2-digit",
});

/** 2:40 PM, on the judge's own clock: they are in the building. */
export function clockTime(at: DateLike | undefined) {
  return at ? timeOfDay.format(toDate(at)) : "";
}

/** Epoch milliseconds of a moment, or undefined for one the server left out. */
export function epochMs(at: DateLike | undefined) {
  return at ? toDate(at).getTime() : undefined;
}

/** What is left on a countdown: 4:05. */
export function countdown(seconds: number) {
  const left = Math.max(0, seconds);
  return `${Math.floor(left / 60)}:${String(left % 60).padStart(2, "0")}`;
}

/** Warning under three minutes, danger under ninety seconds. */
export function countdownTone(seconds: number): Tone {
  if (seconds < 90) return "danger";
  if (seconds < 180) return "warning";
  return "neutral";
}

export const toneText: Record<Tone, string> = {
  accent: "text-accent",
  success: "text-[var(--success)]",
  warning: "text-[var(--warning)]",
  danger: "text-[var(--danger)]",
  neutral: "text-[var(--text-primary)]",
};

// The shared `meta`, `label` and `status` set 13px text in --text-subtle, which
// is 4.46:1 on the portal's paper. The desk is read in a bright hall, so its
// small text uses --text-muted (6.7:1) and a neutral status reads in ink.
export const deskMeta = "text-[13px] text-[var(--text-muted)]";

export const deskLabel = "text-[13px] font-medium text-[var(--text-muted)]";

export const deskStatus = (tone: Tone) =>
  `inline-flex items-center gap-1.5 text-[13px] font-semibold ${toneText[tone]} before:content-[''] before:h-1.5 before:w-1.5 before:rounded-full before:bg-current`;

/** How long until something starts: "in 4 min", "in 1 h 5 min". */
export function startsIn(ms: number) {
  const minutes = Math.max(1, Math.ceil(ms / 60_000));
  if (minutes < 60) return `in ${minutes} min`;
  return `in ${Math.floor(minutes / 60)} h ${minutes % 60} min`;
}

/** Scores are means of 1–5 ratings; two places tells two projects apart. */
export function formatScore(score: number | null | undefined) {
  return score == null ? "None yet" : score.toFixed(2);
}

/**
 * The presentation a seated judge should do now, or next: the earliest one
 * still running or yet to start that they have not evaluated. One assigned to
 * them that is running now comes before the rest.
 */
export function nextPresentation<
  P extends {
    presentation?: { startsAt?: DateLike; endsAt?: DateLike } | null;
    myEvaluation?: unknown;
    assignedToYou?: boolean;
  },
>(projects: readonly P[], now: number): P | null {
  let next: P | null = null;
  let nextRank = Infinity;
  let nextStart = Infinity;
  for (const project of projects) {
    const slot = project.presentation;
    if (!slot?.startsAt || !slot.endsAt || project.myEvaluation) continue;
    if (toDate(slot.endsAt).getTime() <= now) continue;
    const start = toDate(slot.startsAt).getTime();
    const rank = project.assignedToYou && start <= now ? 0 : 1;
    if (rank < nextRank || (rank === nextRank && start < nextStart)) {
      next = project;
      nextRank = rank;
      nextStart = start;
    }
  }
  return next;
}

/**
 * The assigned presentation to go to next: the first, in the order the server
 * sends them (soonest first), that nobody has graded or taken over.
 */
export function nextAssignment<
  A extends { graded: boolean; takenOver: boolean },
>(assignments: readonly A[]): A | null {
  return assignments.find((a) => !a.graded && !a.takenOver) ?? null;
}

/**
 * The assignment the desk's one primary button starts: the next one to grade,
 * while judging is open and the judge sits where it is presented. Anything
 * else leaves that button to the project list below.
 */
export function startableAssignment<
  A extends { graded: boolean; takenOver: boolean; inRoom: boolean },
>(assignments: readonly A[], judgingOpen: boolean): A | null {
  const next = nextAssignment(assignments);
  return judgingOpen && next?.inRoom ? next : null;
}

/**
 * The nearest deadline, in epoch ms, of a presentation the judge is free to
 * grade right now: started, not yet past its deadline, and not graded or taken
 * over. Null when there is none, so the desk shows no clock.
 */
export function judgingDeadline<
  A extends {
    graded: boolean;
    takenOver: boolean;
    startsAt?: DateLike;
    deadlineAt?: DateLike;
  },
>(assignments: readonly A[], now: number): number | null {
  let nearest: number | null = null;
  for (const a of assignments) {
    if (a.graded || a.takenOver) continue;
    const starts = epochMs(a.startsAt);
    const deadline = epochMs(a.deadlineAt);
    if (starts === undefined || deadline === undefined) continue;
    if (starts > now || deadline <= now) continue;
    if (nearest === null || deadline < nearest) nearest = deadline;
  }
  return nearest;
}

/** A clock for a long wait: 4:05, or 1:04:05 from an hour up. */
export function timeLeft(seconds: number) {
  const left = Math.max(0, seconds);
  const hours = Math.floor(left / 3600);
  if (hours === 0) return countdown(left);
  const rest = left % 3600;
  return `${hours}:${String(Math.floor(rest / 60)).padStart(2, "0")}:${String(rest % 60).padStart(2, "0")}`;
}

/** Room, then building: "1116 · Klaus". */
export function roomPlace(room: string, building: string | null | undefined) {
  return building ? `${room} · ${building}` : room;
}

/** Judges sit in a room but at a table: "in your room", "at your table". */
export function inOrAt(kind: StationKind) {
  return kind === "table" ? "at" : "in";
}

/** The most skips the desk sends to `nextProject`. */
export const MAX_SKIPS = 20;

/** `skipped` with `entryId` last; past MAX_SKIPS the oldest are dropped. */
export function addSkip(skipped: readonly string[], entryId: string): string[] {
  return [...skipped.filter((id) => id !== entryId), entryId].slice(-MAX_SKIPS);
}

/** A link's host, for a label: "github.com". */
export function linkHost(href: string) {
  try {
    return new URL(href).hostname.replace(/^www\./, "");
  } catch {
    return href;
  }
}

/**
 * A station picker's rows in order: the judge's own track first, then the
 * rest a building at a time. A group has a heading only where it tells
 * something apart; stations with no building come last.
 */
export function stationGroups<
  S extends { buildingName?: string | null; yourTrack: boolean },
>(stations: readonly S[]): { heading: string | null; stations: S[] }[] {
  const groups: { heading: string | null; stations: S[] }[] = [];

  const mine = stations.filter((station) => station.yourTrack);
  if (mine.length > 0) groups.push({ heading: null, stations: mine });

  const buildings = new Map<string, S[]>();
  const loose: S[] = [];
  for (const station of stations) {
    if (station.yourTrack) continue;
    if (!station.buildingName) {
      loose.push(station);
      continue;
    }
    const inBuilding = buildings.get(station.buildingName) ?? [];
    inBuilding.push(station);
    buildings.set(station.buildingName, inBuilding);
  }
  for (const [heading, inBuilding] of buildings) {
    groups.push({ heading, stations: inBuilding });
  }
  if (loose.length > 0) {
    groups.push({
      heading: groups.length > 0 ? "Elsewhere" : null,
      stations: loose,
    });
  }
  // The judge's track is a group like the rest once there is something to tell
  // it apart from.
  if (groups.length > 1 && groups[0].stations.every((s) => s.yourTrack)) {
    groups[0].heading = "Your track";
  }
  return groups;
}
