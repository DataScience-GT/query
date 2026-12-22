"use client";

import {
  useEffect,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
} from "react";
import dynamic from "next/dynamic";
import { ClubAttendanceMetrics } from "@/components/portal/ClubAttendanceMetrics";
import { PageHeader } from "@/components/portal/page/PageHeader";
import { termLabel } from "@/lib/public-events";
import { useQuery } from "@connectrpc/connect-query";
import { useSession } from "next-auth/react";
import { useTheme } from "next-themes";

import { AdminService } from "@query/contract/gen/query/v1/admin_pb";
import {
  adminPage,
  btnSecondary,
  itemTitle,
  meta,
  sectionTitle,
  table,
  tableRow,
  tableWrap,
  td,
  th,
} from "@query/ui/classes";
import { EmptyState } from "@query/ui/EmptyState";
import { StatTile, StatTileSkeleton } from "@query/ui/StatTile";

// chart.js registers the pieces it draws with, once, when the first chart loads.
let registered: Promise<void> | undefined;
const registerCharts = () =>
  (registered ??= import("chart.js").then(
    ({
      Chart,
      LineElement,
      PointElement,
      BarElement,
      CategoryScale,
      LinearScale,
      Tooltip,
    }) => {
      Chart.register(
        LineElement,
        PointElement,
        BarElement,
        CategoryScale,
        LinearScale,
        Tooltip,
      );
    },
  ));

const Line = dynamic(
  async () => {
    await registerCharts();
    return (await import("react-chartjs-2")).Line;
  },
  { ssr: false, loading: () => <ChartSkeleton /> },
);
const Bar = dynamic(
  async () => {
    await registerCharts();
    return (await import("react-chartjs-2")).Bar;
  },
  { ssr: false, loading: () => <ChartSkeleton /> },
);

function ChartSkeleton() {
  return (
    <div
      className="h-full w-full rounded-[var(--radius-md)] bg-[var(--bg-secondary)]"
      aria-hidden
    />
  );
}

/** A phone: too narrow for twelve month labels on one axis. */
const NARROW = "(max-width: 639px)";
function useNarrow() {
  return useSyncExternalStore(
    (onChange) => {
      const query = window.matchMedia(NARROW);
      query.addEventListener("change", onChange);
      return () => query.removeEventListener("change", onChange);
    },
    () => window.matchMedia(NARROW).matches,
    () => false,
  );
}

/**
 * Canvas cannot read a CSS variable, so the portal tokens are resolved to
 * literal colours here. One colour per series on every chart: members in the
 * accent, bootcamp in muted ink.
 */
interface ChartTokens {
  accent: string;
  muted: string;
  ink: string;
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
    muted: read("--text-muted"),
    ink: read("--text-primary"),
    subtle: read("--text-subtle"),
    grid: read("--border-subtle"),
    card: read("--bg-card"),
    font: getComputedStyle(element).fontFamily,
  };
}

/** `2026-01` becomes `Jan 26`. Twelve of these have to fit one axis. */
function monthLabel(month: string) {
  const [year, index] = month.split("-");
  const date = new Date(Date.UTC(Number(year), Number(index) - 1, 1));
  const name = date.toLocaleString("en-US", {
    month: "short",
    timeZone: "UTC",
  });
  return `${name} ${year?.slice(2)}`;
}

/** A short line in the series colour, dashed for the dashed series. */
function Swatch({
  color,
  dashed = false,
}: {
  color: string;
  dashed?: boolean;
}) {
  return (
    <span
      aria-hidden
      className={`inline-block w-5 border-t-2 ${dashed ? "border-dashed" : "border-solid"}`}
      style={{ borderColor: color }}
    />
  );
}

/** The window of months a chart draws: all of them, or the latest six on a phone. */
function visibleMonths<T>(months: T[], narrow: boolean) {
  return narrow ? months.slice(-6) : months;
}

