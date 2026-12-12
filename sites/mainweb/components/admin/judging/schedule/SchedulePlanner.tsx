"use client";

import { useState } from "react";
import type { FormEvent } from "react";
import { skipToken, useQueryClient } from "@tanstack/react-query";
import { READ_ONLY_TITLE, useReadOnly } from "@/lib/use-portal-context";
import {
  body,
  btnPrimary,
  btnSecondary,
  fieldHint,
  fieldLabel,
  input,
  itemTitle,
  label,
  meta,
  sectionRule,
  sectionTitle,
  status,
  textLink,
} from "@query/ui/classes";
import { localTimeZone } from "@/components/admin/hackathons/constants";
import {
  ErrorLine,
  plural,
  stationCount,
} from "@/components/admin/judging/shared";
import {
  clock,
  fieldsFromTiming,
  isBackup,
  sameTiming,
  stationWord,
  timingFromFields,
  timingInit,
  windowLabel,
} from "./format";
import type {
  BackupPreview,
  PlanPreview,
  ScheduleBoard,
  Timing,
  TimingFields,
} from "./format";
import { CpsatPanel, judgesLine } from "./CpsatPanel";
import { PlanAdvice } from "./PlanAdvice";
import { RoomBoard } from "./RoomBoard";
import type { BoardRoom } from "./RoomBoard";
import {
  useQuery,
  useMutation,
  createQueryOptions,
  createConnectQueryKey,
  useTransport,
} from "@connectrpc/connect-query";
import { JudgingScheduleService } from "@query/contract/gen/query/v1/judging_schedule_pb";
import { JudgingAdminService } from "@query/contract/gen/query/v1/judging_admin_pb";
import { errorText } from "@/lib/rpc/errors";
import { Code } from "@connectrpc/connect";
import type { ConnectError } from "@connectrpc/connect";
import { toDate } from "@/lib/rpc/time";

const minuteFields = {
  setupMinutes: { label: "Setup", min: 0, max: 120 },
  judgingMinutes: { label: "Judging", min: 1, max: 240 },
  teardownMinutes: { label: "Teardown", min: 0, max: 120 },
  sameBuildingBreakMinutes: { label: "Same building", min: 0, max: 720 },
  crossBuildingBreakMinutes: { label: "Changing buildings", min: 0, max: 720 },
} as const;

type MinuteField = keyof typeof minuteFields;

/**
 * Before a schedule exists: the timing form, what the solver makes of it
 * (CP-SAT steps in when the built-in solver finds none), and saving that
 * exact preview, or one CP-SAT found when the organiser asks for a longer
 * search. Preview only ever runs the built-in solver; when it misses and the
 * server can run CP-SAT, the same click goes on to run it as a separate
 * request, so the backup is a mutation that bug testers cannot start.
 */
