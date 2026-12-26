"use client";

import { sessionTitle } from "@/lib/public-events";
import { eventWhen, monthDay } from "@/lib/venue-time";
import { Lock } from "lucide-react";

import { itemTitle, meta } from "@query/ui/classes";

import type { BootcampMaterialRow } from "./BootcampMaterialsTable";
import { dateLabel, RecordingLink, ZipLink } from "./BootcampMaterialsTable";

// A link in a row is a full touch target, and a long file name wraps inside it.
const rowLink = "min-h-11 min-w-0 py-2.5 break-words";
const file = "flex min-w-0 items-center gap-3";
const fileName = `${meta} w-20 shrink-0 md:w-auto`;
const fileValue = "flex min-h-11 min-w-0 items-center";
const cell = "mt-0.5 text-[15px] text-[var(--text-muted)] lg:mt-0";

const locked = (row: BootcampMaterialRow) => !!row.opensAt && !row.isPublished;

const posted = (row: BootcampMaterialRow) =>
  !!(row.recordingUrl || row.materialsKey || row.solutionKey);

/**
 * A member's bootcamp weeks as one list, newest first. `files` is off for
 * somebody who has not joined, who sees only when each week meets.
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
  const weeks = [...rows].sort((a, b) => b.week - a.week);
  // Week, topic, date, then files: fixed tracks, so the rows line up.
  const columns = !files
    ? "lg:grid-cols-[5rem_minmax(0,1fr)_11rem]"
    : recordings
      ? "lg:grid-cols-[5rem_minmax(0,1fr)_minmax(0,2fr)]"
      : "lg:grid-cols-[5rem_minmax(0,1fr)_6.5rem_minmax(0,2fr)]";

  return (
    <ol aria-label={label}>
      {weeks.map((row) => (
        <li
          key={row.id}
          className={`border-t border-[var(--border-subtle)] py-4 first:border-t-0 lg:grid lg:items-baseline lg:gap-x-6 ${columns}`}
        >
          <p className={meta}>Week {row.week}</p>
          <h3 className={`${itemTitle} mt-0.5 break-words lg:mt-0`}>
            {sessionTitle(row.title)}
          </h3>
          {!recordings && (
            <p className={cell}>
              {!locked(row) &&
                (files || !row.eventDate
                  ? dateLabel(row.eventDate)
                  : eventWhen(row.eventDate))}
            </p>
          )}
          {locked(row) && row.opensAt ? (
            <p className={`${cell} flex items-baseline gap-2`}>
              <Lock
                aria-hidden="true"
                strokeWidth={1.8}
                className="h-4 w-4 shrink-0 self-center"
              />
              Opens {monthDay(row.opensAt)}
            </p>
          ) : (
            files &&
            (posted(row) ? (
              <dl
                className={`${cell} flex flex-col md:flex-row md:flex-wrap md:gap-x-8 lg:gap-x-6`}
              >
                <div className={file}>
                  <dt className={fileName}>Recording</dt>
                  <dd className={fileValue}>
                    <RecordingLink
                      url={row.recordingUrl}
                      notYet={notYet}
                      className={rowLink}
                    />
                  </dd>
                </div>
                <div className={file}>
                  <dt className={fileName}>Materials</dt>
                  <dd className={fileValue}>
                    <ZipLink
                      row={row}
                      kind="materials"
                      notYet={notYet}
                      className={rowLink}
                    />
                  </dd>
                </div>
                <div className={file}>
                  <dt className={fileName}>Solution</dt>
                  <dd className={fileValue}>
                    <ZipLink
                      row={row}
                      kind="solution"
                      notYet={notYet}
                      className={rowLink}
                    />
                  </dd>
                </div>
              </dl>
            ) : (
              <p className={`${meta} mt-0.5 lg:mt-0`}>{notYet}</p>
            ))
          )}
        </li>
      ))}
    </ol>
  );
}