export default function AnalyticsPage() {
  const { data: session } = useSession();
  const { resolvedTheme } = useTheme();
  const narrow = useNarrow();
  const containerRef = useRef<HTMLElement>(null);
  const [tokens, setTokens] = useState<ChartTokens | null>(null);
  const [tableView, setTableView] = useState(false);

  const { data: stats, isLoading } = useQuery(
    AdminService.method.analyticsOverview,
    undefined,
    // Matched to the server's cache entry. Polling faster only produced
    // repeated cache hits and a request per tab per 5s for numbers that move
    // on a much slower clock.
    { enabled: !!session, refetchInterval: 15000 },
  );

  // Growth moves on a monthly clock, so it is fetched once rather than polled.
  const growth = useQuery(AdminService.method.growth, undefined, {
    enabled: !!session,
  });

  // next-themes swaps the class on <html> in its own effect, which runs after
  // this one, so the tokens are read a frame later when the new theme is live.
  useEffect(() => {
    const frame = requestAnimationFrame(() => {
      if (containerRef.current) setTokens(readTokens(containerRef.current));
    });
    return () => cancelAnimationFrame(frame);
  }, [resolvedTheme]);

  const options = useMemo(() => {
    if (!tokens) return undefined;
    const font = { family: tokens.font, size: 12 };
    return {
      responsive: true,
      maintainAspectRatio: false,
      interaction: { mode: "index" as const, intersect: false },
      plugins: {
        // The legend is rendered as HTML above the chart, where it can carry a
        // line style as well as a colour.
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
            maxTicksLimit: narrow ? 6 : 12,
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
  }, [tokens, narrow]);

  const months = visibleMonths(growth.data?.months ?? [], narrow);
  const terms = growth.data?.terms ?? [];
  const totals = growth.data?.totals;
  const ready = !!tokens && !growth.isPending;

  const growthData = {
    labels: months.map((row) => monthLabel(row.month)),
    datasets: [
      {
        label: "Members",
        data: months.map((row) => row.members),
        borderColor: tokens?.accent,
        backgroundColor: tokens?.accent,
        borderWidth: 2,
        pointRadius: 3,
        pointHoverRadius: 5,
        pointStyle: "circle" as const,
        tension: 0.25,
      },
      {
        label: "Bootcamp members",
        data: months.map((row) => row.bootcampMembers),
        borderColor: tokens?.muted,
        backgroundColor: tokens?.muted,
        borderWidth: 2,
        // Dash and marker shape, not colour alone, separate the two lines.
        borderDash: [6, 4],
        pointRadius: 3,
        pointHoverRadius: 5,
        pointStyle: "rectRot" as const,
        tension: 0.25,
      },
    ],
  };

  const joinedData = {
    labels: months.map((row) => monthLabel(row.month)),
    datasets: [
      {
        label: "Joined",
        data: months.map((row) => row.joined),
        backgroundColor: tokens?.accent,
        borderRadius: 2,
        maxBarThickness: 56,
        borderSkipped: "bottom" as const,
      },
    ],
  };

  const termData = {
    labels: terms.map((row) => termLabel(row.term)),
    datasets: [
      {
        label: "Enrolled",
        data: terms.map((row) => row.enrolled),
        backgroundColor: tokens?.muted,
        borderRadius: 2,
        // One term would otherwise stretch to the whole chart width.
        maxBarThickness: 56,
        borderSkipped: "bottom" as const,
      },
    ],
  };

  return (
    <main ref={containerRef} className={adminPage}>
      <PageHeader
        variant="admin"
        title="Club growth"
        dek="Membership, bootcamp enrollment and turnout at club events."
      />

      {/* Membership */}
      <section aria-labelledby="membership-heading">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <h2 id="membership-heading" className={sectionTitle}>
            Membership
          </h2>
          <button
            type="button"
            onClick={() => setTableView((on) => !on)}
            aria-pressed={tableView}
            className={`${btnSecondary} min-h-11 md:min-h-10`}
          >
            {tableView ? "Chart view" : "Table view"}
          </button>
        </div>

        <dl className="mt-6 grid grid-cols-2 gap-x-6 gap-y-8 sm:grid-cols-4">
          {growth.isPending ? (
            [1, 2, 3, 4].map((i) => <StatTileSkeleton key={i} />)
          ) : (
            <>
              <StatTile
                title="Members"
                value={totals?.members ?? 0}
                subtitle="All time"
              />
              <StatTile
                title="Active now"
                value={totals?.activeMembers ?? 0}
                subtitle="Memberships not ended"
              />
              <StatTile
                title="Bootcamp this term"
                value={totals?.bootcampThisTerm ?? 0}
                subtitle={totals ? termLabel(totals.currentTerm) : undefined}
              />
              <StatTile
                title="Bootcamp all time"
                value={totals?.bootcampAllTime ?? 0}
                subtitle={
                  totals?.members
                    ? `${Math.round((totals.bootcampAllTime / totals.members) * 100)}% of members`
                    : undefined
                }
              />
            </>
          )}
        </dl>

        {tableView ? (
          <div className="mt-10 space-y-10 border-t border-[var(--border-subtle)] pt-6">
            <div>
              <h3 className={`mb-4 ${itemTitle}`}>By month</h3>
              <div className={tableWrap}>
                <table className={table}>
                  <caption className="sr-only">
                    Members, bootcamp members and new members by month, as the
                    charts show them.
                  </caption>
                  <thead className="border-b border-[var(--border-subtle)]">
                    <tr>
                      <th scope="col" className={th}>
                        Month
                      </th>
                      <th scope="col" className={`${th} text-right`}>
                        Joined
                      </th>
                      <th scope="col" className={`${th} text-right`}>
                        Members
                      </th>
                      <th scope="col" className={`${th} text-right`}>
                        Bootcamp members
                      </th>
                    </tr>
                  </thead>
                  <tbody>
                    {(growth.data?.months ?? []).map((row) => (
                      <tr key={row.month} className={tableRow}>
                        <th
                          scope="row"
                          className={`${td} text-left font-normal text-[var(--text-primary)]`}
                        >
                          {monthLabel(row.month)}
                        </th>
                        <td
                          className={`${td} text-right text-[var(--text-primary)] tabular-nums`}
                        >
                          {row.joined}
                        </td>
                        <td
                          className={`${td} text-right text-[var(--text-primary)] tabular-nums`}
                        >
                          {row.members}
                        </td>
                        <td
                          className={`${td} text-right text-[var(--text-primary)] tabular-nums`}
                        >
                          {row.bootcampMembers}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </div>

            <div>
              <h3 className={`mb-4 ${itemTitle}`}>Bootcamp by term</h3>
              {terms.length === 0 ? (
                <EmptyState title="No bootcamp enrollment yet">
                  Terms appear here once someone joins a bootcamp.
                </EmptyState>
              ) : (
                <div className={tableWrap}>
                  <table className={table}>
                    <caption className="sr-only">
                      Bootcamp enrollment by term.
                    </caption>
                    <thead className="border-b border-[var(--border-subtle)]">
                      <tr>
                        <th scope="col" className={th}>
                          Term
                        </th>
                        <th scope="col" className={`${th} text-right`}>
                          Enrolled
                        </th>
                      </tr>
                    </thead>
                    <tbody>
                      {terms.map((row) => (
                        <tr key={row.term} className={tableRow}>
                          <th
                            scope="row"
                            className={`${td} text-left font-normal text-[var(--text-primary)]`}
                          >
                            {termLabel(row.term)}
                          </th>
                          <td
                            className={`${td} text-right text-[var(--text-primary)] tabular-nums`}
                          >
                            {row.enrolled}
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
            </div>
          </div>
        ) : (
          <>
            {/* Growth */}
            <div className="mt-10 min-w-0 border-t border-[var(--border-subtle)] pt-6">
              <div className="mb-4 flex flex-wrap items-baseline justify-between gap-3">
                <h3 className={itemTitle}>
                  Members and bootcamp, running total
                </h3>
                {/* Identity never rests on colour alone. */}
                <ul className="flex flex-wrap items-center gap-x-5 gap-y-1">
                  <li className="flex items-center gap-2 text-[13px] text-[var(--text-muted)]">
                    <Swatch color="var(--accent)" />
                    Members
                  </li>
                  <li className="flex items-center gap-2 text-[13px] text-[var(--text-muted)]">
                    <Swatch color="var(--text-muted)" dashed />
                    Bootcamp members
                  </li>
                </ul>
              </div>
              <div className="relative h-72 w-full min-w-0">
                {ready ? (
                  <Line
                    data={growthData}
                    options={options}
                    aria-label="Running total of members and of bootcamp members, by month"
                  />
                ) : (
                  <ChartSkeleton />
                )}
              </div>
              <p className={`mt-3 max-w-2xl ${meta}`}>
                A bootcamp member counts from the month they joined the club,
                not the month they added the bootcamp. Only the term they added
                is recorded.
              </p>
            </div>

            <div className="mt-10 grid gap-10 border-t border-[var(--border-subtle)] pt-6 lg:grid-cols-2">
              <div className="min-w-0">
                <h3 className={`mb-4 ${itemTitle}`}>New members per month</h3>
                <div className="relative h-64 w-full min-w-0">
                  {ready ? (
                    <Bar
                      data={joinedData}
                      options={options}
                      aria-label="Members who joined, by month"
                    />
                  ) : (
                    <ChartSkeleton />
                  )}
                </div>
              </div>

              <div className="min-w-0">
                <h3 className={`mb-4 ${itemTitle}`}>
                  Bootcamp enrollment per term
                </h3>
                <div className="relative h-64 w-full min-w-0">
                  {!ready ? (
                    <ChartSkeleton />
                  ) : terms.length === 0 ? (
                    <EmptyState
                      title="No bootcamp enrollment yet"
                      className="flex h-full flex-col items-center justify-center text-center"
                    >
                      Terms appear here once someone joins a bootcamp.
                    </EmptyState>
                  ) : (
                    <Bar
                      data={termData}
                      options={options}
                      aria-label="Bootcamp enrollment, by term"
                    />
                  )}
                </div>
              </div>
            </div>
          </>
        )}
      </section>

      {/* Events: club only. Hackathon numbers live on each edition's Stats tab. */}
      <section
        aria-labelledby="events-heading"
        className="mt-14 border-t border-[var(--border-subtle)] pt-6"
      >
        <h2 id="events-heading" className={sectionTitle}>
          Events
        </h2>
        <dl className="mt-6 grid grid-cols-2 gap-x-6 gap-y-8 sm:grid-cols-4">
          {isLoading ? (
            [1, 2].map((i) => <StatTileSkeleton key={i} />)
          ) : (
            <>
              <StatTile
                title="Events held"
                value={stats?.totalEvents || 0}
                subtitle="Club meetings and workshops"
              />
              <StatTile
                title="Check-ins today"
                value={stats?.doorCheckinsToday || 0}
                subtitle="At club events, since midnight"
              />
            </>
          )}
        </dl>
      </section>

      {/* Turnout */}
      <section
        aria-labelledby="attendance-heading"
        className="mt-14 border-t border-[var(--border-subtle)] pt-6"
      >
        <h2 id="attendance-heading" className={sectionTitle}>
          Attendance
        </h2>
        <p className={`mt-2 max-w-2xl ${meta}`}>
          Who comes to club meetings, and how often.
        </p>
        <div className="mt-6">
          <ClubAttendanceMetrics compact={narrow} />
        </div>
      </section>
    </main>
  );
}
