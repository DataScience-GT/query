"use client";

import { sessionTitle } from "@/lib/public-events";
import { toDate } from "@/lib/rpc/time";
import { eventWhen, monthDay } from "@/lib/venue-time";
import { Lock } from "lucide-react";

import { meta } from "@query/ui/classes";

import type { BootcampMaterialRow } from "./BootcampMaterialsTable";
import { dateLabel, RecordingLink, ZipLink } from "./BootcampMaterialsTable";

// A link in a card is a full touch target, and a long file name wraps inside it.
const cardLink = "min-h-11 min-w-0 py-2.5 break-words";

const locked = (row: BootcampMaterialRow) => !!row.opensAt && !row.isPublished;

const posted = (row: BootcampMaterialRow) =>
  !!(row.recordingUrl || row.materialsKey || row.solutionKey);

/**
 * A member's bootcamp weeks as cards, one wide: in spring the newest week that
 * has opened, in fall the next session. `files` is off for somebody who has not
 * joined, who sees only when each week meets.
 */
export function BootcampWeeks({
  rows,
  label,
  files = true,
}: {
  rows: BootcampMaterialRow[];
  label: string;
  files?: boolean;
}) {
  // A spring member's rows are recordings: no session date, and nothing is
  // waiting on a workshop.
  const recordings = rows.length > 0 && rows.every((row) => row.opensAt);
  const notYet = recordings ? "Not posted" : "Posted after the workshop";
  const weeks = [...rows].sort((a, b) => a.week - b.week);
  // oxlint-disable-next-line react/purity
  const now = Date.now();
  const featured = recordings
    ? ([...weeks].reverse().find((row) => !locked(row)) ?? weeks[0])
    : (weeks.find(
        (row) => row.eventDate && toDate(row.eventDate).getTime() >= now,
      ) ?? weeks[weeks.length - 1]);
  // The wide card leads, so it never leaves a hole in the grid.
  const ordered = featured
    ? [featured, ...weeks.filter((row) => row !== featured)]
    : weeks;

  return (
    <ol
      aria-label={label}
      className="flex flex-col md:flex-row md:flex-wrap md:gap-3"
    >
      {ordered.map((row) => {
        const wide = row === featured;
        return (
          <li
            key={row.id}
            className={
              wide
                ? "mb-2 flex min-w-0 flex-col rounded-[20px] bg-[var(--bg-chip)] px-5 py-[22px] md:mb-0 md:min-h-[236px] md:grow md:basis-full md:py-6 lg:basis-[calc(66.666%-4px)]"
                : "grid min-w-0 grid-cols-[52px_minmax(0,1fr)] items-center border-t border-[var(--border-subtle)] py-4 md:flex md:min-h-[236px] md:grow md:basis-[calc(50%-6px)] md:flex-col md:items-stretch md:rounded-[20px] md:border-0 md:bg-[var(--bg-raised)] md:px-[22px] md:py-6 lg:basis-[calc(33.333%-8px)] [&:nth-child(2)]:border-t-0"
            }
          >
            <p
              aria-hidden="true"
              className={`leading-[0.85] font-extrabold tracking-[-0.042em] tabular-nums ${
                wide
                  ? "text-accent text-[92px] md:text-[160px]"
                  : "text-[40px] text-[var(--text-subtle)] md:text-[84px]"
              }`}
            >
              {row.week}
            </p>
            <div className="flex min-w-0 flex-1 flex-col">
              <h3
                className={`leading-tight font-bold tracking-[-0.03em] break-words text-[var(--text-primary)] ${
                  wide
                    ? "mt-4 text-2xl md:text-4xl"
                    : "text-lg md:mt-[18px] md:text-[21px]"
                }`}
              >
                <span className="sr-only">Week {row.week}: </span>
                {sessionTitle(row.title)}
              </h3>
              <div className="mt-1 flex flex-col text-[15px] text-[var(--text-muted)] md:mt-auto md:pt-4">
                {locked(row) && row.opensAt ? (
                  <p className="flex items-center gap-2">
                    <Lock
                      aria-hidden="true"
                      strokeWidth={1.8}
                      className="h-4 w-4 shrink-0"
                    />
                    Opens {monthDay(row.opensAt)}
                  </p>
                ) : (
                  <>
                    {!recordings && (
                      <p>
                        {files || !row.eventDate
                          ? dateLabel(row.eventDate)
                          : eventWhen(row.eventDate)}
                      </p>
                    )}
                    {files && !posted(row) && (
                      <p className="mt-1 text-[13px] text-[var(--text-subtle)]">
                        {notYet}
                      </p>
                    )}
                    {files && posted(row) && (
                      <dl className="mt-1 grid grid-cols-[5.5rem_minmax(0,1fr)] items-center gap-x-3">
                        <dt className={meta}>Recording</dt>
                        <dd className="flex min-h-11 min-w-0 items-center">
                          <RecordingLink
                            url={row.recordingUrl}
                            notYet={notYet}
                            className={cardLink}
                          />
                        </dd>
                        <dt className={meta}>Materials</dt>
                        <dd className="flex min-h-11 min-w-0 items-center">
                          <ZipLink
                            row={row}
                            kind="materials"
                            notYet={notYet}
                            className={cardLink}
                          />
                        </dd>
                        <dt className={meta}>Solution</dt>
                        <dd className="flex min-h-11 min-w-0 items-center">
                          <ZipLink
                            row={row}
                            kind="solution"
                            notYet={notYet}
                            className={cardLink}
                          />
                        </dd>
                      </dl>
                    )}
                  </>
                )}
              </div>
            </div>
          </li>
        );
      })}
    </ol>
  );
}
