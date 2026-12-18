"use client";

import type { DateLike } from "@/lib/rpc/time";
import { useState } from "react";
import Link from "next/link";
import { Panel, panelAction } from "@/components/portal/page/Panel";
import { venueTime } from "@/lib/venue-time";
import { Check } from "lucide-react";

import type { ClubEventServiceMyEventsResponse } from "@query/contract/gen/query/v1/club_event_pb";
import { meta } from "@query/ui/classes";
import { EmptyState } from "@query/ui/EmptyState";

import {
  dateAndTime,
  dayAndTime,
  dayOfMonth,
  fullDay,
  monthAndDay,
  monthShort,
  weekdayShort,
} from "./format";

export type Occurrence = {
  id: string;
  title: string;
  date: DateLike;
  place?: string | null;
  /** Small label before the place, e.g. "Bootcamp week 3". */
  tag?: string;
};

const RECENT_LIMIT = 5;

/** A calendar tile: the top line small, the number large. */
function DateTile({ top, big }: { top: string; big: string }) {
  return (
    <div
      aria-hidden="true"
      className="flex h-14 w-14 shrink-0 flex-col items-center justify-center rounded-[var(--radius-sm)] border border-[var(--border-subtle)] bg-[var(--bg-secondary)]"
    >
      <span className="text-[11px] leading-none font-semibold tracking-wide text-[var(--text-subtle)] uppercase">
        {top}
      </span>
      <span className="mt-1 text-[20px] leading-none font-bold text-[var(--text-primary)] tabular-nums">
        {big}
      </span>
    </div>
  );
}

/** The next thing to show up for: the next club event or bootcamp session. */
export function UpNextPanel({ next }: { next?: Occurrence }) {
  return (
    <Panel id="up-next" title="Up next">
      {next ? (
        <div className="flex items-center gap-4">
          <DateTile top={weekdayShort(next.date)} big={dayOfMonth(next.date)} />
          <div className="flex min-w-0 flex-1 flex-wrap items-baseline justify-between gap-x-6 gap-y-1">
            <div className="min-w-0">
              <p className="text-[17px] font-semibold text-[var(--text-primary)]">
                {next.title}
              </p>
              <p className={`${meta} mt-0.5`}>
                {/* The tile is hidden from screen readers, so say the date. */}
                <span className="sr-only">{fullDay(next.date)}, </span>
                {next.tag ? `${next.tag} · ` : ""}
                {venueTime(next.date)}
                {/* Under the time on a phone, so the title keeps its width. */}
                {next.place && (
                  <span className="md:hidden"> · {next.place}</span>
                )}
              </p>
            </div>
            {next.place && (
              <p className="hidden text-[15px] text-[var(--text-muted)] md:block">
                {next.place}
              </p>
            )}
          </div>
        </div>
      ) : (
        <EmptyState>
          Nothing is on the calendar right now. New meetings show up here as
          soon as they are posted.
        </EmptyState>
      )}
    </Panel>
  );
}

/** What is coming after the next one, soonest first. */
export function UpcomingPanel({ events }: { events: Occurrence[] }) {
  return (
    <Panel
      id="upcoming"
      title="Upcoming events"
      action={
        <Link href="/events" className={panelAction}>
          View calendar
        </Link>
      }
    >
      {events.length === 0 ? (
        <EmptyState>
          Nothing else is scheduled yet. New events show up here as soon as they
          are posted.
        </EmptyState>
      ) : (
        <ul className="-my-1">
          {events.map((event) => (
            <li
              key={event.id}
              className="flex items-center gap-4 border-b border-[var(--border-subtle)] py-3 last:border-b-0"
            >
              <DateTile
                top={monthShort(event.date)}
                big={dayOfMonth(event.date)}
              />
              <div className="min-w-0">
                <p className="text-[15px] font-semibold text-[var(--text-primary)]">
                  {event.title}
                </p>
                <p className={`${meta} mt-0.5`}>
                  <span className="sr-only">{monthAndDay(event.date)}, </span>
                  {dayAndTime(event.date)}
                  {event.place ? ` · ${event.place}` : ""}
                </p>
              </div>
            </li>
          ))}
        </ul>
      )}
    </Panel>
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
    <Panel
      id="history"
      title="Recent check-ins"
      action={
        <>
          {total > 0 && (
            <span
              className={`${meta} ${checkIns.length > RECENT_LIMIT ? "mr-3" : ""}`}
            >
              {total} in all
            </span>
          )}
          {checkIns.length > RECENT_LIMIT && (
            <button
              type="button"
              onClick={() => setShowAll((open) => !open)}
              aria-expanded={showAll}
              className={panelAction}
            >
              {showAll ? "Show fewer" : "Show all"}
            </button>
          )}
        </>
      }
    >
      {checkIns.length === 0 ? (
        <EmptyState>
          You have not checked in to an event yet. Scan the event QR at your
          next meeting and it shows up here.
        </EmptyState>
      ) : (
        <ul className="-my-1">
          {shown.map((row) => (
            <li
              key={row.id}
              className="flex items-center gap-3 border-b border-[var(--border-subtle)] py-3 last:border-b-0"
            >
              <Check
                aria-hidden="true"
                strokeWidth={1.75}
                className="h-4 w-4 shrink-0 text-[var(--success)]"
              />
              <div className="flex min-w-0 flex-1 flex-wrap items-baseline justify-between gap-x-4 gap-y-0.5">
                <p className="text-[15px] text-[var(--text-primary)]">
                  {row.event?.title}
                </p>
                <p className={meta}>
                  {row.event?.kind === "bootcamp" ? "Bootcamp · " : ""}
                  {row.checkedInAt ? dateAndTime(row.checkedInAt) : ""}
                </p>
              </div>
            </li>
          ))}
        </ul>
      )}
    </Panel>
  );
}
