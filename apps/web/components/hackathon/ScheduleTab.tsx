"use client";

import React from "react";
import Link from "next/link";
import {
  pointsLabel,
  venueDayTime,
  venueTime,
} from "@/components/hackathon/points/format";
import { RaisedCard } from "@/components/portal/page/RaisedCard";
import { errorText } from "@/lib/rpc/errors";
import { toDate } from "@/lib/rpc/time";
import { useQuery } from "@connectrpc/connect-query";
import { ArrowRight } from "lucide-react";

import { HackathonCheckInService } from "@query/contract/gen/query/v1/hackathon_checkin_pb";
import { VENUE_TZ } from "@query/core";
import { body, btnSecondary, meta } from "@query/ui/classes";

// The event runs in Atlanta; pinning the zone keeps every viewer, and the
// server render, on the venue's clock rather than the browser's.
const dayFmt = new Intl.DateTimeFormat("en-US", {
  timeZone: VENUE_TZ,
  weekday: "short",
  month: "short",
  day: "numeric",
});

// Types whose name does not already say what they are.
const TAGGED = new Set(["workshop", "sponsor_session"]);

/** Day heading plus a start and an end time ("2:00 PM", "4:00 PM"); the end
 *  carries its weekday only when it falls on a different day (overnight
 *  hacking blocks: "Sun 9:00 AM"). */
function formatEventTime(start: Date | string, end: Date | string) {
  const s = new Date(start);
  const e = new Date(end);
  const startDay = dayFmt.format(s);
  const endDay = dayFmt.format(e);
  return {
    day: startDay,
    start: venueTime(s),
    end: endDay === startDay ? venueTime(e) : venueDayTime(e),
  };
}

// The clock to the minute. React reads the snapshot more than once per render
// and needs the same answer each time, so it is not Date.now() itself.
const currentMinute = () => Math.floor(Date.now() / 60_000) * 60_000;
function subscribeMinute(onChange: () => void) {
  const id = setInterval(onChange, 60_000);
  return () => clearInterval(id);
}

const blockTitle =
  "font-[family-name:var(--font-display)] text-[30px] leading-none font-bold tracking-[-0.045em] text-[var(--text-primary)] md:text-[40px]";

