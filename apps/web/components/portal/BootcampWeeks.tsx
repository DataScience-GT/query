"use client";

import { sessionTitle } from "@/lib/public-events";
import { eventWhen, monthDay, venueDayNumber } from "@/lib/venue-time";
import { Lock } from "lucide-react";

import { itemTitle, meta } from "@query/ui/classes";

import type { BootcampMaterialRow } from "./BootcampMaterialsTable";
import { dateLabel, RecordingLink, ZipLink } from "./BootcampMaterialsTable";

// A link in a row is a full touch target, and a long file name wraps inside it.
const rowLink = "min-h-11 min-w-0 py-2.5 break-words";
const file = "flex min-w-0 items-center gap-3";
const fileName = `${meta} w-20 shrink-0 md:w-auto`;
const fileValue = "flex min-h-11 min-w-0 items-center";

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
  // oxlint-disable-next-line react/purity
  const today = venueDayNumber(Date.now());
  const daysAway = (row: BootcampMaterialRow) =>
    row.eventDate ? venueDayNumber(row.eventDate) - today : -1;
  // In spring, the newest open week while a later one is still to open; in
  // fall, the session within the next seven days. Otherwise no week is marked.
  const current = recordings
    ? weeks.some(locked)
      ? weeks.find((row) => !locked(row))
      : undefined
    : weeks.findLast((row) => daysAway(row) >= 0 && daysAway(row) < 7);

  return (
    <ol aria-label={label}>
      {weeks.map((row) => (
        <li
          key={row.id}
          className="border-t border-[var(--border-subtle)] py-4 first:border-t-0"
        >
          <p className="flex gap-3">
            <span className={meta}>Week {row.week}</span>
            {row === current && (
              <span className="text-accent text-[13px] font-semibold">
                This week
              </span>
            )}
          </p>
          <h3 className={`${itemTitle} mt-0.5 break-words`}>
            {sessionTitle(row.title)}
          </h3>
          <div className="mt-0.5 text-[15px] text-[var(--text-muted)]">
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
                {files && !posted(row) && <p className={meta}>{notYet}</p>}
                {files && posted(row) && (
                  <dl className="flex flex-col md:flex-row md:flex-wrap md:gap-x-8">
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
                )}
              </>
            )}
          </div>
        </li>
      ))}
    </ol>
  );
}
