"use client";

import { useEffect, useMemo, useRef, useState } from "react";
import dynamic from "next/dynamic";
import Link from "next/link";
import { downloadBlob } from "@/components/admin/download-blob";
import { csvCell } from "@/lib/csv";
import { toDate } from "@/lib/rpc/time";
import { venueDate, venueFormat } from "@/lib/venue-time";
import { useQuery } from "@connectrpc/connect-query";
import { Download } from "lucide-react";
import { useTheme } from "next-themes";

import { ClubEventService } from "@query/contract/gen/query/v1/club_event_pb";
import {
  btnSecondary,
  chip,
  input,
  itemTitle,
  meta,
  status,
  table,
  tableRow,
  tableWrap,
  td,
  textLink,
  th,
} from "@query/ui/classes";
import { EmptyState } from "@query/ui/EmptyState";
import { StatTile, StatTileSkeleton } from "@query/ui/StatTile";

// chart.js registers the pieces it draws with when the chart first loads.
const Bar = dynamic(
  async () => {
    const { Chart, BarElement, CategoryScale, LinearScale, Tooltip } =
      await import("chart.js");
    Chart.register(BarElement, CategoryScale, LinearScale, Tooltip);
    return (await import("react-chartjs-2")).Bar;
  },
  { ssr: false, loading: () => <Skeleton className="h-full w-full" /> },
);

type Range = "term" | "90d" | "all";
type SortKey = "count" | "last";

const RANGES: { value: Range; label: string }[] = [
  { value: "term", label: "This term" },
  { value: "90d", label: "Last 90 days" },
  { value: "all", label: "All time" },
];

function Skeleton({ className }: { className: string }) {
  return (
    <div
      className={`rounded-[var(--radius-sm)] bg-[var(--bg-secondary)] ${className}`}
      aria-hidden
    />
  );
}

/** Canvas cannot read a CSS variable, so the tokens are resolved here. */
interface ChartTokens {
  accent: string;
  ink: string;
  muted: string;
  subtle: string;
  grid: string;
  card: string;
  font: string;
}

function readTokens(element: HTMLElement): ChartTokens {
  const root = getComputedStyle(document.documentElement);
  const read = (name: string) => root.getPropertyValue(name).trim();
  return {
    accent: read("--accent"),
    ink: read("--text-primary"),
    muted: read("--text-muted"),
    subtle: read("--text-subtle"),
    grid: read("--border-subtle"),
    card: read("--bg-card"),
    font: getComputedStyle(element).fontFamily,
  };
}

const shortDate = (date: Date) =>
  venueFormat(date, { month: "short", day: "numeric" });

/**
 * Club meeting attendance: who came, to what, and how often. Club events
 * only; hackathon check-ins are a separate system and are not counted here.
 * A row's event title opens that event on the Club events page.
 */
