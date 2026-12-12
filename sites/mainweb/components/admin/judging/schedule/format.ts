import type { Tone } from "@query/ui/classes";
import { toInputDate } from "@/components/admin/hackathons/constants";
import { toDate } from "@/lib/rpc/time";
import type { MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import type { Timestamp } from "@bufbuild/protobuf/wkt";
import type {
  JudgingScheduleServiceTimingSchema,
  JudgingScheduleServiceSuggestedTiming,
  JudgingScheduleServiceGetResponse,
  JudgingScheduleServicePreviewResponse,
  JudgingScheduleServicePreviewCpsatResponse,
  JudgingScheduleServiceSolveCpsatResponse,
} from "@query/contract/gen/query/v1/judging_schedule_pb";

type TimingInit = MessageInitShape<typeof JudgingScheduleServiceTimingSchema>;
/** The timing as the planner holds it, the window as Dates. Requests take `timingInit`. */
export type Timing = Omit<
  TimingInit,
  "windowStart" | "windowEnd" | "$typeName" | "$unknown"
> & {
  windowStart: Date;
  windowEnd: Date;
};
export type ScheduleBoard = JudgingScheduleServiceGetResponse;
export type PreviewResult = JudgingScheduleServicePreviewResponse;
/** A CP-SAT schedule the server checked, from its own run or an upload. */
export type CpsatPreview =
  | JudgingScheduleServicePreviewCpsatResponse
  | JudgingScheduleServiceSolveCpsatResponse;
/** The schedule CP-SAT built as the backup, with the solution saveCpsat reads. */
export type BackupPreview = JudgingScheduleServiceSolveCpsatResponse;
/** What the in-app preview and a CP-SAT result both show. */
export type PlanPreview = Pick<
  PreviewResult,
  | "slots"
  | "slotMinutes"
  | "presentations"
  | "projects"
  | "rooms"
  | "tables"
  | "roomsLeftOut"
  | "relaxed"
  | "summary"
  | "appointments"
  | "reducedBreaks"
>;
export type AppointmentStatus = ScheduleBoard["appointments"][number]["status"];

/** CP-SAT built this schedule, as the backup: only its result carries the solution. */
export const isBackup = (
  result: PreviewResult | BackupPreview,
): result is BackupPreview => result.solver === "cp-sat";

/** Go always sets a timestamp the board shows; an absent one reads as the epoch. */
export const dateOf = (timestamp: Timestamp | undefined) =>
  timestamp ? toDate(timestamp) : new Date(0);

/** The timing as a request carries it: the window as Timestamps. */
export const timingInit = (timing: Timing): TimingInit => ({
  ...timing,
  windowStart: timestampFromDate(timing.windowStart),
  windowEnd: timestampFromDate(timing.windowEnd),
});

/** The timing form as typed: datetime-local strings and minute counts. */
export type TimingFields = {
  windowStart: string;
  windowEnd: string;
  setupMinutes: string;
  judgingMinutes: string;
  teardownMinutes: string;
  sameBuildingBreakMinutes: string;
  crossBuildingBreakMinutes: string;
};

// The judging_schedule column defaults. The window has none: it is the one
// thing an organiser must decide.
export const DEFAULT_FIELDS: TimingFields = {
  windowStart: "",
  windowEnd: "",
  setupMinutes: "2",
  judgingMinutes: "6",
  teardownMinutes: "2",
  sameBuildingBreakMinutes: "10",
  crossBuildingBreakMinutes: "20",
};

export function fieldsFromTiming(
  timing: Omit<JudgingScheduleServiceSuggestedTiming, "$typeName" | "$unknown">,
): TimingFields {
  return {
    windowStart: toInputDate(dateOf(timing.windowStart)),
    windowEnd: toInputDate(dateOf(timing.windowEnd)),
    setupMinutes: String(timing.setupMinutes),
    judgingMinutes: String(timing.judgingMinutes),
    teardownMinutes: String(timing.teardownMinutes),
    sameBuildingBreakMinutes: String(timing.sameBuildingBreakMinutes),
    crossBuildingBreakMinutes: String(timing.crossBuildingBreakMinutes),
  };
}

/** datetime-local values are read as local time, which is what the organiser typed. */
export function timingFromFields(fields: TimingFields): Required<Timing> {
  return {
    windowStart: new Date(fields.windowStart),
    windowEnd: new Date(fields.windowEnd),
    setupMinutes: Number(fields.setupMinutes),
    judgingMinutes: Number(fields.judgingMinutes),
    teardownMinutes: Number(fields.teardownMinutes),
    sameBuildingBreakMinutes: Number(fields.sameBuildingBreakMinutes),
    crossBuildingBreakMinutes: Number(fields.crossBuildingBreakMinutes),
  };
}

/**
 * What to call judging stations when `tables` of `stations` are tables: "room",
 * "table", or "room or table" for a mix (or when there are none to go by).
 * `many` gives the plural.
 */
export function stationWord(stations: number, tables: number, many = false) {
  const s = many ? "s" : "";
  if (stations > 0 && tables === 0) return `room${s}`;
  if (stations > 0 && tables === stations) return `table${s}`;
  return `room${s} or table${s}`;
}

export const sameTiming = (a: Timing, b: Timing) =>
  JSON.stringify(a) === JSON.stringify(b);

export const clock = (date: Date) =>
  date.toLocaleTimeString([], { hour: "numeric", minute: "2-digit" });

const day = (date: Date) =>
  date.toLocaleDateString([], {
    weekday: "short",
    month: "short",
    day: "numeric",
  });

const sameDay = (a: Date, b: Date) => a.toDateString() === b.toDateString();

/** A slot's time, with the weekday in front when the window runs past midnight. */
export function slotTime(date: Date, windowStart: Date) {
  return sameDay(date, windowStart)
    ? clock(date)
    : `${date.toLocaleDateString([], { weekday: "short" })} ${clock(date)}`;
}

export function windowLabel(start: Date, end: Date) {
  return sameDay(start, end)
    ? `${day(start)}, ${clock(start)} to ${clock(end)}`
    : `${day(start)}, ${clock(start)} to ${day(end)}, ${clock(end)}`;
}

type StatusStyle = { label: string; tone: Tone };

export const STATUS: Record<AppointmentStatus, StatusStyle> = {
  complete: { label: "Complete", tone: "success" },
  incomplete: { label: "Incomplete", tone: "warning" },
  missed: { label: "Missed", tone: "danger" },
  pending: { label: "On now", tone: "accent" },
  future: { label: "Upcoming", tone: "neutral" },
};

/** Where the judge assigned to a started presentation has got, beside their name. */
export const JUDGE_PROGRESS: Record<
  NonNullable<ScheduleBoard["appointments"][number]["judgeProgress"]>,
  StatusStyle
> = {
  grading: { label: "Grading", tone: "accent" },
  graded: { label: "Graded", tone: "success" },
  taken_over: { label: "Taken over", tone: "neutral" },
  not_started: { label: "Assigned judge has not started", tone: "warning" },
};

export const STATUS_ORDER: AppointmentStatus[] = [
  "pending",
  "missed",
  "incomplete",
  "complete",
  "future",
];