export function SchedulePlanner({
  hackathonId,
  rooms,
  initial,
}: {
  hackathonId: string;
  rooms: ScheduleBoard["rooms"];
  initial: TimingFields;
}) {
  const queryClient = useQueryClient();
  const transport = useTransport();
  const readOnly = useReadOnly();
  const [fields, setFields] = useState(initial);
  const [submitted, setSubmitted] = useState<Required<Timing> | null>(null);
  // The candidate the organiser said yes to, so a new preview needs a new yes.
  const [acknowledgedKey, setAcknowledgedKey] = useState<string | null>(null);

  // Each call runs the solver for up to a few seconds, so it runs when the
  // organiser presses Preview (build below) and never by itself: this only
  // reads what that fetched.
  const preview = useQuery(
    JudgingScheduleService.method.preview,
    submitted ? { hackathonId, timing: timingInit(submitted) } : skipToken,
    { enabled: false, retry: false },
  );
  // CP-SAT as the backup, for a timing the built-in solver missed.
  const backup = useMutation(JudgingScheduleService.method.solveCpsat);

  // A window sized to what is entered, to start from. Asked once; the
  // organiser's own edits are never overwritten by it.
  const suggestion = useQuery(
    JudgingScheduleService.method.suggestTiming,
    { hackathonId },
    { retry: false, staleTime: Infinity, refetchOnWindowFocus: false },
  );
  const advised = suggestion.data?.value;
  const suggested = advised?.timing ? fieldsFromTiming(advised.timing) : null;
  // Fills an empty window once, when the suggestion first arrives.
  const [prefilled, setPrefilled] = useState(false);
  if (suggested && !prefilled) {
    setPrefilled(true);
    if (!fields.windowStart && !fields.windowEnd) {
      setFields({
        ...fields,
        windowStart: suggested.windowStart,
        windowEnd: suggested.windowEnd,
      });
    }
  }

  // One click: the built-in solver, then CP-SAT when that found no schedule
  // and the server can run it. A bug tester gets the miss and nothing more,
  // since the server would refuse the backup anyway.
  async function build(timing: Required<Timing>) {
    save.reset();
    saveBackup.reset();
    backup.reset();
    setSubmitted(timing);
    // A failure is on `preview.error`.
    const first = await queryClient
      .fetchQuery({
        ...createQueryOptions(
          JudgingScheduleService.method.preview,
          { hackathonId, timing: timingInit(timing) },
          { transport },
        ),
        ...{ staleTime: 0 },
      })
      .catch(() => null);
    if (first && !first.ok && first.backupPossible && !readOnly) {
      backup.mutate({ hackathonId, timing: timingInit(timing) });
    }
  }

  // New rooms or tables change what the solver can do: solve again.
  async function onRoomsChanged() {
    await Promise.all([
      queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: JudgingAdminService,
          cardinality: undefined,
        }),
      }),
      queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: JudgingScheduleService.method.get,
          input: { hackathonId },
          cardinality: undefined,
        }),
      }),
    ]);
    if (submitted) void build(submitted);
  }

  const saved = {
    onSuccess: async () => {
      void queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: JudgingAdminService,
          cardinality: undefined,
        }),
      });
      await queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: JudgingScheduleService.method.get,
          input: { hackathonId },
          cardinality: undefined,
        }),
      });
    },
    onError: (error: ConnectError) => {
      // Another organiser saved one first; the board replaces this form.
      if (error.code === Code.AlreadyExists) {
        void queryClient.invalidateQueries({
          queryKey: createConnectQueryKey({
            schema: JudgingScheduleService.method.get,
            input: { hackathonId },
            cardinality: undefined,
          }),
        });
      }
    },
  };
  // The built-in solver's schedule is solved again on save; CP-SAT's cannot
  // be, so what it printed goes back for the server to check and write.
  const save = useMutation(JudgingScheduleService.method.save, saved);
  const saveBackup = useMutation(
    JudgingScheduleService.method.saveCpsat,
    saved,
  );

  const set = (name: keyof TimingFields, value: string) =>
    setFields((current) => ({ ...current, [name]: value }));

  function onSubmit(e: FormEvent) {
    e.preventDefault();
    void build(timingFromFields(fields));
  }

  const slot =
    Number(fields.setupMinutes) +
    Number(fields.judgingMinutes) +
    Number(fields.teardownMinutes);
  const scheduledRooms = rooms.filter((r) => r.scheduled);
  const scheduledTables = scheduledRooms.filter((r) => r.kind === "table").length;
  const station = stationWord(scheduledRooms.length, scheduledTables);
  // What the organiser is looking at: CP-SAT's schedule once it has built
  // one, the built-in solver's answer before.
  const built = backup.data ?? preview.data;
  const solving = preview.isFetching || backup.isPending;
  const result = solving ? undefined : built;
  const stale = !!submitted && !sameTiming(timingFromFields(fields), submitted);
  const acknowledged =
    !!result?.candidateKey && acknowledgedKey === result.candidateKey;
  const saving = save.isPending || saveBackup.isPending;
  const saveError = save.error ?? saveBackup.error;

  const minuteInput = (name: MinuteField) => (
    <div key={name}>
      <label htmlFor={`schedule-${name}`} className={fieldLabel}>
        {minuteFields[name].label}
      </label>
      <input
        id={`schedule-${name}`}
        type="number"
        inputMode="numeric"
        required
        min={minuteFields[name].min}
        max={minuteFields[name].max}
        step={1}
        value={fields[name]}
        onChange={(e) => set(name, e.target.value)}
        className={`${input} tabular-nums`}
      />
    </div>
  );

  return (
    <div className="space-y-10">
      <section>
        <h2 className={sectionTitle}>Schedule</h2>
        <p className={`mt-2 max-w-2xl ${body}`}>
          Set the judging window and the length of one presentation, then
          preview. Sponsor challenges finish first, then everything finishes as
          early as it can, and each team gets a break between its presentations.
        </p>
      </section>

      <form onSubmit={onSubmit} className="max-w-3xl space-y-6">
        <div>
          <div className="grid gap-4 sm:grid-cols-2">
            <div>
              <label htmlFor="schedule-window-start" className={fieldLabel}>
                Window opens
              </label>
              <input
                id="schedule-window-start"
                type="datetime-local"
                step={60}
                required
                value={fields.windowStart}
                onChange={(e) => set("windowStart", e.target.value)}
                className={input}
              />
            </div>
            <div>
              <label htmlFor="schedule-window-end" className={fieldLabel}>
                Window closes
              </label>
              <input
                id="schedule-window-end"
                type="datetime-local"
                step={60}
                required
                value={fields.windowEnd}
                onChange={(e) => set("windowEnd", e.target.value)}
                className={input}
              />
            </div>
          </div>
          <p className={fieldHint}>Times are in {localTimeZone()}.</p>
          {advised?.basis && suggested && (
            <p className={fieldHint}>
              Suggested from {plural(advised.basis.projects, "project")},{" "}
              {advised.basis.rooms}{" "}
              {stationWord(
                scheduledRooms.length,
                scheduledTables,
                advised.basis.rooms !== 1,
              )}{" "}
              and {plural(advised.basis.memberJudges, "judge")}
              {advised.spareMinutes > 0
                ? `, with about ${advised.spareMinutes} min spare.`
                : "."}{" "}
              {JSON.stringify(suggested) !== JSON.stringify(fields) && (
                <button
                  type="button"
                  onClick={() => setFields(suggested)}
                  className={textLink}
                >
                  Use suggestion
                </button>
              )}
            </p>
          )}
        </div>

        <fieldset>
          <legend className={`${label} mb-3`}>
            One presentation, in minutes
          </legend>
          <div className="grid grid-cols-3 gap-4">
            {minuteInput("setupMinutes")}
            {minuteInput("judgingMinutes")}
            {minuteInput("teardownMinutes")}
          </div>
          {slot > 0 && (
            <p className={fieldHint}>
              Each {station} takes a project every {slot} minutes.
            </p>
          )}
        </fieldset>

        <fieldset>
          <legend className={`${label} mb-3`}>
            Break between one team&apos;s presentations, in minutes
          </legend>
          <div className="grid grid-cols-2 gap-4">
            {minuteInput("sameBuildingBreakMinutes")}
            {minuteInput("crossBuildingBreakMinutes")}
          </div>
        </fieldset>

        {scheduledRooms.length === 0 && (
          <p className={`${meta} text-[var(--warning)]`}>
            No room or table takes appointments yet. Give each scheduled
            challenge a room or table in a building, then preview.
          </p>
        )}

        <button
          type="submit"
          disabled={solving}
          className={result?.ok && !stale ? btnSecondary : btnPrimary}
        >
          {solving ? "Solving…" : "Preview"}
        </button>
      </form>

      {submitted && (
        <section className={`${sectionRule} space-y-8`} aria-live="polite">
          {preview.isFetching ? (
            <p className={body} role="status">
              Solving the schedule. A large edition takes a few seconds.
            </p>
          ) : backup.isPending ? (
            <p className={body} role="status">
              The built-in solver found no schedule for this timing, so the
              backup solver, CP-SAT, is searching. A large edition takes a
              minute or two.
            </p>
          ) : preview.error ? (
            <ErrorLine>
              {(preview.error ? errorText(preview.error) : "") ||
                "Could not preview this timing."}
            </ErrorLine>
          ) : !result ? null : !result.ok ? (
            <div className="space-y-4">
              <div>
                <h3 className={itemTitle}>No schedule fits this timing</h3>
                <p className={`mt-1 ${meta}`}>
                  {plural(result.presentations, "presentation")} from{" "}
                  {plural(result.projects, "project")} across{" "}
                  {stationCount(result.rooms, result.tables)},{" "}
                  {plural(result.slots, "slot")} each.
                </p>
              </div>
              <ul className="max-w-3xl border-t border-[var(--border-subtle)]">
                {result.diagnostics.map((sentence) => (
                  <li
                    key={sentence}
                    className={`border-b border-[var(--border-subtle)] py-3 ${body}`}
                  >
                    {sentence}
                  </li>
                ))}
                {backup.error && (
                  <li
                    className={`border-b border-[var(--border-subtle)] py-3 ${body}`}
                  >
                    {backup.error.code === Code.ResourceExhausted
                      ? ""
                      : "The backup solver, CP-SAT, found no schedule either. "}
                    {(backup.error ? errorText(backup.error) : "") ||
                      "It could not run."}
                  </li>
                )}
              </ul>
              <PlanAdvice
                hackathonId={hackathonId}
                advice={result.advice}
                onChanged={onRoomsChanged}
              />
            </div>
          ) : (
            <>
              {isBackup(result) && <BackupNote result={result} />}

              <PreviewFigures result={result} timing={submitted} />

              <PlanAdvice
                hackathonId={hackathonId}
                advice={result.advice}
                onChanged={onRoomsChanged}
              />

              {result.relaxed && (
                <ReducedBreaks
                  result={result}
                  timing={submitted}
                  acknowledged={acknowledged}
                  onAcknowledge={(yes) =>
                    setAcknowledgedKey(
                      yes ? (result.candidateKey ?? null) : null,
                    )
                  }
                />
              )}

              <div className="space-y-3">
                {stale && (
                  <p className={`${meta} text-[var(--warning)]`}>
                    The timing changed since this preview. Preview again before
                    saving.
                  </p>
                )}
                <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
                  <button
                    type="button"
                    onClick={() => {
                      const booking = {
                        hackathonId,
                        timing: timingInit(submitted),
                        candidateKey: result.candidateKey,
                        acknowledgeReducedBreaks: acknowledged,
                      };
                      if (isBackup(result)) {
                        saveBackup.mutate({
                          ...booking,
                          solution: result.solution,
                        });
                      } else {
                        save.mutate(booking);
                      }
                    }}
                    disabled={
                      readOnly ||
                      saving ||
                      stale ||
                      (result.relaxed && !acknowledged)
                    }
                    title={readOnly ? READ_ONLY_TITLE : undefined}
                    className={stale ? btnSecondary : btnPrimary}
                  >
                    {saving ? "Saving…" : "Save schedule"}
                  </button>
                  <p className={meta}>
                    Books every appointment below. Until the first result is in
                    you can drop it and start over.
                  </p>
                </div>
                {saveError && (
                  <ErrorLine>
                    {(saveError ? errorText(saveError) : "") ||
                      "Could not save the schedule."}
                  </ErrorLine>
                )}
              </div>

              <PreviewTimetable
                rooms={rooms}
                result={result}
                windowStart={submitted.windowStart}
              />
            </>
          )}
        </section>
      )}

      {/* Keyed by the timing so a new one starts CP-SAT over. A refetch of
          the same timing keeps its result: the server checks it again on
          save. */}
      {submitted && preview.data && !backup.isPending && (
        <CpsatPanel
          key={JSON.stringify(submitted)}
          hackathonId={hackathonId}
          rooms={rooms}
          timing={submitted}
          found={!!built?.ok}
          backup={built?.ok === true && built.solver === "cp-sat"}
          stale={stale}
        />
      )}
    </div>
  );
}