export function ScheduleTab({
  hackathonId,
  team,
}: {
  hackathonId: string;
  /** A registered viewer's team, `null` with none; left out for anyone else. */
  team?: { name: string; currentMembers: number } | null;
}) {
  const {
    data: eventsData,
    isLoading: eventsLoading,
    isError: eventsError,
    error,
    refetch,
  } = useQuery(HackathonCheckInService.method.getEvents, { hackathonId });

  const events = eventsData?.items;

  // Null on the server and while hydrating, so the first client render agrees
  // with the server's; past and live rows only show once the clock is known.
  const now = React.useSyncExternalStore<number | null>(
    subscribeMinute,
    currentMinute,
    () => null,
  );

  // Rows grouped under the venue-clock day they start on. The query returns
  // them in start order, so a day change means a new group.
  type Event = NonNullable<typeof events>[number];
  const days: {
    day: string;
    rows: {
      start: string;
      end: string;
      startsAt: number;
      endsAt: number;
      event: Event;
    }[];
  }[] = [];
  for (const event of events ?? []) {
    // Go always sets both; an event without them has no day to sit under.
    if (!event.startTime || !event.endTime) continue;
    const startsAt = toDate(event.startTime);
    const endsAt = toDate(event.endTime);
    const { day, start, end } = formatEventTime(startsAt, endsAt);
    const row = {
      start,
      end,
      startsAt: startsAt.getTime(),
      endsAt: endsAt.getTime(),
      event,
    };
    const last = days[days.length - 1];
    if (last && last.day === day) last.rows.push(row);
    else days.push({ day, rows: [row] });
  }

  return (
    <div className="grid grid-cols-1 items-start gap-10 lg:grid-cols-[minmax(0,1fr)_400px] lg:gap-16">
      <section className="min-w-0">
        <div className="flex items-baseline justify-between gap-4 pb-4">
          <h3 className={blockTitle}>Schedule</h3>
          {!!events?.length && (
            <span className={meta}>{events.length} events</span>
          )}
        </div>

        {eventsLoading ? (
          <p className={`border-t border-[var(--border-subtle)] pt-5 ${body}`}>
            Loading schedule…
          </p>
        ) : eventsError ? (
          <div className="flex flex-col items-start gap-4 border-t border-[var(--border-subtle)] pt-5">
            <p className="text-[15px] text-[var(--danger)]">
              Couldn&apos;t load the schedule. {errorText(error)}
            </p>
            <button
              type="button"
              onClick={() => refetch()}
              className={btnSecondary}
            >
              Try again
            </button>
          </div>
        ) : !events || events.length === 0 ? (
          <p className="text-[var(--text-subtle)]">No schedule yet</p>
        ) : (
          <div className="space-y-8">
            {days.map(({ day, rows }) => (
              <div key={day}>
                <h4 className="border-b-2 border-[var(--text-primary)] pb-1.5 text-[15px] font-semibold text-[var(--text-primary)]">
                  {day}
                </h4>
                <ul>
                  {rows.map(({ start, end, startsAt, endsAt, event }) => {
                    const past = now !== null && endsAt <= now;
                    const live = now !== null && !past && startsAt <= now;
                    return (
                      <li
                        key={event.id}
                        aria-current={live ? "time" : undefined}
                        className="grid grid-cols-[5.5rem_minmax(0,1fr)] gap-x-4 gap-y-0.5 border-b border-[var(--border-subtle)] py-2.5 text-[15px] sm:grid-cols-[8.5rem_minmax(0,1fr)_minmax(0,11rem)]"
                      >
                        <span className="row-span-2 text-[13px] leading-6">
                          {live ? (
                            <>
                              <span className="text-accent block font-semibold">
                                Now
                              </span>
                              <span className="sr-only">{start}</span>
                            </>
                          ) : (
                            <span
                              className={`block ${past ? "text-[var(--text-muted)]" : "text-[var(--text-secondary)]"}`}
                            >
                              {start}
                            </span>
                          )}
                          <span className="sr-only"> to </span>
                          <span className="block text-[var(--text-muted)]">
                            {end}
                          </span>
                        </span>
                        <div className="min-w-0">
                          <p
                            className={`leading-6 font-semibold ${past ? "text-[var(--text-muted)]" : "text-[var(--text-primary)]"}`}
                          >
                            {event.name}
                          </p>
                          {event.description && (
                            <p className="mt-0.5 text-[13px] leading-relaxed text-[var(--text-muted)]">
                              {event.description}
                            </p>
                          )}
                        </div>
                        <span className="col-start-2 text-[13px] leading-6 text-[var(--text-muted)] sm:col-start-auto">
                          {event.location}
                          {TAGGED.has(event.type) &&
                            ` · ${event.type.replace(/_/g, " ")}`}
                          {event.points > 0 && (
                            <>
                              {" · "}
                              <span className="whitespace-nowrap">
                                {pointsLabel(event.points)}
                              </span>
                            </>
                          )}
                        </span>
                      </li>
                    );
                  })}
                </ul>
              </div>
            ))}
          </div>
        )}
      </section>

      {team !== undefined && (
        <RaisedCard aria-labelledby="team-title">
          <h3 id="team-title" className={blockTitle}>
            Team
          </h3>
          <p className="mt-4 text-xl font-semibold break-words text-[var(--text-primary)]">
            {team?.name ?? "No team"}
          </p>
          {team && (
            <p className="text-[var(--text-subtle)]">
              {team.currentMembers}{" "}
              {team.currentMembers === 1 ? "member" : "members"}
            </p>
          )}
          <Link
            href="?tab=TEAMS"
            className="focus-visible:outline-accent mt-2 inline-flex min-h-11 items-center gap-2 font-semibold text-[var(--text-primary)] focus-visible:outline-2 focus-visible:outline-offset-2"
          >
            {team ? "Open team" : "Find a team"}
            <ArrowRight
              aria-hidden="true"
              strokeWidth={1.8}
              className="text-accent h-5 w-5"
            />
          </Link>
        </RaisedCard>
      )}
    </div>
  );
}
