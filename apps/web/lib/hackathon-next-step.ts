import type { DateLike } from "@/lib/rpc/time";
import { toDate } from "@/lib/rpc/time";

import {
  eventDay,
  eventMoment,
} from "../components/hackathon/judging/event-time";
import { hackathonPathSegment } from "./hackathon-slug";
import { VENUE_TZ, venueDayNumber } from "./venue-time";

/**
 * The one thing a hacker should do next, worked out from data the pages
 * already hold. Pure on purpose: the pages own the queries (and only run the
 * ones `nextStepQueries` says matter), this decides what they mean.
 *
 * Steps, in the order a hacker meets them:
 *   register -> review -> discord -> pass -> team -> submit -> judging -> results
 * On the edition's own days the pass moves ahead of discord: at the door it is
 * the only thing that matters.
 * `status` is not a step: waitlisted, rejected, cancelled and "event ended"
 * have nothing to act on, so they read as a status line.
 */

type NextStepKind =
  | "register"
  | "review"
  | "pass"
  | "discord"
  | "team"
  | "submit"
  | "judging"
  | "results"
  | "status";

export type HackathonNextStep = {
  step: NextStepKind;
  label: string;
  detail?: string;
  href: string;
  /** Nothing to act on here: draw it as a status line, not a link. */
  passive?: boolean;
};

export type NextStepHackathon = {
  id: string;
  name: string;
  status: string;
  startDate: DateLike;
  endDate: DateLike;
  registrationDeadline?: DateLike | null;
};

/** The parts of a judging itinerary appointment the strip reads. */
type NextStepAppointment = {
  startsAt?: DateLike;
  endsAt?: DateLike;
  room?: string | null;
  building?: string | null;
  status: string;
};

export type NextStepInput = {
  now: Date;
  hackathon: NextStepHackathon;
  /** `null`/`undefined` when the viewer has not registered. */
  registrationStatus: string | null | undefined;
  hasTeam: boolean;
  /** `team.submissionWindow`; leave out while it is loading or not needed. */
  submissionWindow?: { opensAt?: DateLike; closesAt?: DateLike } | null;
  /** Whether their project is filed (see `projectSubmitted`). */
  submitted?: boolean;
  /**
   * `judging.hacker.itinerary`, if it was read. `entry` is the project they
   * hold a place on, which may have come from Devpost rather than /submit.
   */
  itinerary?: {
    entry?: { id: string } | null;
    appointments: readonly NextStepAppointment[];
  } | null;
  /** `hackathon.getResults` came back with rows. */
  resultsPublished?: boolean;
  /**
   * The hacker's Discord step, when the feature is on (`discordStep` of
   * `hackathon.myDiscord`). Leave out while loading or when it is off.
   */
  discord?: { linked: boolean } | null;
};

// Same fields as the submit page prints its deadlines with. Built on first
// use: the portal navigation imports this file for isWithinEditionDates, and a
// formatter built on import cost every portal page about 25 ms of script.
let deadlineFmt: Intl.DateTimeFormat | undefined;
const formatDeadline = (at: Date) => {
  deadlineFmt ??= new Intl.DateTimeFormat("en-US", {
    timeZone: VENUE_TZ,
    weekday: "short",
    month: "short",
    day: "numeric",
    hour: "numeric",
    minute: "2-digit",
    timeZoneName: "short",
  });
  return deadlineFmt.format(at);
};

// Day granularity, on the venue's calendar: the last day counts all day. The
// server render and every viewer agree on which day it is.
const startOfDay = venueDayNumber;

/**
 * Whether today falls on the edition's days, widened by `leadDays` before it
 * starts. Venue's calendar, day granularity.
 */
export function isWithinEditionDates(
  edition: { startDate: DateLike; endDate: DateLike },
  now: Date,
  leadDays = 0,
): boolean {
  const from = startOfDay(edition.startDate) - leadDays;
  const today = startOfDay(now);
  return from <= today && today <= startOfDay(edition.endDate);
}

/**
 * Whether someone who has not registered can still apply: the edition is open
 * and its deadline, if it has one, has not passed.
 */
export function registrationOpen(
  hackathon: { status: string; registrationDeadline?: DateLike | null },
  now: Date,
): boolean {
  if (hackathon.status !== "open") return false;
  const deadline = hackathon.registrationDeadline
    ? toDate(hackathon.registrationDeadline)
    : null;
  return !(deadline && now > deadline);
}

