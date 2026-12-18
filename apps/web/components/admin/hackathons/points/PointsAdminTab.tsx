"use client";

import { useState } from "react";
import { errorText } from "@/lib/rpc/errors";
import { eventWhen } from "@/lib/venue-time";
import { useQuery } from "@connectrpc/connect-query";

import type { PointsServiceEventAttendance } from "@query/contract/gen/query/v1/points_pb";
import { PointsService } from "@query/contract/gen/query/v1/points_pb";
import { Alert } from "@query/ui/Alert";
import {
  fieldLabel,
  input,
  itemTitle,
  meta,
  sectionRule,
  sectionTitle,
  status,
  table,
  tableRow,
  tableWrap,
  td,
  th,
} from "@query/ui/classes";
import { EmptyState } from "@query/ui/EmptyState";
import { Skeleton } from "@query/ui/Skeleton";

import { PointsLedger } from "./PointsLedger";

// Officer screens poll every 10s.
const POLL = { refetchInterval: 10_000 } as const;

// Enough to find anyone by scrolling the top of the board; the filter finds
// the rest without rendering a thousand rows.
const BOARD_ROWS = 100;

/** Self check-in as a status: on and ready, on with no QR yet, or off. */
function selfCheckInStatus(event: PointsServiceEventAttendance) {
  return event.selfCheckIn ? (
    <span className={status(event.hasCode ? "success" : "warning")}>
      {event.hasCode ? "Self check-in on" : "Self check-in on, no QR"}
    </span>
  ) : (
    <span className={status("neutral")}>Self check-in off</span>
  );
}

/**
 * Points for one edition, staff side: the whole leaderboard with spending,
 * one hacker's ledger with a manual adjustment, and what each event paid out.
 */