/** Says CP-SAT built this schedule because the built-in solver found none. */
export function BackupNote({
  result,
}: {
  result: BackupPreview;
}) {
  const optimal = result.solverStatus === "optimal";
  return (
    <div className="max-w-3xl space-y-1">
      <p className={meta}>
        <span className={status("neutral")}>Built with the backup solver</span>{" "}
        The built-in solver could not build a schedule for this timing, so
        CP-SAT built this one.{" "}
        {optimal
          ? "It proved no schedule does better."
          : "It was the best found in the time limit."}
      </p>
      <p className={meta}>{judgesLine(result.judging)}</p>
    </div>
  );
}

/** Headline numbers an organiser judges a preview by. */
export function PreviewFigures({
  result,
  timing,
}: {
  result: PlanPreview;
  timing: Required<Timing>;
}) {
  const { summary } = result;
  const allDoneAt = summary?.allDoneAt && toDate(summary.allDoneAt);
  const sponsorsDoneAt =
    summary?.sponsorsDoneAt && toDate(summary.sponsorsDoneAt);
  const spareMinutes = allDoneAt
    ? Math.round((timing.windowEnd.getTime() - allDoneAt.getTime()) / 60_000)
    : null;

  const stations = stationWord(result.rooms, result.tables, true);
  const figures = [
    {
      term: "Sponsor challenges done",
      value: sponsorsDoneAt ? clock(sponsorsDoneAt) : "None",
      note: !sponsorsDoneAt
        ? "No sponsor challenge is scheduled"
        : summary?.sponsorRoomIdleMinutes === 0
          ? `Their ${stations} run back to back`
          : `Their ${stations} sit idle ${summary?.sponsorRoomIdleMinutes} min in all`,
    },
    {
      term: "Everything done",
      value: allDoneAt ? clock(allDoneAt) : "None",
      note:
        spareMinutes === null
          ? ""
          : spareMinutes === 0
            ? "Uses the whole window"
            : `${spareMinutes} min before the window closes`,
    },
    {
      term: "Building changes",
      value: String(summary?.buildingChanges ?? 0),
      note: "Times a team walks to another building",
    },
    {
      term: stations.charAt(0).toUpperCase() + stations.slice(1),
      value: String(result.rooms),
      note:
        result.roomsLeftOut > 0
          ? `${result.roomsLeftOut} more left out: too few judges to staff them at once`
          : `${plural(result.slots, "slot")} of ${result.slotMinutes} min each`,
    },
  ];

  return (
    <div className="space-y-6">
      <div>
        <h3 className={itemTitle}>
          {plural(result.presentations, "presentation")} from{" "}
          {plural(result.projects, "project")}
        </h3>
        <p className={`mt-1 ${meta}`}>
          {windowLabel(timing.windowStart, timing.windowEnd)}
        </p>
      </div>
      <dl className="grid grid-cols-2 gap-x-6 gap-y-5 sm:grid-cols-4">
        {figures.map((f) => (
          <div key={f.term} className="min-w-0">
            <dt className={label}>{f.term}</dt>
            <dd className="mt-1 font-[family-name:var(--font-display)] text-[26px] font-semibold leading-none tabular-nums text-[var(--text-primary)]">
              {f.value}
            </dd>
            {f.note && <dd className={`mt-1.5 ${meta}`}>{f.note}</dd>}
          </div>
        ))}
      </dl>
    </div>
  );
}

