"use client";

import { READ_ONLY_TITLE, useReadOnly } from "@/lib/use-portal-context";
import { monthDay, venueFormat } from "@/lib/venue-time";
import { ExternalLink, Pencil, Trash2 } from "lucide-react";

import { meta, status } from "@query/ui/classes";

export interface BootcampMaterialRow {
  id: string;
  week: number;
  title: string;
  eventDate: Date | string | null;
  location?: string | null;
  materialsKey?: string | null;
  materialsFileName?: string | null;
  materialsSizeBytes?: number | null;
  solutionKey?: string | null;
  solutionFileName?: string | null;
  solutionSizeBytes?: number | null;
  recordingUrl?: string | null;
  isPublished: boolean;
  /**
   * Set for a spring member: when this fall week reaches them. Until then the
   * server leaves isPublished false.
   */
  opensAt?: Date | null;
}

interface BootcampMaterialsTableProps {
  rows: BootcampMaterialRow[];
  term: string;
  onEdit?: (row: BootcampMaterialRow) => void;
  onDelete?: (row: BootcampMaterialRow) => void;
  onSetPublished?: (row: BootcampMaterialRow, published: boolean) => void;
  isUpdating?: boolean;
}

const dateLabel = (date: Date | string | null) =>
  date
    ? venueFormat(date, {
        weekday: "short",
        month: "short",
        day: "numeric",
      })
    : "TBA";

const fileLabel = (name?: string | null, size?: number | null) => {
  const label = name ?? "Download ZIP";
  if (!size) return label;
  const megabytes = size / (1024 * 1024);
  return (
    <>
      {label}{" "}
      <span className="font-mono text-[12px] font-normal text-[var(--text-subtle)]">
        {megabytes < 0.05
          ? `${Math.ceil(size / 1024)} KB`
          : `${megabytes.toFixed(megabytes >= 10 ? 0 : 1)} MB`}
      </span>
    </>
  );
};

const fileLink =
  "font-semibold text-[var(--text-primary)] underline decoration-accent decoration-2 underline-offset-[5px] hover:decoration-[var(--text-primary)] transition-colors";
const pending = "text-[13px] text-[var(--text-subtle)]";
const cell = "py-3.5 pr-4 align-top";
// A phone's link is a full touch target, and a long file name wraps inside it.
const phoneLink = "min-h-11 min-w-0 py-2.5 break-words";
// Lets a long file name wrap, so the recording beside it stays on screen.
const tableFile = "[overflow-wrap:anywhere]";
const nothingPosted = "No workshop materials have been posted yet.";

/** A week's materials or solution ZIP, or why there is none. */
function ZipLink({
  row,
  kind,
  notYet,
  className = "",
}: {
  row: BootcampMaterialRow;
  kind: "materials" | "solution";
  notYet: string;
  className?: string;
}) {
  if (!row[`${kind}Key`]) return <span className={pending}>{notYet}</span>;
  return (
    <a
      href={`/api/bootcamp/materials/${row.id}/${kind}`}
      className={`${fileLink} ${className}`}
    >
      {fileLabel(row[`${kind}FileName`], row[`${kind}SizeBytes`])}
    </a>
  );
}

function RecordingLink({
  url,
  notYet,
  className = "",
}: {
  url?: string | null;
  notYet: string;
  className?: string;
}) {
  if (!url) return <span className={pending}>{notYet}</span>;
  return (
    <a
      href={url}
      target="_blank"
      rel="noopener noreferrer"
      className={`${fileLink} inline-flex items-center gap-1.5 ${className}`}
    >
      Watch
      <ExternalLink aria-hidden="true" strokeWidth={1.75} className="h-4 w-4" />
    </a>
  );
}

/**
 * The member's weeks below xl, where the table would put the recording off
 * screen. CSS shows this or the table, so only one is ever read out.
 */
function WeekStack({
  rows,
  term,
  recordings,
  notYet,
}: {
  rows: BootcampMaterialRow[];
  term: string;
  recordings: boolean;
  notYet: string;
}) {
  if (rows.length === 0) {
    return (
      <p className="py-8 text-[var(--text-muted)] xl:hidden">{nothingPosted}</p>
    );
  }
  return (
    <ol
      aria-label={`Bootcamp workshop materials for ${term}`}
      className="border-t border-[var(--border-subtle)] text-[15px] xl:hidden"
    >
      {rows.map((row) => (
        <li
          key={row.id}
          className="border-b border-[var(--border-subtle)] py-3.5"
        >
          <h3 className="font-semibold break-words text-[var(--text-primary)]">
            <span className={`${meta} block font-normal tabular-nums`}>
              Week {row.week}
              {!recordings && ` · ${dateLabel(row.eventDate)}`}
            </span>
            {row.title}
          </h3>
          {row.opensAt && !row.isPublished ? (
            <p className={`mt-1 ${pending}`}>Opens {monthDay(row.opensAt)}</p>
          ) : (
            <dl className="mt-1 grid grid-cols-[5.5rem_minmax(0,1fr)] items-center gap-x-3">
              <dt className={meta}>Recording</dt>
              <dd className="flex min-h-11 items-center">
                <RecordingLink
                  url={row.recordingUrl}
                  notYet={notYet}
                  className={phoneLink}
                />
              </dd>
              <dt className={meta}>Materials</dt>
              <dd className="flex min-h-11 items-center">
                <ZipLink
                  row={row}
                  kind="materials"
                  notYet={notYet}
                  className={phoneLink}
                />
              </dd>
              <dt className={meta}>Solution</dt>
              <dd className="flex min-h-11 items-center">
                <ZipLink
                  row={row}
                  kind="solution"
                  notYet={notYet}
                  className={phoneLink}
                />
              </dd>
            </dl>
          )}
        </li>
      ))}
    </ol>
  );
}