export function PointsAdminTab({ hackathonId }: { hackathonId: string }) {
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [filter, setFilter] = useState("");

  const board = useQuery(
    PointsService.method.adminLeaderboard,
    { hackathonId },
    POLL,
  );
  const attendance = useQuery(
    PointsService.method.adminAttendance,
    { hackathonId },
    POLL,
  );

  const rows = board.data?.items ?? [];
  const term = filter.trim().toLowerCase();
  const filtered = term
    ? rows.filter(
        (row) =>
          row.name.toLowerCase().includes(term) ||
          row.email.toLowerCase().includes(term),
      )
    : rows;
  const shown = filtered.slice(0, BOARD_ROWS);

  const awarded = (attendance.data?.items ?? []).reduce(
    (sum, event) => sum + event.pointsAwarded,
    0,
  );
  const spent = rows.reduce((sum, row) => sum + row.spent, 0);

  const select = (participantId: string) => {
    setSelectedId(participantId);
    // Stacked layout: the ledger is below the board, out of sight.
    if (window.matchMedia("(max-width: 1023px)").matches) {
      document
        .getElementById("points-ledger")
        ?.scrollIntoView({ behavior: "smooth", block: "start" });
    }
  };

  return (
    <div className="space-y-10">
      <section>
        <h2 className={sectionTitle}>Points</h2>
        <p className={`mt-1 tabular-nums ${meta}`}>
          {rows.length.toLocaleString("en-US")} checked-in{" "}
          {rows.length === 1 ? "hacker" : "hackers"} ·{" "}
          {awarded.toLocaleString("en-US")} points from events ·{" "}
          {spent.toLocaleString("en-US")} spent at the store
        </p>
      </section>

      <div className="grid grid-cols-1 gap-10 lg:grid-cols-[minmax(0,1fr)_26rem] lg:gap-12">
        <section className="min-w-0">
          <h3 className={itemTitle}>Leaderboard</h3>
          <div className="mt-3">
            <label htmlFor="leaderboard-filter" className={fieldLabel}>
              Filter the leaderboard
            </label>
            <input
              id="leaderboard-filter"
              type="search"
              value={filter}
              onChange={(e) => setFilter(e.target.value)}
              placeholder="Name or email"
              className={`min-h-11 ${input}`}
            />
          </div>

          {board.isLoading ? (
            <Skeleton className="mt-4 h-32" />
          ) : board.isError && !board.data ? (
            <Alert className="mt-4">
              {(board.error ? errorText(board.error) : "") ||
                "Couldn't load the leaderboard."}{" "}
              It retries every few seconds.
            </Alert>
          ) : rows.length === 0 ? (
            <EmptyState className="mt-4">
              Nobody is checked in yet. Hackers join the board when their pass
              is scanned at the registration desk (Check-in tab).
            </EmptyState>
          ) : (
            <>
              <div className={`mt-4 ${tableWrap}`}>
                <table className={`${table} sm:min-w-[540px]`}>
                  <thead>
                    <tr className="border-b border-[var(--border-subtle)]">
                      <th className={`${th} w-12 text-right`}>Rank</th>
                      <th className={th}>Hacker</th>
                      <th className={`${th} hidden text-right sm:table-cell`}>
                        Earned
                      </th>
                      <th className={`${th} hidden text-right sm:table-cell`}>
                        Spent
                      </th>
                      <th className={`${th} text-right`}>
                        <span className="sm:hidden">Points</span>
                        <span className="hidden sm:inline">To spend</span>
                      </th>
                    </tr>
                  </thead>
                  <tbody>
                    {shown.length === 0 ? (
                      <tr>
                        <td
                          colSpan={5}
                          className={`${td} py-8 text-[var(--text-muted)]`}
                        >
                          Nobody on the board matches &ldquo;{filter.trim()}
                          &rdquo;. Use Find a hacker for someone not yet checked
                          in.
                        </td>
                      </tr>
                    ) : (
                      shown.map((row) => {
                        const selected = row.participantId === selectedId;
                        return (
                          <tr
                            key={row.participantId}
                            className={`${tableRow} tabular-nums ${selected ? "bg-[var(--accent-dim)]" : ""}`}
                          >
                            <td
                              className={`${td} text-right text-[var(--text-subtle)]`}
                            >
                              {row.rank}
                            </td>
                            <td className={`${td} w-full max-w-0`}>
                              <button
                                type="button"
                                onClick={() => select(row.participantId)}
                                aria-pressed={selected}
                                className="focus-visible:outline-accent block w-full min-w-0 text-left focus-visible:outline-2 focus-visible:outline-offset-2"
                              >
                                <span className="block truncate text-[15px] font-semibold text-[var(--text-primary)]">
                                  {row.name}
                                </span>
                                <span className={`block truncate ${meta}`}>
                                  {row.email}
                                </span>
                                <span className={`block sm:hidden ${meta}`}>
                                  {row.earned.toLocaleString("en-US")} earned ·{" "}
                                  {row.spent.toLocaleString("en-US")} spent
                                </span>
                              </button>
                            </td>
                            <td
                              className={`${td} hidden text-right text-[var(--text-primary)] sm:table-cell`}
                            >
                              {row.earned.toLocaleString("en-US")}
                            </td>
                            <td
                              className={`${td} hidden text-right text-[var(--text-muted)] sm:table-cell`}
                            >
                              {row.spent.toLocaleString("en-US")}
                            </td>
                            <td
                              className={`${td} text-right text-[var(--text-primary)]`}
                            >
                              {row.available.toLocaleString("en-US")}
                            </td>
                          </tr>
                        );
                      })
                    )}
                  </tbody>
                </table>
              </div>
              {filtered.length > BOARD_ROWS && (
                <p className={`mt-3 ${meta}`}>
                  Showing the top {BOARD_ROWS} of{" "}
                  {filtered.length.toLocaleString("en-US")}. Filter to find
                  someone further down.
                </p>
              )}
            </>
          )}
        </section>

        <aside id="points-ledger" className="min-w-0 scroll-mt-24">
          <h3 className={`mb-3 ${itemTitle}`}>Hacker points</h3>
          <PointsLedger
            hackathonId={hackathonId}
            participantId={selectedId}
            onSelect={setSelectedId}
          />
        </aside>
      </div>

      <section className={sectionRule}>
        <h3 className={itemTitle}>By event</h3>
        <p className={`mt-1 ${meta}`}>
          How each event&apos;s check-ins came in, and what they paid out.
        </p>
        {attendance.isLoading ? (
          <Skeleton className="mt-4 h-32" />
        ) : attendance.isError && !attendance.data ? (
          <Alert className="mt-4">
            {(attendance.error ? errorText(attendance.error) : "") ||
              "Couldn't load events."}{" "}
            It retries every few seconds.
          </Alert>
        ) : (attendance.data?.items.length ?? 0) === 0 ? (
          <EmptyState className="mt-4">
            No events yet. Add them in the Schedule tab, with the points each is
            worth.
          </EmptyState>
        ) : (
          <div className={`mt-4 ${tableWrap}`}>
            <table className={`${table} tabular-nums md:min-w-[720px]`}>
              <thead>
                <tr className="border-b border-[var(--border-subtle)]">
                  <th className={th}>Event</th>
                  <th className={`${th} hidden text-right md:table-cell`}>
                    Worth
                  </th>
                  <th className={`${th} text-right`}>Check-ins</th>
                  <th className={`${th} hidden text-right md:table-cell`}>
                    Pass
                  </th>
                  <th className={`${th} hidden text-right md:table-cell`}>
                    Poster QR
                  </th>
                  <th className={`${th} hidden text-right md:table-cell`}>
                    By name
                  </th>
                  <th className={`${th} text-right`}>Paid out</th>
                  <th className={`${th} hidden md:table-cell`}>
                    Self check-in
                  </th>
                </tr>
              </thead>
              <tbody>
                {attendance.data?.items.map((event) => (
                  <tr key={event.eventId} className={tableRow}>
                    <td className={td}>
                      <span className="block text-[15px] text-[var(--text-primary)]">
                        {event.name}
                      </span>
                      <span className={meta}>
                        {event.startTime && eventWhen(event.startTime)}
                      </span>
                      <span className={`mt-1 block md:hidden ${meta}`}>
                        {`Worth ${event.points} · pass ${event.byScan} · poster QR ${event.byCode} · by name ${event.byManual}`}
                      </span>
                      <span className="mt-1 block md:hidden">
                        {selfCheckInStatus(event)}
                      </span>
                    </td>
                    <td
                      className={`${td} hidden text-right text-[var(--text-primary)] md:table-cell`}
                    >
                      {event.points}
                    </td>
                    <td
                      className={`${td} text-right text-[var(--text-primary)]`}
                    >
                      {event.total}
                    </td>
                    <td
                      className={`${td} hidden text-right text-[var(--text-muted)] md:table-cell`}
                    >
                      {event.byScan}
                    </td>
                    <td
                      className={`${td} hidden text-right text-[var(--text-muted)] md:table-cell`}
                    >
                      {event.byCode}
                    </td>
                    <td
                      className={`${td} hidden text-right text-[var(--text-muted)] md:table-cell`}
                    >
                      {event.byManual}
                    </td>
                    <td
                      className={`${td} text-right text-[var(--text-primary)]`}
                    >
                      {event.pointsAwarded.toLocaleString("en-US")}
                    </td>
                    <td className={`${td} hidden md:table-cell`}>
                      {selfCheckInStatus(event)}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>
    </div>
  );
}
