"use client";

import { useState } from "react";
import { useDebounced } from "@/components/admin/hackathons/points/use-debounced";
import { errorText } from "@/lib/rpc/errors";
import {
  callUnaryMethod,
  createConnectQueryKey,
  useMutation,
  useQuery,
  useTransport,
} from "@connectrpc/connect-query";
import { keepPreviousData, useQueryClient } from "@tanstack/react-query";
import { ChevronRight } from "lucide-react";

import type { Tone } from "@query/ui/classes";
import { JudgingDeskService } from "@query/contract/gen/query/v1/judging_desk_pb";
import {
  body,
  btnPrimary,
  btnSecondary,
  fieldLabel,
  input,
  itemTitle,
  object,
  textLink,
} from "@query/ui/classes";

import type { DeskContext, ListedProject, StationKind } from "./desk";
import {
  addSkip,
  clockTime,
  deskLabel,
  deskMeta,
  deskStatus,
  epochMs,
  ICON_STROKE,
  inOrAt,
  nextPresentation,
  roomPlace,
  startsIn,
} from "./desk";
import { useServerNow } from "./use-server-now";

export type QueueFilters = {
  /** Null: the server's pick, the judge's room's challenge or General. */
  challengeId: string | null;
  search: string;
  hideJudged: boolean;
  inMyRoomOnly: boolean;
};

export const DEFAULT_FILTERS: QueueFilters = {
  challengeId: null,
  search: "",
  hideJudged: true,
  inMyRoomOnly: true,
};

/**
 * What the judge turned down since they last graded a project, and the
 * project Grade next project last sent them to. The desk holds it, so it
 * outlives the project sheet that replaces this list.
 */
export type SkipState = { skipped: string[]; offered: string | null };

export const NO_SKIPS: SkipState = { skipped: [], offered: null };

export function progress(
  project: ListedProject,
  now: number | null,
): { tone: Tone; text: string } {
  if (project.myEvaluation?.counted) return { tone: "success", text: "Judged" };
  if (project.myEvaluation) return { tone: "warning", text: "Incomplete" };
  // Another judge's, so the judge's own half-written draft is not the news.
  if (project.grading === "graded") return { tone: "neutral", text: "Graded" };
  if (project.grading === "in_progress") {
    return { tone: "neutral", text: "Being graded" };
  }
  // Never says which judge.
  if (project.grading === "reserved") {
    return {
      tone: "neutral",
      text: project.reservedUntil
        ? `Reserved for another judge until ${clockTime(project.reservedUntil)}`
        : "Reserved for another judge",
    };
  }
  if (project.hasDraft) return { tone: "warning", text: "Draft saved" };
  const p = project.presentation;
  const startsAt = epochMs(p?.startsAt);
  const endsAt = epochMs(p?.endsAt);
  if (
    startsAt !== undefined &&
    endsAt !== undefined &&
    now !== null &&
    startsAt <= now &&
    now < endsAt
  ) {
    return { tone: "neutral", text: "Presenting now" };
  }
  // Its slot is over and nobody graded it.
  if (endsAt !== undefined && now !== null && now >= endsAt) {
    return { tone: "neutral", text: "Not graded" };
  }
  return { tone: "neutral", text: "Not started" };
}

/** When and who; the place too, unless the list is already that place's. */
function where(project: ListedProject, showPlace: boolean) {
  const p = project.presentation;
  const team =
    project.participantCount === 1
      ? "Solo"
      : `Team of ${project.participantCount}`;
  if (!p) return team;
  if (!showPlace) return `${clockTime(p.startsAt)} · ${team}`;
  return `${clockTime(p.startsAt)} · ${roomPlace(p.roomName, p.buildingName)} · ${team}`;
}

/**
 * The projects to judge. With a schedule and a seat, the presentation in the
 * judge's room that is on now, or next, sits on top as the one thing to do.
 */
