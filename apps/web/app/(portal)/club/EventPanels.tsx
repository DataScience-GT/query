"use client";

import type { DateLike } from "@/lib/rpc/time";
import { useState } from "react";
import Link from "next/link";
import { blockTitle } from "@/components/portal/ClubHeader";
import { eventWhen, monthDay, venueFormat, venueTime } from "@/lib/venue-time";
import { Check } from "lucide-react";

import type { ClubEventServiceMyEventsResponse } from "@query/contract/gen/query/v1/club_event_pb";

export type Occurrence = {
  id: string;
  title: string;
  date: DateLike;
  place?: string | null;
  /** Small label before the date, e.g. "Bootcamp". */
  tag?: string;
};

const RECENT_LIMIT = 5;

const quietAction =
  "inline-flex min-h-11 shrink-0 items-center text-[15px] font-medium text-[var(--text-muted)] transition-colors hover:text-[var(--text-primary)]";
const empty = "mt-3 text-base text-[var(--text-muted)]";
const row = "border-t border-[var(--border-subtle)] first:border-t-0";

/** The next thing to show up for: the next club event or bootcamp session. */
export function UpNextPanel({ next }: { next?: Occurrence }) {
  return (
    <section
      id="upcoming"
      aria-labelledby="next-title"
      className="min-w-0 scroll-mt-6 lg:col-start-1 lg:row-start-1"
    >
      <h2 id="next-title" className={blockTitle}>
        Next event
      </h2>
      {next ? (
        <div className="mt-5 flex flex-col gap-5 md:mt-8 md:flex-row md:items-end md:gap-9">
          <p aria-hidden="true" className="flex shrink-0 items-end gap-4">
            <span className="text-accent -ml-1 text-[92px] leading-[0.8] font-extrabold tracking-[-0.042em] tabular-nums md:text-[160px] xl:text-[216px]">
              {venueFormat(next.date, { day: "numeric" })}
            </span>
            <span className="text-2xl leading-none font-semibold text-[var(--text-primary)] md:hidden">
              {venueFormat(next.date, { month: "long" })}
            </span>
          </p>
          <div className="min-w-0">
            <h3 className="text-2xl leading-tight font-bold tracking-[-0.04em] break-words text-[var(--text-primary)] md:text-[40px]">
              {next.title}
            </h3>
            <p className="mt-1.5 text-[17px] text-[var(--text-secondary)] md:mt-2">
              {next.tag ? `${next.tag} · ` : ""}
              {venueFormat(next.date, { weekday: "long" })},{" "}
              {/* Beside the big number on a phone, so only read out there. */}
              <span className="sr-only md:not-sr-only">
                {monthDay(next.date)},{" "}
              </span>
              {venueTime(next.date)}
              {next.place && (
                <span className="md:block md:text-[var(--text-muted)]">
                  <span className="md:hidden">, </span>
                  {next.place}
                </span>
              )}
            </p>
          </div>
        </div>
      ) : (
        <p className={empty}>No events yet</p>
      )}
    </section>
  );
}

/** What is coming after the next one, soonest first. */
export function UpcomingPanel({ events }: { events: Occurrence[] }) {
  if (events.length === 0) return null;

  return (
    <section
      aria-labelledby="upcoming-title"
      className="min-w-0 lg:col-start-1 lg:pt-8"
    >
      <div className="flex items-end justify-between gap-4">
        <h2 id="upcoming-title" className={blockTitle}>
          Upcoming
        </h2>
        <Link href="/events" className={quietAction}>
          All events
        </Link>
      </div>
      <ul className="mt-2">
        {events.map((event) => (
          <li
            key={event.id}
            className={`${row} flex flex-col gap-0.5 py-3.5 md:flex-row md:items-baseline md:justify-between md:gap-6`}
          >
            <p className="min-w-0 text-[17px] font-semibold break-words text-[var(--text-primary)]">
              {event.title}
            </p>
            <p className="text-[15px] text-[var(--text-muted)] md:text-right">
              {eventWhen(event.date)}
              {event.place ? `, ${event.place}` : ""}
            </p>
          </li>
        ))}
      </ul>
    </section>
  );
}

type CheckInRow = ClubEventServiceMyEventsResponse["items"][number];

/** The last five check-ins, with the rest one press away. */
export function RecentCheckInsPanel({
  checkIns,
  total,
}: {
  checkIns: CheckInRow[];
  total: number;
}) {
  const [showAll, setShowAll] = useState(false);
  const shown = showAll ? checkIns : checkIns.slice(0, RECENT_LIMIT);

  return (
    <section
      id="history"
      aria-labelledby="history-title"
      className="min-w-0 scroll-mt-6 lg:col-start-1 lg:pt-8"
    >
      <div className="flex items-baseline justify-between gap-4">
        <h2 id="history-title" className={blockTitle}>
          Check-ins
        </h2>
        {total > 0 && (
          <span className="text-base text-[var(--text-muted)] tabular-nums">
            {total}
          </span>
        )}
      </div>
      {checkIns.length === 0 ? (
        <p className={empty}>No check-ins yet</p>
      ) : (
        <ul className="mt-3">
          {shown.map((entry) => (
            <li key={entry.id} className="flex min-h-12 gap-3 py-2">
              <Check
                aria-hidden="true"
                strokeWidth={1.8}
                className="mt-1 h-[18px] w-[18px] shrink-0 text-[var(--text-muted)]"
              />
              <div className="flex min-w-0 flex-1 flex-col md:flex-row md:items-baseline md:justify-between md:gap-4">
                <p className="min-w-0 text-base break-words text-[var(--text-primary)] md:text-[15px]">
                  {entry.event?.title}
                </p>
                <p className="shrink-0 text-[15px] text-[var(--text-muted)] md:font-[family-name:var(--font-mono)] md:text-sm">
                  {entry.event?.kind === "bootcamp" &&
                  !/bootcamp/i.test(entry.event.title)
                    ? "Bootcamp · "
                    : ""}
                  {entry.checkedInAt
                    ? `${venueFormat(entry.checkedInAt, { month: "short", day: "numeric" })}, ${venueTime(entry.checkedInAt)}`
                    : ""}
                </p>
              </div>
            </li>
          ))}
        </ul>
      )}
      {checkIns.length > RECENT_LIMIT && (
        <button
          type="button"
          onClick={() => setShowAll((open) => !open)}
          aria-expanded={showAll}
          className={quietAction}
        >
          {showAll ? "Show less" : "Show all"}
        </button>
      )}
    </section>
  );
}
