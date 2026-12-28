"use client";

import { venueFormat } from "@/lib/venue-time";
import type { DateLike } from "@/lib/rpc/time";
import { useQueryClient } from "@tanstack/react-query";
import { createConnectQueryKey } from "@connectrpc/connect-query";
import type { ConnectQueryKey } from "@connectrpc/connect-query";
import { Alert } from "@query/ui/Alert";
import { fieldHint, fieldLabel, input } from "@query/ui/classes";
import { Switch } from "@query/ui/Switch";
import { JudgingAdminService } from "@query/contract/gen/query/v1/judging_admin_pb";
import { JudgingDeskService } from "@query/contract/gen/query/v1/judging_desk_pb";
import { JudgingHackerService } from "@query/contract/gen/query/v1/judging_hacker_pb";
import { JudgingResultsService } from "@query/contract/gen/query/v1/judging_results_pb";
import { JudgingScheduleService } from "@query/contract/gen/query/v1/judging_schedule_pb";
import type {
  JudgingAdminServiceOverviewResponse,
  JudgingAdminServiceListChallengesResponse,
  JudgingAdminServiceHackathon,
  JudgingAdminServiceConfig,
  JudgingAdminServiceCounts,
} from "@query/contract/gen/query/v1/judging_admin_pb";

// Pieces every section of the judging console shares.

export type JudgingState = "draft" | "open" | "closed";

/** The console header once `isOverview` has seen the parts Go always sets. */
export type Overview = Omit<
  JudgingAdminServiceOverviewResponse,
  "hackathon" | "config" | "counts"
> & {
  hackathon: JudgingAdminServiceHackathon;
  config: JudgingAdminServiceConfig & { state: JudgingState };
  counts: Required<JudgingAdminServiceCounts>;
};

export function isOverview(
  o: JudgingAdminServiceOverviewResponse,
): o is Overview {
  const c = o.counts;
  return (
    !!o.hackathon &&
    (o.config?.state === "draft" ||
      o.config?.state === "open" ||
      o.config?.state === "closed") &&
    !!c &&
    !!c.entries &&
    !!c.members &&
    !!c.challenges &&
    !!c.rooms &&
    !!c.rubric &&
    !!c.evaluations &&
    !!c.checkInFlags
  );
}
export type Challenge =
  JudgingAdminServiceListChallengesResponse["challenges"][number];

export const SECTIONS = [
  { id: "checklist", label: "Checklist" },
  { id: "projects", label: "Projects" },
  { id: "challenges", label: "Challenges" },
  { id: "rooms", label: "Rooms" },
  { id: "rubric", label: "Rubric" },
  { id: "launch", label: "State and launch" },
  { id: "schedule", label: "Schedule" },
  { id: "claims", label: "Claims" },
  { id: "results", label: "Results" },
  { id: "repo-check", label: "Repo check" },
  { id: "announcements", label: "Announcements" },
  { id: "danger", label: "Danger zone" },
] as const;

export type SectionId = (typeof SECTIONS)[number]["id"];

/** Officer screens poll at this rate while the tab is visible. */
export const OFFICER_POLL_MS = 10_000;

export const plural = (n: number, one: string, many = `${one}s`) =>
  `${n} ${n === 1 ? one : many}`;

/**
 * Judging stations counted by kind: "3 rooms", "30 tables", "2 rooms · 30
 * tables". `stations` is rooms and tables together.
 */
export const stationCount = (stations: number, tables: number) => {
  const rooms = stations - tables;
  if (tables === 0) return plural(rooms, "room");
  if (rooms === 0) return plural(tables, "table");
  return `${plural(rooms, "room")} · ${plural(tables, "table")}`;
};

export const MODE_LABEL = {
  scheduled: "Scheduled",
  unscheduled: "Unscheduled",
  remote: "Remote",
} as const;

export const MODE_HINT = {
  scheduled: "Timed presentations at rooms or tables",
  unscheduled: "Drop-in, no set times",
  remote: "Judged without the team present",
} as const;