export function ProjectQueue({
  hackathonId,
  context,
  filters,
  onFilters,
  onOpen,
  skips,
  onSkips,
  onShowSubmitted,
  onPickRoom,
  startingEntryId = null,
}: {
  hackathonId: string;
  context: DeskContext;
  filters: QueueFilters;
  onFilters: (next: QueueFilters) => void;
  onOpen: (entryId: string, challengeId: string) => void;
  skips: SkipState;
  onSkips: (next: SkipState) => void;
  /** Switches the desk to the judge's submitted evaluations. */
  onShowSubmitted: () => void;
  /** Members only: opens the room picker. */
  onPickRoom?: () => void;
  /**
   * The project the itinerary above starts with the desk's one primary button.
   * Its card is not repeated here, and this list's buttons turn secondary.
   */
  startingEntryId?: string | null;
}) {
  const assignedFirst = startingEntryId !== null;
  const search = useDebounced(filters.search.trim(), 300);
  const list = useQuery(
    JudgingDeskService.method.projects,
    {
      hackathonId,
      challengeId: filters.challengeId ?? undefined,
      search: search || undefined,
      hideJudged: filters.hideJudged,
      inMyRoomOnly: filters.inMyRoomOnly,
    },
    { refetchInterval: 15_000, placeholderData: keepPreviousData },
  );
  const now = useServerNow(list.data?.serverNow, list.dataUpdatedAt);
  const transport = useTransport();
  const queryClient = useQueryClient();
  // Skipping a project the judge only opened gives it back. A failure changes
  // nothing the judge needs to hear: the hold lapses by itself.
  const { mutate: release } = useMutation(
    JudgingDeskService.method.releaseGrading,
    {
      onSettled: () =>
        void queryClient.invalidateQueries({
          queryKey: createConnectQueryKey({
            schema: JudgingDeskService.method.projects,
            input: { hackathonId },
            cardinality: undefined,
          }),
        }),
    },
  );
  const [finding, setFinding] = useState(false);
  // Where the last "Grade next project" found nothing, and why.
  const [none, setNone] = useState<{
    challengeId: string;
    label: string;
    needsRoom: boolean;
    allSkipped: boolean;
  } | null>(null);
  const [findError, setFindError] = useState<string | null>(null);

  // Tops are challenges whose parent the judge cannot see: the roots for a
  // member, the room's challenge for a guest.
  const visible = context.challenges;
  const roots = visible.filter(
    (c) => !c.parentId || !visible.some((p) => p.id === c.parentId),
  );
  const below = (id: string) => {
    const found: typeof visible = [];
    const queue = [id];
    while (queue.length > 0) {
      const parent = queue.shift();
      for (const c of visible) {
        if (c.parentId === parent) {
          found.push(c);
          queue.push(c.id);
        }
      }
    }
    return found;
  };

  const data = list.data;
  const challenge = data?.challenge;
  // Only a presentation in the judge's own room is theirs to do next, and not
  // one that another judge has graded or is grading.
  const next =
    data && data.roomFilter === "applied" && now !== null
      ? nextPresentation(
          data.projects.filter(
            (p) => p.grading === "open" || p.grading === "mine",
          ),
          now,
        )
      : null;
  const rest = data ? data.projects.filter((p) => p !== next) : [];

  // Nothing left to judge. With no search to blame, that is the one thing the
  // judge needs to hear, so it sits above the filters instead of under them.
  const empty =
    data && challenge && !next && rest.length === 0 ? (
      <EmptyQueue
        search={search}
        hideJudged={filters.hideJudged}
        roomOnly={data.roomFilter === "applied"}
        roomKind={context.room?.kind ?? "room"}
        challengeLabel={challenge.label}
        judgedCount={data.judgedCount}
        onShowSubmitted={onShowSubmitted}
        onShowAll={() => onFilters({ ...filters, inMyRoomOnly: false })}
      />
    ) : null;
  const emptyFirst = !!empty && !search;

  // With judged projects shown, a count of all of them hides how many are left.
  // The same goes for projects with other judges.
  const judged = rest.filter((p) => p.myEvaluation?.counted).length;
  const taken = rest.filter(
    (p) =>
      p.grading === "graded" ||
      p.grading === "in_progress" ||
      p.grading === "reserved",
  ).length;
  const mixed = (!filters.hideJudged && judged > 0) || taken > 0;

  async function gradeNext(skipped = skips.skipped) {
    if (!challenge) return;
    setFinding(true);
    setNone(null);
    setFindError(null);
    try {
      const found = await callUnaryMethod(
        transport,
        JudgingDeskService.method.nextProject,
        {
          hackathonId,
          challengeId: filters.challengeId ?? undefined,
          skip: skipped,
        },
      );
      const foundChallenge = found.challenge ?? challenge;
      // With everything on offer skipped, the skips start over, so trying
      // again later goes back to the first of them: that team may be back.
      onSkips(
        found.allSkipped
          ? NO_SKIPS
          : { skipped, offered: found.entryId ?? null },
      );
      if (found.entryId) {
        onOpen(found.entryId, foundChallenge.id);
      } else {
        setNone({
          challengeId: foundChallenge.id,
          label: foundChallenge.label,
          needsRoom: found.needsRoom,
          allSkipped: found.allSkipped,
        });
      }
    } catch (error) {
      setFindError(
        errorText(error) || "The next project did not load. Try again.",
      );
    } finally {
      setFinding(false);
    }
  }

  // For a team that is away from its table: passes over the project Grade next
  // project last sent the judge to, and opens the one after it.
  function skipOffered() {
    const { offered, skipped } = skips;
    if (!offered) return;
    release({ hackathonId, entryId: offered, challengeId: challenge?.id });
    void gradeNext(addSkip(skipped, offered));
  }
  const offeredTitle = data?.projects.find(
    (p) => p.id === skips.offered,
  )?.title;

  // Above the filters, so it is the first thing on a phone's screen. It only
  // exists in the judge's own room, which the heading already names.
  const nextStart = epochMs(next?.presentation?.startsAt) ?? 0;
  const upNext =
    data && challenge && next?.presentation && next.id !== startingEntryId ? (
      <div className={`mb-6 ${object} p-5`}>
        {now !== null && nextStart <= now ? (
          <p className={deskStatus("accent")}>Presenting now</p>
        ) : (
          <p className={deskStatus("neutral")}>
            Up next
            {now !== null && `, ${startsIn(nextStart - now)}`}
          </p>
        )}
        <h2 className={`mt-2 ${itemTitle}`}>{next.title}</h2>
        <div className="mt-1 flex flex-wrap items-center gap-x-3 gap-y-1">
          <p className={deskMeta}>{where(next, false)}</p>
          {next.assignedToYou && (
            <span className={deskStatus("accent")}>Assigned to you</span>
          )}
          {next.flagged && (
            <span
              className={deskStatus("warning")}
              title="Organizers flagged this team for a check-in rule."
            >
              Flagged
            </span>
          )}
        </div>
        <button
          type="button"
          className={`${assignedFirst ? btnSecondary : btnPrimary} mt-5 min-h-11 w-full sm:w-auto`}
          onClick={() => onOpen(next.id, challenge.id)}
        >
          {next.hasDraft ? "Keep judging" : "Judge this project"}
        </button>
      </div>
    ) : null;

  return (
    <div className="mt-6">
      {upNext}

      {emptyFirst && <div className="mb-8">{empty}</div>}

      {data && challenge && (
        <div className="mb-6">
          {context.state === "open" && (
            <div className="flex flex-wrap items-center gap-x-5 gap-y-1">
              <button
                type="button"
                className={`${upNext || assignedFirst ? btnSecondary : btnPrimary} min-h-11 w-full sm:w-auto`}
                disabled={finding}
                onClick={() => void gradeNext()}
              >
                {finding ? "Finding a project…" : "Grade next project"}
              </button>
              {skips.offered && (
                <button
                  type="button"
                  className={`${textLink} min-h-11`}
                  aria-label={offeredTitle ? `Skip ${offeredTitle}` : undefined}
                  disabled={finding}
                  onClick={skipOffered}
                >
                  Skip
                </button>
              )}
            </div>
          )}
          {none?.challengeId === challenge.id && (
            <p role="status" className={`mt-3 ${body}`}>
              {none.needsRoom ? (
                <>
                  You are not seated where {none.label} is judged.{" "}
                  {onPickRoom && (
                    <button
                      type="button"
                      className={`${textLink} min-h-11`}
                      onClick={onPickRoom}
                    >
                      Pick your room or table
                    </button>
                  )}
                </>
              ) : none.allSkipped ? (
                "Everything your queue offers right now is skipped. Try again in a few minutes."
              ) : (
                `Nothing left to grade in ${none.label}.`
              )}
            </p>
          )}
          {findError && (
            <p role="alert" className={`mt-3 ${body}`}>
              {findError}
            </p>
          )}
          <details className="mt-1">
            <summary
              className={`${textLink} min-h-11 cursor-pointer list-none [&::-webkit-details-marker]:hidden`}
            >
              How grading works
            </summary>
            <div className={`mt-1 space-y-2 ${deskMeta}`}>
              <p>
                Each project is graded once per challenge, by one judge. Grade
                next project takes the next open one in your queue.
              </p>
              {data.roomFilter === "untimed" && (
                <p>
                  {challenge.label} has no presentation times, so every project
                  is listed, open ones first in your own queue order.
                </p>
              )}
              <p>
                Skip moves on if a team is away from its table. Your answers
                save as you go.
              </p>
            </div>
          </details>
        </div>
      )}

      <div className="space-y-3">
        {context.challenges.length > 1 && (
          <div>
            <label htmlFor="desk-challenge" className={fieldLabel}>
              Challenge
            </label>
            <select
              id="desk-challenge"
              className={`${input} min-h-11`}
              value={filters.challengeId ?? challenge?.id ?? ""}
              onChange={(e) =>
                onFilters({ ...filters, challengeId: e.target.value || null })
              }
            >
              {!challenge && <option value="">Loading…</option>}
              {roots.map((root) => {
                const children = below(root.id);
                if (children.length === 0) {
                  return (
                    <option key={root.id} value={root.id}>
                      {root.label}
                    </option>
                  );
                }
                return (
                  <optgroup key={root.id} label={root.label}>
                    <option value={root.id}>All of {root.label}</option>
                    {children.map((child) => (
                      <option key={child.id} value={child.id}>
                        {child.label}
                      </option>
                    ))}
                  </optgroup>
                );
              })}
            </select>
          </div>
        )}

        <div>
          <label htmlFor="desk-search" className="sr-only">
            Search projects
          </label>
          <input
            id="desk-search"
            type="search"
            className={`${input} min-h-11`}
            placeholder="Search by project name"
            maxLength={100}
            value={filters.search}
            onChange={(e) => onFilters({ ...filters, search: e.target.value })}
          />
        </div>

        <div className="flex flex-wrap gap-x-6">
          <label className="flex min-h-11 cursor-pointer items-center gap-2.5 text-[15px] text-[var(--text-muted)]">
            <input
              type="checkbox"
              className="h-5 min-h-0! w-5 min-w-0! shrink-0 cursor-pointer accent-[var(--accent)]"
              checked={filters.hideJudged}
              onChange={(e) =>
                onFilters({ ...filters, hideJudged: e.target.checked })
              }
            />
            Hide projects I judged
          </label>
          <label className="flex min-h-11 cursor-pointer items-center gap-2.5 text-[15px] text-[var(--text-muted)]">
            <input
              type="checkbox"
              className="h-5 min-h-0! w-5 min-w-0! shrink-0 cursor-pointer accent-[var(--accent)]"
              checked={filters.inMyRoomOnly}
              onChange={(e) =>
                onFilters({ ...filters, inMyRoomOnly: e.target.checked })
              }
            />
            {context.room
              ? `Only my ${context.room.kind}'s presentations`
              : "Only presentations where I sit"}
          </label>
        </div>

        {data && challenge && (
          <RoomFilterNote
            filter={data.roomFilter}
            challengeLabel={challenge.label}
            roomName={context.room?.name ?? null}
            roomKind={context.room?.kind ?? "room"}
            onPickRoom={onPickRoom}
          />
        )}
      </div>

      {list.isPending ? (
        <p role="status" className={`mt-8 ${deskMeta}`}>
          Loading projects…
        </p>
      ) : list.error && !data ? (
        <div role="alert" className="mt-8">
          <p className={body}>
            {(list.error ? errorText(list.error) : "") ||
              "Projects did not load."}
          </p>
          <button
            type="button"
            className={`${btnSecondary} mt-3 min-h-11`}
            onClick={() => void list.refetch()}
          >
            Try again
          </button>
        </div>
      ) : data && challenge ? (
        <>
          {rest.length > 0 ? (
            <section
              className="mt-8"
              aria-label={`Projects in ${challenge.label}`}
            >
              <h2 className={deskLabel}>
                {mixed ? (
                  `${rest.length - judged - taken} ${next ? "more " : ""}to judge${judged > 0 ? ` · ${judged} judged` : ""}${taken > 0 ? ` · ${taken} with other judges` : ""}`
                ) : (
                  <>
                    {rest.length} {next ? "more " : ""}
                    {rest.length === 1 ? "project" : "projects"}
                    {filters.hideJudged ? " to judge" : ""}
                  </>
                )}
              </h2>
              <ul className="mt-3 border-t border-[var(--border-subtle)]">
                {rest.map((project) => {
                  const state = progress(project, now);
                  return (
                    <li
                      key={project.id}
                      className="border-b border-[var(--border-subtle)]"
                    >
                      <button
                        type="button"
                        onClick={() => onOpen(project.id, challenge.id)}
                        className="flex min-h-11 w-full items-center gap-4 py-4 text-left transition-colors hover:bg-[var(--bg-secondary)]"
                      >
                        <span className="min-w-0 flex-1">
                          <span
                            className={`line-clamp-2 break-words ${itemTitle}`}
                          >
                            {project.title}
                          </span>
                          <span className="mt-1 flex flex-wrap items-center gap-x-3 gap-y-1">
                            <span className={deskMeta}>
                              {where(project, data.roomFilter !== "applied")}
                            </span>
                            {project.assignedToYou && (
                              <span className={deskStatus("accent")}>
                                Assigned to you
                              </span>
                            )}
                            <span className={deskStatus(state.tone)}>
                              {state.text}
                            </span>
                            {project.flagged && (
                              <span
                                className={deskStatus("warning")}
                                title="Organizers flagged this team for a check-in rule."
                              >
                                Flagged
                              </span>
                            )}
                          </span>
                        </span>
                        <ChevronRight
                          className="h-4 w-4 shrink-0 text-[var(--text-subtle)]"
                          strokeWidth={ICON_STROKE}
                          aria-hidden="true"
                        />
                      </button>
                    </li>
                  );
                })}
              </ul>
            </section>
          ) : (
            empty && !emptyFirst && <div className="mt-8">{empty}</div>
          )}
        </>
      ) : null}
    </div>
  );
}