const isOver = (hackathon: NextStepHackathon, now: Date) =>
  hackathon.status === "completed" ||
  startOfDay(hackathon.endDate) < startOfDay(now);

const hasStarted = (hackathon: NextStepHackathon, now: Date) =>
  hackathon.status === "in_progress" ||
  hackathon.status === "completed" ||
  startOfDay(hackathon.startDate) <= startOfDay(now);

const ADMITTED = new Set(["approved", "checked_in"]);

/** Accepted: seated, whether or not they have arrived. */
export const isAdmitted = (status: string | null | undefined) =>
  ADMITTED.has(status ?? "");

/** A draft is saved work, not an entry; only these reach the judges. */
export function projectSubmitted(
  project: { status: string } | null | undefined,
): boolean {
  return !!project && project.status !== "draft";
}

/**
 * Which of the extra queries the step can use. A hacker who is not checked in
 * needs neither the submission nor the itinerary, and nobody needs them for an
 * event that is over, so those requests are not made. The itinerary is read
 * without waiting on a filed project: a team that entered on Devpost has none
 * here, only the place it claimed in judging.
 */
export function nextStepQueries(input: {
  now: Date;
  hackathon: NextStepHackathon;
  registrationStatus: string | null | undefined;
}): { submission: boolean; judging: boolean; results: boolean } {
  const { now, hackathon, registrationStatus } = input;
  const live = hackathon.status !== "cancelled" && !isOver(hackathon, now);
  const checkedIn = registrationStatus === "checked_in";
  return {
    submission: checkedIn && live,
    judging: checkedIn && live,
    results:
      isAdmitted(registrationStatus) &&
      hackathon.status !== "cancelled" &&
      hasStarted(hackathon, now),
  };
}

/**
 * The first slot that has not ended or been fully judged, by start time. A
 * slot a judge has started scoring reads `incomplete` while it is still on.
 */
function upcomingSlot(
  appointments: readonly NextStepAppointment[],
  now: Date,
): { slot: NextStepAppointment; startsAt: Date } | null {
  let next: { slot: NextStepAppointment; startsAt: Date } | null = null;
  for (const slot of appointments) {
    // A slot with no times is not one a hacker can be told to show up for.
    if (slot.status === "complete" || !slot.startsAt || !slot.endsAt) continue;
    if (toDate(slot.endsAt).getTime() <= now.getTime()) continue;
    const startsAt = toDate(slot.startsAt);
    if (!next || startsAt < next.startsAt) next = { slot, startsAt };
  }
  return next;
}