/** Go sends a mode as a plain string: one outside the set shows as itself. */
export const modeLabel = (mode: string): string =>
  (MODE_LABEL as Record<string, string>)[mode] ?? mode;
export const modeHint = (mode: string): string =>
  (MODE_HINT as Record<string, string>)[mode] ?? "";

export const shortTime = (value: DateLike | undefined) =>
  value
    ? venueFormat(value, {
        month: "short",
        day: "numeric",
        hour: "numeric",
        minute: "2-digit",
      })
    : "";

/** A 44px square button around a single icon (reorder, remove). */
export const iconButton =
  "inline-flex h-11 w-11 items-center justify-center rounded-[var(--radius-sm)] text-[var(--text-muted)] hover:bg-[var(--bg-secondary)] hover:text-[var(--text-primary)] disabled:opacity-40 disabled:cursor-not-allowed focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent";

// The services the old `judging.*` router became.
const JUDGING_SERVICES: string[] = [
  JudgingAdminService,
  JudgingDeskService,
  JudgingHackerService,
  JudgingResultsService,
  JudgingScheduleService,
].map((service) => service.typeName);

/**
 * A write here can change what any judging screen shows: a room move changes
 * the schedule preview, a reset empties everything. Only mounted queries
 * refetch, so invalidating the whole namespace stays cheap.
 */
export function useRefreshJudging() {
  const queryClient = useQueryClient();
  return () =>
    queryClient.invalidateQueries({
      predicate: ({ queryKey }) =>
        queryKey[0] === "connect-query" &&
        JUDGING_SERVICES.includes((queryKey as ConnectQueryKey)[1].serviceName),
    });
}

/** The schedule board alone, for a write that changes nothing else. */
export function useRefreshBoard(hackathonId: string) {
  const queryClient = useQueryClient();
  return () =>
    queryClient.invalidateQueries({
      queryKey: createConnectQueryKey({
        schema: JudgingScheduleService.method.get,
        input: { hackathonId },
        cardinality: undefined,
      }),
    });
}

export function ErrorLine({ children }: { children: React.ReactNode }) {
  return <Alert rule>{children}</Alert>;
}

export function NoticeLine({ children }: { children: React.ReactNode }) {
  return (
    <p
      role="status"
      className="border-l-2 border-accent pl-3 text-[15px] text-[var(--text-primary)]"
    >
      {children}
    </p>
  );
}

/** A labelled on/off switch with a line saying what it does. */
export function SwitchRow({
  id,
  label,
  hint,
  checked,
  disabled,
  title,
  onChange,
}: {
  id: string;
  label: string;
  hint: React.ReactNode;
  checked: boolean;
  disabled?: boolean;
  title?: string;
  onChange: (next: boolean) => void;
}) {
  return (
    <div className="flex items-start justify-between gap-6 py-4">
      <div className="min-w-0">
        <label
          htmlFor={id}
          className="text-[15px] font-semibold text-[var(--text-primary)]"
        >
          {label}
        </label>
        <div className="mt-0.5 text-[13px] text-[var(--text-subtle)]">
          {hint}
        </div>
      </div>
      <Switch
        id={id}
        checked={checked}
        disabled={disabled}
        title={title}
        onChange={onChange}
      />
    </div>
  );
}

/** The "type the name to confirm" field destructive actions sit behind. */
export function TypedConfirm({
  id,
  expected,
  value,
  onChange,
  what,
}: {
  id: string;
  expected: string;
  value: string;
  onChange: (value: string) => void;
  what: string;
}) {
  return (
    <div className="max-w-md">
      <label htmlFor={id} className={fieldLabel}>
        Type <span className="text-[var(--text-primary)]">{expected}</span> to
        confirm
      </label>
      <input
        id={id}
        type="text"
        autoComplete="off"
        spellCheck={false}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        className={input}
      />
      <p className={fieldHint}>{what}</p>
    </div>
  );
}

export const typedMatches = (typed: string, expected: string) =>
  typed.trim() === expected.trim();