/**
 * The building changes a relaxed schedule gives only the same-building
 * break, and the yes that saving it needs.
 */
export function ReducedBreaks({
  result,
  timing,
  acknowledged,
  onAcknowledge,
}: {
  result: PlanPreview;
  timing: Required<Timing>;
  acknowledged: boolean;
  onAcknowledge: (yes: boolean) => void;
}) {
  return (
    <div className="max-w-3xl space-y-3 border-l-2 border-[var(--warning)] pl-4">
      <p className="text-[15px] leading-relaxed text-[var(--text-primary)]">
        No schedule in this window gives every team the full{" "}
        {timing.crossBuildingBreakMinutes} minutes to change buildings, so{" "}
        {plural(
          result.reducedBreaks.length,
          "building change gets",
          "building changes get",
        )}{" "}
        the {timing.sameBuildingBreakMinutes}-minute break instead.
      </p>
      <ul className={`space-y-1 ${meta}`}>
        {result.reducedBreaks.slice(0, 8).map((r, i) => (
          <li key={`${r.entryId}:${i}`} className="truncate">
            {r.entryTitle}: {r.fromRoomName} to {r.toRoomName}, {r.breakMinutes}{" "}
            min
          </li>
        ))}
        {result.reducedBreaks.length > 8 && (
          <li>and {result.reducedBreaks.length - 8} more</li>
        )}
      </ul>
      <label className="flex min-h-11 cursor-pointer items-center gap-3 text-[15px] text-[var(--text-primary)]">
        <input
          type="checkbox"
          checked={acknowledged}
          onChange={(e) => onAcknowledge(e.target.checked)}
          className="h-4 w-4 accent-[var(--accent)]"
        />
        Save with these shorter breaks
      </label>
    </div>
  );
}