export function hackathonNextStep(
  input: NextStepInput,
): HackathonNextStep | null {
  const { now, hackathon, registrationStatus } = input;
  const base = `/hackathons/${hackathonPathSegment(hackathon.name, hackathon.id)}`;
  const tab = (name: string) => `${base}?tab=${name}`;

  if (!registrationStatus) {
    if (!registrationOpen(hackathon, now)) return null;
    const deadline = hackathon.registrationDeadline
      ? toDate(hackathon.registrationDeadline)
      : null;
    return {
      step: "register",
      label: "Register",
      detail: deadline
        ? `Applications close ${formatDeadline(deadline)}.`
        : "Applications are reviewed as they arrive.",
      href: tab("INFO"),
    };
  }

  if (hackathon.status === "cancelled") {
    return {
      step: "status",
      label: "Cancelled",
      detail: "This hackathon was cancelled.",
      href: tab("INFO"),
      passive: true,
    };
  }

  const over = isOver(hackathon, now);

  if (registrationStatus === "rejected") {
    return {
      step: "status",
      label: "Not accepted",
      detail: "Your registration wasn't accepted this time.",
      href: tab("INFO"),
      passive: true,
    };
  }
  if (registrationStatus === "pending" || registrationStatus === "waitlisted") {
    if (over) {
      return {
        step: "status",
        label: "Event ended",
        href: tab("INFO"),
        passive: true,
      };
    }
    return registrationStatus === "pending"
      ? {
          step: "review",
          label: "Waiting on a decision",
          detail: "An organizer is reviewing your application.",
          href: tab("INFO"),
          passive: true,
        }
      : {
          step: "status",
          label: "Waitlisted",
          detail:
            "An organizer may offer you a spot if one opens. Watch your email.",
          href: tab("INFO"),
          passive: true,
        };
  }
  if (!ADMITTED.has(registrationStatus)) return null;

  // Admitted from here on.
  if (input.resultsPublished) {
    return {
      step: "results",
      label: "Results are out",
      detail: "See how the projects placed.",
      href: tab("RESULTS"),
    };
  }

  const waitingOnResults: HackathonNextStep = {
    step: "results",
    label: "Waiting on results",
    detail: "Organizers publish them on the Results tab.",
    href: tab("RESULTS"),
  };
  if (over) {
    return registrationStatus === "checked_in"
      ? waitingOnResults
      : {
          step: "status",
          label: "Event ended",
          href: tab("INFO"),
          passive: true,
        };
  }

  // On the event's days an accepted hacker who has not been scanned yet needs
  // one thing: the pass. It goes ahead of everything else, the Discord too.
  if (
    registrationStatus === "approved" &&
    isWithinEditionDates(hackathon, now)
  ) {
    return {
      step: "pass",
      label: "Show your check-in pass",
      detail: "Have it scanned at the door.",
      href: tab("SCHEDULE"),
    };
  }

  // Accepted and not in the server yet: that is the next thing to do. A
  // button, not a page, so the href is the connect route itself.
  if (input.discord && !input.discord.linked) {
    return {
      step: "discord",
      label: "Join the Hacklytics Discord",
      detail: "Get your flower role and the attendee channels.",
      href: `/api/discord/connect?hackathon=${hackathon.id}&then=invite`,
    };
  }

  if (registrationStatus === "approved") {
    return {
      step: "pass",
      label: "Show your check-in pass",
      detail: `Your pass is ready. The event starts ${eventDay(toDate(hackathon.startDate))}. Show it at the door.`,
      href: tab("SCHEDULE"),
    };
  }

  // Checked in.
  const window = input.submissionWindow;
  const opensAt = window?.opensAt ? toDate(window.opensAt) : null;
  const closesAt = window?.closesAt ? toDate(window.closesAt) : null;
  const appointments = input.itinerary?.appointments ?? [];
  // A place in judging means a project is filed, however it got there.
  const hasEntry = input.submitted === true || !!input.itinerary?.entry;

  // Nobody has to have a team: a solo entry is valid, so the team step lasts
  // only until submissions open.
  if (!input.hasTeam && !hasEntry && !(opensAt && now >= opensAt)) {
    return {
      step: "team",
      label: "Find a team",
      detail: "Or submit on your own once submissions open.",
      href: tab("TEAMS"),
    };
  }

  if (!hasEntry) {
    if (closesAt && now > closesAt) {
      return {
        step: "status",
        label: "Submissions closed",
        detail:
          "Nothing was filed here for you or your team. Entered on Devpost? Claim it on the Judging tab.",
        href: tab("JUDGING"),
        passive: true,
      };
    }
    return {
      step: "submit",
      label: closesAt
        ? `Submit by ${formatDeadline(closesAt)}`
        : "Submit your project",
      detail:
        opensAt && now < opensAt
          ? `Submissions open ${formatDeadline(opensAt)}.`
          : undefined,
      href: `/submit?id=${hackathon.id}`,
    };
  }

  const upcoming = upcomingSlot(appointments, now);
  if (upcoming) {
    const { slot, startsAt } = upcoming;
    const place = [slot.room, slot.building].filter(Boolean).join(", ");
    return {
      step: "judging",
      label:
        startsAt <= now
          ? "Your judging slot is on now"
          : `Judging ${eventMoment(startsAt)}`,
      detail: place || "Room to be announced.",
      href: tab("JUDGING"),
    };
  }
  // Every slot is behind them; only the placings are left.
  if (appointments.length > 0) return waitingOnResults;

  return {
    step: "judging",
    label: "Judging time not posted yet",
    detail: "It shows on the Judging tab once organizers publish the schedule.",
    href: tab("JUDGING"),
    // Nothing to do until organizers publish: a status line, not a link.
    passive: true,
  };
}

/**
 * `hackathon.myDiscord` as the next-step input: null unless the feature is on.
 * It is the hacker's step, so a judge's or volunteer's role does not count
 * here: only an accepted hacker is asked to join.
 */
export function discordStep(
  data:
    | { enabled: boolean; linked: boolean; roles?: { hacker: boolean } }
    | undefined,
): { linked: boolean } | null {
  return data?.enabled && data.roles?.hacker ? { linked: data.linked } : null;
}
