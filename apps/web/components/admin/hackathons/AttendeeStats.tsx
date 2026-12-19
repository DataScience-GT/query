"use client";

import type { ParticipantStatus } from "@/lib/db-constants";
import { StatusBadge } from "@/components/hackathon/StatusBadge";
import { Check } from "lucide-react";

import { chip } from "@query/ui/classes";

interface AttendeeStatsData {
  total: number;
  pending: number;
  approved: number;
  rejected: number;
  waitlisted: number;
  checked_in: number;
}

/** What the applications table is showing. One at a time. */
export type ApplicationFilter = "all" | ParticipantStatus | "unconfirmed";

const TILES = [
  { status: "pending", key: "pending" },
  { status: "approved", key: "approved" },
  { status: "rejected", key: "rejected" },
  { status: "checked_in", key: "checked_in" },
] as const satisfies readonly {
  status: ParticipantStatus;
  key: keyof AttendeeStatsData;
}[];

const tile =
  "min-h-11 rounded-[var(--radius-md)] border px-4 py-3 text-left transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent";

/**
 * The filter for the applications table, drawn as buttons right above it.
 * Four tiles carry the counts that matter (the words are the row badge's, so a
 * tile and the rows it shows agree); the chips under them hold the rest:
 * everyone, the waitlist, and accepted people who have not confirmed. Pressing
 * the picked one again shows everyone.
 */
export function AttendeeStats({
  stats,
  filter,
  onFilterChange,
}: {
  stats: AttendeeStatsData;
  filter: ApplicationFilter;
  onFilterChange: (filter: ApplicationFilter) => void;
}) {
  const press = (next: ApplicationFilter) =>
    onFilterChange(filter === next ? "all" : next);
  const chipClass = (selected: boolean) =>
    `inline-flex min-h-11 items-center gap-2 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent md:min-h-9 ${chip(selected)}`;

  return (
    <div role="group" aria-label="Filter applications by status">
      <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
        {TILES.map(({ status, key }) => {
          const active = filter === status;
          return (
            <button
              type="button"
              key={status}
              aria-pressed={active}
              onClick={() => press(status)}
              className={`${tile} ${
                active
                  ? "border-[var(--border-hover)] bg-[var(--bg-elevated)]"
                  : "border-[var(--border-subtle)] hover:border-[var(--border-hover)] hover:bg-[var(--bg-secondary)]"
              }`}
            >
              <span className="flex items-center justify-between gap-2">
                <StatusBadge status={status} />
                {active && (
                  <Check
                    size={16}
                    strokeWidth={2}
                    aria-hidden="true"
                    className="shrink-0 text-[var(--text-primary)]"
                  />
                )}
              </span>
              <span className="mt-2 block font-[family-name:var(--font-display)] text-[32px] leading-none font-semibold text-[var(--text-primary)] tabular-nums">
                {stats[key]}
              </span>
            </button>
          );
        })}
      </div>

      <div className="mt-3 flex flex-wrap gap-2">
        <button
          type="button"
          aria-pressed={filter === "all"}
          onClick={() => onFilterChange("all")}
          className={chipClass(filter === "all")}
        >
          All applicants
          <span className="tabular-nums">{stats.total}</span>
        </button>
        <button
          type="button"
          aria-pressed={filter === "waitlisted"}
          onClick={() => press("waitlisted")}
          className={chipClass(filter === "waitlisted")}
        >
          Waitlisted
          <span className="tabular-nums">{stats.waitlisted}</span>
        </button>
        <button
          type="button"
          aria-pressed={filter === "unconfirmed"}
          onClick={() => press("unconfirmed")}
          title="Accepted people who have not said they are coming"
          className={chipClass(filter === "unconfirmed")}
        >
          Accepted, not confirmed
        </button>
      </div>
    </div>
  );
}