/** A preview's appointments, room by room. */
export function PreviewTimetable({
  rooms,
  result,
  windowStart,
}: {
  rooms: ScheduleBoard["rooms"];
  result: PlanPreview;
  windowStart: Date;
}) {
  return (
    <div className="space-y-4">
      <h3 className={label}>
        Timetable by {stationWord(result.rooms, result.tables)}
      </h3>
      <RoomBoard
        rooms={previewRooms(rooms, result)}
        rows={result.appointments.map((a) => ({
          ...a,
          key: `${a.entryId}:${a.challengeId}`,
        }))}
        windowStart={windowStart}
        hideEmpty
      />
    </div>
  );
}

/** Scheduled rooms in console order, then any the preview used that the room list lacks. */
function previewRooms(
  rooms: ScheduleBoard["rooms"],
  result: PlanPreview,
): BoardRoom[] {
  const ordered: BoardRoom[] = rooms
    .filter((r) => r.scheduled)
    .map((r) => ({
      id: r.id,
      name: r.name,
      buildingName: r.buildingName,
      challengeLabel: r.challengeLabel,
    }));
  const known = new Set(ordered.map((r) => r.id));
  for (const a of result.appointments) {
    if (known.has(a.roomId)) continue;
    known.add(a.roomId);
    ordered.push({
      id: a.roomId,
      name: a.roomName,
      buildingName: a.buildingName,
      challengeLabel: a.challengeLabel,
    });
  }
  return ordered;
}
