"use client";

import { toDate } from "@/lib/rpc/time";

import { btnPrimary, itemTitle, object, textLink } from "@query/ui/classes";

import type { Assignment } from "./desk";
import {
  clockTime,
  deskMeta,
  deskStatus,
  roomPlace,
  startableAssignment,
  startsIn,
} from "./desk";
import { useItinerary } from "./use-itinerary";
import { useServerNow } from "./use-server-now";

/** "1116 · Klaus": the room or table, then its building. */
function placeName(assignment: Assignment) {
  return roomPlace(assignment.roomName, assignment.buildingName);
}

/**
 * The presentations organizers assigned to this judge, soonest first, as cards
 * on a phone-width column: the one to go to next is boxed in the accent with
 * the desk's one primary button, the rest say where they stand. Nothing shows
 * for a judge with none.
 */
export function Itinerary({
  hackathonId,
  judgingOpen,
  onOpen,
  onPickRoom,
}: {
  hackathonId: string;
  judgingOpen: boolean;
  /** Opens the project's evaluation sheet. */
  onOpen: (entryId: string, challengeId: string) => void;
  /** Members only: opens the room picker. */
  onPickRoom?: () => void;
}) {
  const itinerary = useItinerary(hackathonId);
  const now = useServerNow(itinerary.data?.serverNow, itinerary.dataUpdatedAt);

  const assignments = itinerary.data?.presentations ?? [];
  if (assignments.length === 0) return null;

  const startable = startableAssignment(assignments, judgingOpen);
  const next = assignments.find((a) => !a.graded && !a.takenOver) ?? null;
  const gradedCount = assignments.filter((a) => a.graded).length;

  return (
    <section aria-label="Presentations assigned to you" className="mt-8">
      <div className="flex items-baseline justify-between gap-4">
        <h2 className={itemTitle}>Assigned to you</h2>
        <p className={`${deskMeta} tabular-nums`} aria-live="polite">
          {gradedCount} of {assignments.length} graded
        </p>
      </div>

      {!next && (
        <p className={`mt-2 ${deskMeta}`}>
          Nothing left to judge from what was assigned to you.
        </p>
      )}

      <ul className="mt-4 space-y-3">
        {assignments.map((assignment) => {
          const isNext = assignment === next;
          const startsAt = assignment.startsAt
            ? toDate(assignment.startsAt).getTime()
            : 0;
          const timing =
            isNext && now !== null
              ? startsAt <= now
                ? "Presenting now"
                : `Starts ${startsIn(startsAt - now)}`
              : null;
          return (
            <li
              key={assignment.id}
              className={`p-4 ${
                isNext
                  ? "border-accent rounded-[var(--radius-md)] border bg-[var(--bg-card)]"
                  : object
              }`}
            >
              <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
                {assignment.graded ? (
                  <span className={deskStatus("success")}>Graded</span>
                ) : assignment.takenOver ? (
                  <span className={deskStatus("neutral")}>Being graded</span>
                ) : isNext ? (
                  <span className={deskStatus("accent")}>Next</span>
                ) : (
                  <span className={deskStatus("neutral")}>Not started</span>
                )}
                {timing && <span className={deskMeta}>{timing}</span>}
              </div>
              <p
                className={`mt-2 break-words ${
                  isNext
                    ? itemTitle
                    : "text-[17px] leading-snug font-semibold text-[var(--text-primary)]"
                }`}
              >
                {assignment.title}
              </p>
              <p className={`mt-1 ${deskMeta}`}>
                <span className="tabular-nums">
                  {clockTime(assignment.startsAt)}
                </span>
                {" · "}
                {assignment.roomKind === "table" ? "Table" : "Room"}{" "}
                {placeName(assignment)}
                {" · "}
                {assignment.challengeLabel}
              </p>

              {assignment === startable && (
                <button
                  type="button"
                  className={`${btnPrimary} mt-4 min-h-11 w-full sm:w-auto`}
                  onClick={() =>
                    onOpen(assignment.entryId, assignment.challengeId)
                  }
                >
                  Start grading
                </button>
              )}
              {isNext && !assignment.inRoom && (
                <p className={`mt-3 ${deskMeta}`}>
                  You are not seated there. Go to {placeName(assignment)} to
                  judge it.{" "}
                  {onPickRoom && (
                    <button
                      type="button"
                      className={`${textLink} min-h-11`}
                      onClick={onPickRoom}
                    >
                      Pick your room or table
                    </button>
                  )}
                </p>
              )}
            </li>
          );
        })}
      </ul>
    </section>
  );
}