export function ClubAttendanceMetrics({
  compact = false,
}: {
  /** A phone: fewer labels on the chart's axis. */
  compact?: boolean;
}) {
  const { resolvedTheme } = useTheme();
  const containerRef = useRef<HTMLDivElement>(null);
  const [range, setRange] = useState<Range>("term");
  const [search, setSearch] = useState("");
  const [sort, setSort] = useState<SortKey>("count");
  const [tokens, setTokens] = useState<ChartTokens | null>(null);

  const metrics = useQuery(
    ClubEventService.method.attendanceMetrics,
    { range },
    // Matched to the server's cache entry.
    { refetchInterval: 60000 },
  );

  // next-themes swaps the class on <html> in its own effect, so the tokens are
  // read a frame later when the new theme is live.
  useEffect(() => {
    const frame = requestAnimationFrame(() => {
      if (containerRef.current) setTokens(readTokens(containerRef.current));
    });
    return () => cancelAnimationFrame(frame);
  }, [resolvedTheme]);

  const data = metrics.data;
  // Oldest first on the axis; the table below reads newest first.
  const chronological = useMemo(
    () => [...(data?.events ?? [])].reverse(),
    [data],
  );

  const options = useMemo(() => {
    if (!tokens) return undefined;
    const font = { family: tokens.font, size: 12 };
    return {
      responsive: true,
      maintainAspectRatio: false,
      plugins: {
        legend: { display: false },
        tooltip: {
          backgroundColor: tokens.card,
          borderColor: tokens.grid,
          borderWidth: 1,
          cornerRadius: 4,
          titleColor: tokens.ink,
          bodyColor: tokens.muted,
          titleFont: { ...font, weight: 600 },
          bodyFont: font,
          padding: 10,
          callbacks: {
            // Dates fit the axis; the tooltip names the meeting.
            title: (items: { dataIndex: number }[]) =>
              chronological[items[0]?.dataIndex ?? 0]?.title ?? "",
          },
        },
      },
      scales: {
        x: {
          grid: { display: false },
          border: { color: tokens.grid },
          // Flat labels that skip a tick rather than rotate into each other.
          ticks: {
            color: tokens.subtle,
            font,
            maxRotation: 0,
            autoSkip: true,
            maxTicksLimit: compact ? 5 : 12,
          },
        },
        y: {
          beginAtZero: true,
          grid: { color: tokens.grid },
          border: { display: false },
          ticks: { color: tokens.subtle, font, precision: 0 },
        },
      },
    };
  }, [tokens, chronological, compact]);

  const people = useMemo(() => {
    const query = search.trim().toLowerCase();
    const matching = (data?.people ?? []).filter(
      (p) =>
        !query ||
        p.name.toLowerCase().includes(query) ||
        p.email.toLowerCase().includes(query),
    );
    const last = (p: (typeof matching)[number]) =>
      p.lastAttended ? toDate(p.lastAttended).getTime() : 0;
    return matching.sort((a, b) =>
      sort === "count"
        ? b.eventsAttended - a.eventsAttended || last(b) - last(a)
        : last(b) - last(a) || b.eventsAttended - a.eventsAttended,
    );
  }, [data, search, sort]);

  const handleExport = () => {
    if (people.length === 0) return;
    const csv = [
      ["Name", "Email", "Member", "Events attended", "Last attended"],
      ...people.map((p) => [
        p.name,
        p.email,
        p.isMember ? "Yes" : "No",
        p.eventsAttended,
        p.lastAttended ? toDate(p.lastAttended).toISOString() : "",
      ]),
    ]
      .map((r) => r.map(csvCell).join(","))
      .join("\n");

    downloadBlob(
      new Blob([csv], { type: "text/csv;charset=utf-8;" }),
      `club_attendance_${range}.csv`,
    );
  };

  const summary = data?.summary;
  const loading = metrics.isPending;
  const ready = !!tokens && !!data;

  const chartData = {
    labels: chronological.map((e) =>
      e.eventDate ? shortDate(toDate(e.eventDate)) : "",
    ),
    datasets: [
      {
        label: "Check-ins",
        data: chronological.map((e) => e.checkIns),
        backgroundColor: tokens?.accent,
        borderRadius: 2,
        // A single meeting would otherwise stretch to the whole chart width.
        maxBarThickness: 56,
        borderSkipped: "bottom" as const,
      },
    ],
  };

  const sortHeader = (key: SortKey, text: string) => (
    <th
      scope="col"
      aria-sort={sort === key ? "descending" : "none"}
      className={`${th} text-right`}
    >
      <button
        type="button"
        onClick={() => setSort(key)}
        className={`inline-flex items-center gap-1 transition-colors hover:text-[var(--text-primary)] ${
          sort === key ? "font-semibold text-[var(--text-primary)]" : ""
        }`}
      >
        {text}
        {sort === key && <span aria-hidden>↓</span>}
      </button>
    </th>
  );

  return (
    <div ref={containerRef}>
      <div
        role="group"
        aria-label="Date range"
        className="flex flex-wrap items-center gap-2"
      >
        {RANGES.map((r) => (
          <button
            key={r.value}
            type="button"
            aria-pressed={range === r.value}
            onClick={() => setRange(r.value)}
            className={`${chip(range === r.value)} min-h-11 md:min-h-9`}
          >
            {r.label}
          </button>
        ))}
        {data?.from && (
          <span className={`ml-1 ${meta}`}>Since {venueDate(data.from)}</span>
        )}
      </div>

      {metrics.isError ? (
        <EmptyState
          title="Attendance could not be loaded"
          className="mt-8"
          action={
            <button
              type="button"
              onClick={() => metrics.refetch()}
              className={`${btnSecondary} min-h-11`}
            >
              Try again
            </button>
          }
        >
          Check your connection and try again.
        </EmptyState>
      ) : !loading && summary?.eventsHeld === 0 ? (
        <EmptyState
          title="No club events were held in this range"
          className="mt-8"
          action={
            range !== "all" ? (
              <button
                type="button"
                onClick={() => setRange("all")}
                className={`${btnSecondary} min-h-11`}
              >
                Show all time
              </button>
            ) : undefined
          }
        >
          Attendance fills in once a club event has check-ins.
        </EmptyState>
      ) : (
        <>
          <dl className="mt-8 grid grid-cols-2 gap-x-6 gap-y-8 lg:grid-cols-5">
            {loading || !summary ? (
              [1, 2, 3, 4, 5].map((i) => <StatTileSkeleton key={i} dense />)
            ) : (
              <>
                <StatTile
                  dense
                  title="Events held"
                  value={summary.eventsHeld}
                />
                <StatTile dense title="Check-ins" value={summary.checkIns} />
                <StatTile
                  dense
                  title="Unique attendees"
                  value={summary.uniqueAttendees}
                />
                <StatTile
                  dense
                  title="Average per event"
                  value={summary.averagePerEvent.toFixed(1)}
                />
                <StatTile
                  dense
                  title="Members who came"
                  value={
                    summary.activeMembers
                      ? `${Math.round((summary.activeMembersAttended / summary.activeMembers) * 100)}%`
                      : "—"
                  }
                  subtitle={
                    summary.activeMembers
                      ? `${summary.activeMembersAttended} of ${summary.activeMembers} active members`
                      : "No active members"
                  }
                />
              </>
            )}
          </dl>

          {/* Per event */}
          <section
            aria-labelledby="per-event-heading"
            className="mt-12 border-t border-[var(--border-subtle)] pt-6"
          >
            <h3 id="per-event-heading" className={itemTitle}>
              Attendance per event
            </h3>
            <div className="relative mt-6 h-64 w-full min-w-0">
              {ready ? (
                <Bar
                  data={chartData}
                  options={options}
                  aria-label="Check-ins at each club event, oldest to newest"
                />
              ) : (
                <Skeleton className="h-full w-full" />
              )}
            </div>

            <div className={`${tableWrap} mt-8`}>
              <table className={`${table} min-w-[640px]`}>
                <caption className="sr-only">
                  Club events in this range, newest first. Pick one to see its
                  attendance.
                </caption>
                <thead className="border-b border-[var(--border-subtle)]">
                  <tr>
                    <th scope="col" className={th}>
                      Event
                    </th>
                    <th scope="col" className={th}>
                      Date
                    </th>
                    <th scope="col" className={th}>
                      Location
                    </th>
                    <th scope="col" className={`${th} text-right`}>
                      Check-ins
                    </th>
                    <th scope="col" className={`${th} text-right`}>
                      Of capacity
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {loading
                    ? [1, 2, 3].map((i) => (
                        <tr key={i} className={tableRow} aria-hidden>
                          <td className={td} colSpan={5}>
                            <Skeleton className="h-5 w-full" />
                          </td>
                        </tr>
                      ))
                    : data?.events.map((event) => (
                        <tr key={event.id} className={tableRow}>
                          <th
                            scope="row"
                            className={`${td} text-left font-normal`}
                          >
                            <Link
                              href={`/admin?event=${event.id}`}
                              className="hover:decoration-accent font-semibold text-[var(--text-primary)] underline decoration-transparent decoration-2 underline-offset-[5px] transition-colors"
                            >
                              {event.title}
                            </Link>
                          </th>
                          <td
                            className={`${td} whitespace-nowrap text-[var(--text-muted)] tabular-nums`}
                          >
                            {event.eventDate ? venueDate(event.eventDate) : "—"}
                          </td>
                          <td className={`${td} text-[var(--text-muted)]`}>
                            {event.location || "—"}
                          </td>
                          <td
                            className={`${td} text-right text-[var(--text-primary)] tabular-nums`}
                          >
                            {event.checkIns}
                          </td>
                          <td
                            className={`${td} text-right text-[var(--text-muted)] tabular-nums`}
                          >
                            {event.maxCheckIns
                              ? `${Math.round((event.checkIns / event.maxCheckIns) * 100)}%`
                              : "—"}
                          </td>
                        </tr>
                      ))}
                </tbody>
              </table>
            </div>
          </section>

          {/* People */}
          <section
            aria-labelledby="people-heading"
            className="mt-12 border-t border-[var(--border-subtle)] pt-6"
          >
            <div className="flex flex-wrap items-center justify-between gap-4">
              <h3 id="people-heading" className={itemTitle}>
                People
              </h3>
              <button
                type="button"
                onClick={handleExport}
                disabled={people.length === 0}
                className={`${btnSecondary} min-h-11 md:min-h-10`}
              >
                <Download
                  aria-hidden="true"
                  strokeWidth={1.75}
                  className="h-4 w-4"
                />
                Export CSV
              </button>
            </div>

            <div className="mt-6 max-w-sm">
              <label htmlFor="attendance-search" className="sr-only">
                Search people
              </label>
              <input
                id="attendance-search"
                type="search"
                value={search}
                onChange={(e) => setSearch(e.target.value)}
                placeholder="Search by name or email"
                className={`min-h-11 ${input}`}
              />
            </div>

            {!loading && (data?.people.length ?? 0) === 0 ? (
              <EmptyState
                title="No check-ins in this range"
                className="mt-6"
                action={
                  <Link href="/scan/club" className={textLink}>
                    Open the club door scanner
                  </Link>
                }
              >
                People appear here once they check in to a club event.
              </EmptyState>
            ) : !loading && people.length === 0 ? (
              <EmptyState
                title="Nobody matches that search"
                className="mt-6"
                action={
                  <button
                    type="button"
                    onClick={() => setSearch("")}
                    className={`${btnSecondary} min-h-11`}
                  >
                    Clear search
                  </button>
                }
              >
                Try part of a name or an email address.
              </EmptyState>
            ) : (
              <div className={`${tableWrap} mt-6`}>
                <table className={`${table} min-w-[720px]`}>
                  <caption className="sr-only">
                    Everyone who checked in to a club event in this range.
                  </caption>
                  <thead className="border-b border-[var(--border-subtle)]">
                    <tr>
                      <th scope="col" className={th}>
                        Name
                      </th>
                      <th scope="col" className={th}>
                        Email
                      </th>
                      <th scope="col" className={th}>
                        Member
                      </th>
                      {sortHeader("count", "Events")}
                      {sortHeader("last", "Last attended")}
                    </tr>
                  </thead>
                  <tbody>
                    {loading
                      ? [1, 2, 3, 4].map((i) => (
                          <tr key={i} className={tableRow} aria-hidden>
                            <td className={td} colSpan={5}>
                              <Skeleton className="h-5 w-full" />
                            </td>
                          </tr>
                        ))
                      : people.map((person) => (
                          <tr key={person.userId} className={tableRow}>
                            <th
                              scope="row"
                              className={`${td} text-left font-semibold text-[var(--text-primary)]`}
                            >
                              {person.name}
                            </th>
                            <td className={`${td} text-[var(--text-muted)]`}>
                              {person.email}
                            </td>
                            <td className={td}>
                              <span
                                className={status(
                                  person.isMember ? "success" : "neutral",
                                )}
                              >
                                {person.isMember ? "Member" : "Not a member"}
                              </span>
                            </td>
                            <td
                              className={`${td} text-right text-[var(--text-primary)] tabular-nums`}
                            >
                              {person.eventsAttended}
                            </td>
                            <td
                              className={`${td} text-right whitespace-nowrap text-[var(--text-muted)] tabular-nums`}
                            >
                              {person.lastAttended
                                ? venueDate(person.lastAttended)
                                : "—"}
                            </td>
                          </tr>
                        ))}
                  </tbody>
                </table>
              </div>
            )}
          </section>
        </>
      )}
    </div>
  );
}