export function BootcampMaterialsTable({
  rows,
  term,
  onEdit,
  onDelete,
  onSetPublished,
  isUpdating = false,
}: BootcampMaterialsTableProps) {
  const admin = !!(onEdit || onDelete || onSetPublished);
  const readOnly = useReadOnly();
  // A spring member's rows are recordings: no session date, and nothing is
  // waiting on a workshop.
  const recordings = rows.length > 0 && rows.every((row) => row.opensAt);
  const notYet = recordings ? "Not posted" : "Posted after the workshop";

  const table = (
    <div
      className={admin ? "overflow-x-auto" : "hidden overflow-x-auto xl:block"}
    >
      <table className="w-full border-collapse text-[15px]">
        <caption className="sr-only">
          Bootcamp workshop materials for {term}, one row per week.
        </caption>
        <thead>
          <tr className="border-b border-[var(--border-subtle)]">
            {[
              "Week",
              ...(recordings ? [] : ["Date"]),
              "Workshop",
              "Materials",
              "Solution",
              "Recording",
              ...(admin ? ["Status", "Actions"] : []),
            ].map((heading) => (
              <th
                key={heading}
                scope="col"
                className="py-2.5 pr-4 text-left text-[13px] font-medium text-[var(--text-subtle)]"
              >
                {heading}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {rows.length === 0 ? (
            <tr>
              <td
                colSpan={admin ? 8 : 6}
                className="py-8 text-[var(--text-muted)]"
              >
                {nothingPosted}
              </td>
            </tr>
          ) : (
            rows.map((row) => (
              <tr
                key={row.id}
                className="border-b border-[var(--border-subtle)]"
              >
                <th
                  scope="row"
                  className={`${cell} text-left font-semibold text-[var(--text-primary)] tabular-nums`}
                >
                  {row.week}
                </th>
                {!recordings && (
                  <td
                    className={`${cell} whitespace-nowrap text-[var(--text-muted)]`}
                  >
                    {dateLabel(row.eventDate)}
                  </td>
                )}
                <td
                  className={`${cell} min-w-48 font-semibold text-[var(--text-primary)]`}
                >
                  {row.title}
                </td>
                {row.opensAt && !row.isPublished ? (
                  <td colSpan={3} className={`${cell} ${pending}`}>
                    Opens {monthDay(row.opensAt)}
                  </td>
                ) : (
                  <>
                    <td className={`${cell} min-w-48`}>
                      <ZipLink
                        row={row}
                        kind="materials"
                        notYet={notYet}
                        className={tableFile}
                      />
                    </td>
                    <td className={`${cell} min-w-48`}>
                      <ZipLink
                        row={row}
                        kind="solution"
                        notYet={notYet}
                        className={tableFile}
                      />
                    </td>
                    <td className={cell}>
                      <RecordingLink url={row.recordingUrl} notYet={notYet} />
                    </td>
                  </>
                )}
                {admin && (
                  <>
                    <td className={cell}>
                      <button
                        type="button"
                        disabled={readOnly || !onSetPublished || isUpdating}
                        title={readOnly ? READ_ONLY_TITLE : undefined}
                        onClick={() => onSetPublished?.(row, !row.isPublished)}
                        className="rounded-[var(--radius-sm)] border border-[var(--border-medium)] px-3 py-1.5 transition-colors hover:border-[var(--border-hover)] hover:bg-[var(--bg-secondary)] disabled:cursor-not-allowed disabled:opacity-50"
                      >
                        <span
                          className={status(
                            row.isPublished ? "success" : "neutral",
                          )}
                        >
                          {row.isPublished ? "Published" : "Draft"}
                        </span>
                      </button>
                    </td>
                    <td className={cell}>
                      <div className="flex items-center gap-2">
                        <button
                          type="button"
                          onClick={() => onEdit?.(row)}
                          disabled={readOnly || !onEdit || isUpdating}
                          title={readOnly ? READ_ONLY_TITLE : undefined}
                          aria-label={`Edit week ${row.week}`}
                          className="rounded-[var(--radius-sm)] border border-[var(--border-medium)] p-2 text-[var(--text-muted)] transition-colors hover:border-[var(--border-hover)] hover:text-[var(--text-primary)] disabled:opacity-50"
                        >
                          <Pencil
                            aria-hidden="true"
                            strokeWidth={1.75}
                            className="h-4 w-4"
                          />
                        </button>
                        <button
                          type="button"
                          onClick={() => onDelete?.(row)}
                          disabled={readOnly || !onDelete || isUpdating}
                          title={readOnly ? READ_ONLY_TITLE : undefined}
                          aria-label={`Delete week ${row.week}`}
                          className="rounded-[var(--radius-sm)] border border-[var(--border-medium)] p-2 text-[var(--text-muted)] transition-colors hover:border-[var(--danger)] hover:text-[var(--danger)] disabled:opacity-50"
                        >
                          <Trash2
                            aria-hidden="true"
                            strokeWidth={1.75}
                            className="h-4 w-4"
                          />
                        </button>
                      </div>
                    </td>
                  </>
                )}
              </tr>
            ))
          )}
        </tbody>
      </table>
    </div>
  );

  // The officer's table has no phone layout; it scrolls.
  if (admin) return table;
  return (
    <>
      <WeekStack
        rows={rows}
        term={term}
        recordings={recordings}
        notYet={notYet}
      />
      {table}
    </>
  );
}