function RoomFilterNote({
  filter,
  challengeLabel,
  roomName,
  roomKind,
  onPickRoom,
}: {
  filter: string;
  challengeLabel: string;
  roomName: string | null;
  roomKind: StationKind;
  onPickRoom?: () => void;
}) {
  if (filter === "off") return null;
  if (filter === "applied") {
    return (
      <p className={deskMeta}>
        Showing presentations {inOrAt(roomKind)}{" "}
        {roomName ?? `your ${roomKind}`}.
      </p>
    );
  }
  if (filter === "untimed") {
    return (
      <p className={deskMeta}>
        {challengeLabel} has no presentation times, so every project is listed.
      </p>
    );
  }
  return (
    <p className={deskMeta}>
      You are not seated where {challengeLabel} is judged, so every project is
      listed.{" "}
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
  );
}

function EmptyQueue({
  search,
  hideJudged,
  roomOnly,
  roomKind,
  challengeLabel,
  judgedCount,
  onShowSubmitted,
  onShowAll,
}: {
  search: string;
  hideJudged: boolean;
  roomOnly: boolean;
  roomKind: StationKind;
  challengeLabel: string;
  judgedCount: number;
  onShowSubmitted: () => void;
  onShowAll: () => void;
}) {
  if (search) {
    return (
      <p className={body}>
        No project in {challengeLabel} matches &ldquo;{search}&rdquo;. Check the
        spelling, or clear the search.
      </p>
    );
  }
  if (hideJudged && judgedCount > 0) {
    return (
      <div>
        <p className={`text-balance ${itemTitle}`}>
          You&rsquo;ve judged every presentation here
        </p>
        <p className={`mt-1 ${body}`}>
          {judgedCount} {judgedCount === 1 ? "evaluation" : "evaluations"}{" "}
          submitted for {challengeLabel}. Organizers post what comes next as
          announcements at the top of this page.
        </p>
        <button
          type="button"
          className={`${textLink} mt-2 min-h-11`}
          onClick={onShowSubmitted}
        >
          See what you submitted
        </button>
      </div>
    );
  }
  if (roomOnly) {
    return (
      <div>
        <p className={body}>
          Nothing in {challengeLabel} presents {inOrAt(roomKind)} your{" "}
          {roomKind}.
        </p>
        <button
          type="button"
          className={`${textLink} mt-2 min-h-11`}
          onClick={onShowAll}
        >
          Show every project
        </button>
      </div>
    );
  }
  return (
    <p className={body}>
      No projects are entered in {challengeLabel} yet. Organizers add them
      before judging starts; this list refreshes on its own.
    </p>
  );
}
