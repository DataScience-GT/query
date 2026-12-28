"use client";

import type { DateLike } from "@/lib/rpc/time";
import { useCallback, useEffect, useRef, useState } from "react";
import { errorText } from "@/lib/rpc/errors";
import { toDate } from "@/lib/rpc/time";
import { Code, ConnectError } from "@connectrpc/connect";
import {
  callUnaryMethod,
  createConnectQueryKey,
  useMutation,
  useQuery,
  useTransport,
} from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { ExternalLink, Eye, EyeOff } from "lucide-react";

import { JudgingDeskService } from "@query/contract/gen/query/v1/judging_desk_pb";
import { Alert } from "@query/ui/Alert";
import {
  body,
  btnPrimary,
  btnSecondary,
  input,
  itemTitle,
  sectionRule,
  sectionTitle,
  textLink,
} from "@query/ui/classes";
import { confirmDialog } from "@query/ui/ConfirmDialog";

import type { Answer } from "./answers";
import type { ProjectSheet } from "./desk";
import type { SaveStatus } from "./use-draft-autosave";
import { missingItems, onRubric, storedForm } from "./answers";
import { BackButton } from "./BackButton";
import {
  clockTime,
  countdown,
  countdownTone,
  deskMeta,
  deskStatus,
  epochMs,
  formatScore,
  ICON_STROKE,
  isProjectSheet,
  linkHost,
  roomPlace,
  startsIn,
  toneText,
} from "./desk";
import { clearMirror, mirrorKey, readMirror } from "./draft-mirror";
import { ShortlistButton } from "./ShortlistButton";
import { isFinal, useDraftAutosave } from "./use-draft-autosave";
import { useScreenWake } from "./use-screen-wake";
import { useServerNow } from "./use-server-now";

const MAX_RESPONSE = 2000;
// The server takes a save until 15 seconds after the deadline; stop short of it.
const LAST_SAVE_MS = 13_000;

/** One project, opened for evaluation. */
export function EvaluationSheet({
  hackathonId,
  judgeId,
  entryId,
  challengeId,
  skipped,
  onClose,
  onGraded,
  onPickRoom,
  canShortlist = false,
}: {
  hackathonId: string;
  /** Keys the copy of the answers kept on this device. */
  judgeId: string | null;
  entryId: string;
  challengeId: string | undefined;
  /** Projects the judge turned down, so the queue's window has moved past them. */
  skipped: string[];
  onClose: () => void;
  /** The judge submitted their first evaluation of this project. */
  onGraded?: () => void;
  /** Members only: leaves the project for the room picker. */
  onPickRoom?: () => void;
  /** Members, while judging is open: shows the Shortlist button. */
  canShortlist?: boolean;
}) {
  const [reloads, setReloads] = useState(0);
  const sheet = useQuery(
    JudgingDeskService.method.project,
    { hackathonId, entryId, challengeId },
    { refetchInterval: 15_000 },
  );
  const now = useServerNow(sheet.data?.serverNow, sheet.dataUpdatedAt);
  const queryClient = useQueryClient();

  // Opening an open project to grade it takes it: the hold starts now, not at
  // the first save, so another judge is not sent to the same table. One call
  // for each time it is opened. Another judge getting there first shows as the
  // sheet's usual refusal; any other refusal is kept to say so here.
  const { refetch } = sheet;
  const data =
    sheet.data && isProjectSheet(sheet.data) ? sheet.data : undefined;
  const openKey =
    data && data.grading === "open" && data.access.canEdit && !data.evaluation
      ? `${data.entry.id}:${data.challenge.id}`
      : null;
  const challengeToStart = data?.challenge.id;
  const started = useRef<string | null>(null);
  const [refused, setRefused] = useState<{
    entryId: string;
    message: string;
  } | null>(null);

  // The hold taken on opening is given back when the judge leaves the project
  // with nothing saved (back, close, another project), so an accidental open
  // does not keep a presentation from the judge it was assigned to, or a
  // project from the others, for the length of the hold. Once. The server only
  // deletes a draft still at revision 0, so a late call cannot lose answers,
  // and a failure is not worth telling the judge: the hold lapses by itself.
  const viewing = useRef<string | null>(null);
  const holding = useRef<{
    entryId: string;
    challengeId: string | undefined;
  } | null>(null);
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
  // Answers reached the server, so there is nothing to give back.
  const markSaved = useCallback(() => {
    holding.current = null;
  }, []);
  useEffect(() => {
    viewing.current = entryId;
    return () => {
      viewing.current = null;
      const held = holding.current;
      holding.current = null;
      if (held) release({ hackathonId, ...held });
    };
  }, [entryId, hackathonId, release]);

  const {
    mutate: startGrading,
    error: startError,
    isPending: opening,
    variables: startVariables,
  } = useMutation(
    JudgingDeskService.method.startGrading,
    {
      onSuccess: (result, variables) => {
        void queryClient.invalidateQueries({
          queryKey: createConnectQueryKey({
            schema: JudgingDeskService.method.projects,
            input: { hackathonId },
            cardinality: undefined,
          }),
        });
        // Held with nothing saved. The judge may have left before this
        // answered, and then there is no one to give it back later.
        if (!result.held || result.revision > 0 || !variables.entryId) return;
        const held = {
          entryId: variables.entryId,
          challengeId: variables.challengeId,
        };
        if (viewing.current === variables.entryId) holding.current = held;
        else release({ hackathonId, ...held });
      },
      onError: (error, variables) => {
        if (error.code === Code.AlreadyExists) {
          void refetch();
        } else if (isFinal(error)) {
          setRefused({
            entryId: variables.entryId ?? entryId,
            message:
              errorText(error) ||
              "This project did not open for you.",
          });
        }
      },
    },
  );
  useEffect(() => {
    if (!openKey || started.current === openKey) return;
    started.current = openKey;
    startGrading({
      hackathonId,
      entryId,
      challengeId: challengeToStart,
      // Opening a skipped project takes the skip back.
      skip: skipped.filter((id) => id !== entryId),
    });
  }, [openKey, hackathonId, entryId, challengeToStart, skipped, startGrading]);

  // A dropped connection or a server fault is not a refusal: the form stays
  // open and the judge can ask again.
  const unopened =
    !!openKey &&
    !!startError &&
    !isFinal(startError) &&
    startVariables?.entryId === entryId &&
    startVariables.challengeId === challengeToStart;

  // The project list may have been scrolled far down; the project starts at
  // its title.
  useEffect(() => {
    window.scrollTo(0, 0);
  }, [entryId]);

  if (sheet.isPending) {
    return (
      <>
        <BackButton onClose={onClose} />
        <p role="status" className={`mt-8 ${deskMeta}`}>
          Opening the project…
        </p>
      </>
    );
  }

  if (!data) {
    return (
      <>
        <BackButton onClose={onClose} />
        <div role="alert" className="mt-8">
          <p className={body}>
            {(sheet.error ? errorText(sheet.error) : "") ||
              "This project did not open."}
          </p>
          <button
            type="button"
            className={`${btnSecondary} mt-4 min-h-11`}
            onClick={() => void sheet.refetch()}
          >
            Try again
          </button>
        </div>
      </>
    );
  }

  // A new submission (the judge's own, another window's, or the one made for
  // them when time ran out), a deadline starting or ending, or access
  // changing all restart the editor from what the server now holds.
  const version = [
    data.entry.id,
    data.challenge.id,
    data.evaluation?.revision ?? 0,
    epochMs(data.access.deadlineAt) ?? "untimed",
    data.access.canEdit ? "open" : "shut",
    reloads,
  ].join(":");

  return (
    <>
      <BackButton onClose={onClose} />
      <EvaluationForm
        key={version}
        hackathonId={hackathonId}
        judgeId={judgeId}
        data={data}
        now={now}
        skew={
          data.serverNow
            ? toDate(data.serverNow).getTime() - sheet.dataUpdatedAt
            : 0
        }
        refresh={sheet.refetch}
        onReload={() =>
          void sheet.refetch().then(() => setReloads((n) => n + 1))
        }
        onNext={onClose}
        onGraded={onGraded}
        onSaved={markSaved}
        refusal={refused?.entryId === entryId ? refused.message : null}
        opening={opening}
        onRetryOpen={
          unopened
            ? () =>
                startGrading({
                  hackathonId,
                  entryId,
                  challengeId: challengeToStart,
                  skip: skipped.filter((id) => id !== entryId),
                })
            : undefined
        }
        onPickRoom={onPickRoom}
        canShortlist={canShortlist}
      />
    </>
  );
}

function EvaluationForm({
  hackathonId,
  judgeId,
  data,
  now,
  skew,
  refresh,
  onReload,
  onNext,
  onGraded,
  onSaved,
  refusal,
  opening,
  onRetryOpen,
  onPickRoom,
  canShortlist,
}: {
  hackathonId: string;
  judgeId: string | null;
  data: ProjectSheet;
  now: number | null;
  /** How far the server's clock runs ahead of this device's, in ms. */
  skew: number;
  /** Stable: React Query's refetch. */
  refresh: () => Promise<unknown>;
  onReload: () => void;
  /** Back to the queue, where the next project waits. */
  onNext: () => void;
  onGraded?: () => void;
  /** Answers reached the server, so there is nothing to give back. */
  onSaved?: () => void;
  /** Why opening the project for grading was refused, if it was. */
  refusal: string | null;
  /** Opening the project for grading is still under way. */
  opening: boolean;
  /** Set when opening the project did not get through. */
  onRetryOpen?: () => void;
  onPickRoom?: () => void;
  canShortlist: boolean;
}) {
  const transport = useTransport();
  const queryClient = useQueryClient();
  const { entry, challenge, rubric, evaluation, draft, access, presentation } =
    data;
  const ratingItems = rubric.filter((item) => item.kind === "rating");
  const responseItems = rubric.filter((item) => item.kind === "response");

  const serverRatings = onRubric(
    draft?.ratings ?? evaluation?.ratings ?? {},
    ratingItems,
  );
  // Copied to plain answers: the server's messages carry `$typeName`, which would
  // reach the autosave key, the draft mirror and the save request.
  const serverResponses = onRubric(
    Object.fromEntries(
      Object.entries(draft?.responses ?? evaluation?.responses ?? {}).map(
        ([id, { value, isPublic }]) => [id, { value, isPublic }],
      ),
    ),
    responseItems,
  );
  const storageKey = judgeId
    ? mirrorKey(judgeId, entry.id, challenge.id)
    : null;
  // Answers kept on this device after the server last heard of this task: a
  // save that never got through, or a tab that closed first. The device
  // stamps them on its own clock, so the server's time is moved onto it. An
  // evaluation submitted for the judge when time ran out, and not touched
  // since, holds an older save than anything the device kept before then.
  const [restored] = useState(() => {
    const serverAt = epochMs(draft?.updatedAt ?? evaluation?.updatedAt);
    const untouchedAuto =
      !draft &&
      !!evaluation?.autoSubmittedAt &&
      epochMs(evaluation.updatedAt) === epochMs(evaluation.autoSubmittedAt);
    return storageKey && access.canEdit
      ? readMirror(
          storageKey,
          serverAt === undefined || untouchedAuto ? 0 : serverAt - skew,
        )
      : null;
  });
  const [ratings, setRatings] = useState<Record<string, number>>(() =>
    restored ? onRubric(restored.ratings, ratingItems) : serverRatings,
  );
  const [responses, setResponses] = useState<Record<string, Answer>>(() =>
    restored ? onRubric(restored.responses, responseItems) : serverResponses,
  );
  const [showMissing, setShowMissing] = useState(false);
  const [submitError, setSubmitError] = useState<string | null>(null);
  const [readMore, setReadMore] = useState(false);
  // From the tap until the editor reopens on the submitted evaluation, so a
  // second tap cannot send the same revision twice.
  const [sending, setSending] = useState(false);

  const deadlineAt = access.deadlineAt;
  const secondsLeft =
    deadlineAt && now !== null
      ? Math.ceil((toDate(deadlineAt).getTime() - now) / 1000)
      : null;
  // Split so the colon can sit at its natural width between the tabular digits.
  const [minutesLeft, secondsPart] = countdown(secondsLeft ?? 0).split(":");
  const timeUp = secondsLeft !== null && secondsLeft <= 0;
  const opensIn =
    access.opensAt && now !== null
      ? toDate(access.opensAt).getTime() - now
      : null;
  const opensNow = opensIn !== null && opensIn <= 0;

  const writable = access.canEdit && !timeUp && !refusal;
  const editable = writable && !sending;

  const autosave = useDraftAutosave({
    answersKey: JSON.stringify([ratings, responses]),
    enabled: writable,
    onSaved,
    revision: draft?.revision ?? 0,
    serverKey: JSON.stringify([serverRatings, serverResponses]),
    storageKey,
    match: async (keys, signal) => {
      const fresh = await callUnaryMethod(
        transport,
        JudgingDeskService.method.project,
        { hackathonId, entryId: entry.id, challengeId: challenge.id },
        { signal },
      );
      if (!isProjectSheet(fresh) || !fresh.draft) return null;
      const { ratings, responses, revision, updatedAt } = fresh.draft;
      const held = storedForm(rubric, ratings, responses);
      const key = keys.find((sent) => {
        const [ratings, responses] = JSON.parse(sent);
        return storedForm(rubric, ratings, responses) === held;
      });
      return key === undefined
        ? null
        : {
            key,
            revision,
            savedAt: updatedAt ? toDate(updatedAt) : new Date(),
          };
    },
    save: async (revision, signal) => {
      // The server refuses, for good, a first save that beats the opening of a
      // project past the window. Wait: the answers stay on the device.
      onRetryOpen?.();
      if (opening || onRetryOpen) {
        throw new ConnectError("Opening the project.", Code.Unavailable);
      }
      const saved = await callUnaryMethod(
        transport,
        JudgingDeskService.method.saveDraft,
        {
          hackathonId,
          entryId: entry.id,
          challengeId: challenge.id,
          ratings,
          responses,
          revision,
        },
        { signal },
      );
      return {
        revision: saved.revision,
        savedAt: saved.savedAt ? toDate(saved.savedAt) : new Date(),
      };
    },
  });
  const { hold, release, finish } = autosave;
  // Let go here, not in the send's own callback: that one is dropped if the
  // sheet reloads while the submit is out, and the answers still need saving.
  const submit = useMutation(JudgingDeskService.method.submit, {
    onError: () => release(),
  });

  // A phone that locks mid-presentation leaves a countdown nobody can see.
  useScreenWake(deadlineAt !== undefined);

  // When the clock runs out, send what is left while the server still takes it.
  // The server then submits the draft on a read; ask for one rather than wait
  // for the poll.
  useEffect(() => {
    if (!timeUp) return;
    let left = false;
    let timer: ReturnType<typeof setTimeout>;
    void finish(LAST_SAVE_MS).then(() => {
      if (!left) timer = setTimeout(() => void refresh(), 1500);
    });
    return () => {
      left = true;
      clearTimeout(timer);
    };
  }, [timeUp, finish, refresh]);

  // Likewise when the presentation starts.
  useEffect(() => {
    if (opensNow && !access.canEdit) void refresh();
  }, [opensNow, access.canEdit, refresh]);

  const missing = missingItems(rubric, ratings, responses);
  const missingIds = new Set(showMissing ? missing.map((item) => item.id) : []);
  const changed =
    !evaluation ||
    storedForm(rubric, ratings, responses) !==
      storedForm(rubric, evaluation.ratings, evaluation.responses);
  // Not submit.isSuccess: the editor remounts on the new revision, which
  // resets the mutation.
  const submitted = !!evaluation && !changed && !sending;

  async function send() {
    if (missing.length > 0) {
      setShowMissing(true);
      setSubmitError(
        `Still to answer: ${missing.map((item) => item.label).join(", ")}.`,
      );
      return;
    }
    setSubmitError(null);
    setSending(true);
    await hold();
    submit.mutate(
      {
        hackathonId,
        entryId: entry.id,
        challengeId: challenge.id,
        ratings,
        responses,
        expectedRevision: evaluation?.revision ?? 0,
      },
      {
        onSuccess: () => {
          if (storageKey) clearMirror(storageKey);
          void queryClient.invalidateQueries({
            queryKey: createConnectQueryKey({
              schema: JudgingDeskService.method.project,
              input: { hackathonId },
              cardinality: undefined,
            }),
          });
          void queryClient.invalidateQueries({
            queryKey: createConnectQueryKey({
              schema: JudgingDeskService.method.projects,
              input: { hackathonId },
              cardinality: undefined,
            }),
          });
          void queryClient.invalidateQueries({
            queryKey: createConnectQueryKey({
              schema: JudgingDeskService.method.myEvaluations,
              input: { hackathonId },
              cardinality: undefined,
            }),
          });
          void queryClient.invalidateQueries({
            queryKey: createConnectQueryKey({
              schema: JudgingDeskService.method.itinerary,
              input: { hackathonId },
              cardinality: undefined,
            }),
          });
          onSaved?.();
          if (!evaluation) onGraded?.();
        },
        onError: (error) => {
          setSending(false);
          setSubmitError(
            errorText(error) || "Your evaluation did not submit. Try again.",
          );
        },
      },
    );
  }

  const links = [
    ...new Set(
      [entry.submissionUrl, ...entry.demoLinks].filter(
        (href): href is string => !!href,
      ),
    ),
  ];
  const alsoEntered = entry.challenges.filter((c) => c.id !== challenge.id);

  return (
    <>
      <header className="mt-2">
        <p className={`flex flex-wrap gap-x-1.5 ${deskMeta}`}>
          <span>
            {challenge.label}
            {presentation && " ·"}
          </span>
          {presentation && (
            <span className="whitespace-nowrap">
              {clockTime(presentation.startsAt)} ·{" "}
              {roomPlace(presentation.roomName, presentation.buildingName)}
            </span>
          )}
        </p>
        <h1 className={`mt-1 ${sectionTitle} break-words`}>{entry.title}</h1>
        <p className={`mt-2 text-pretty ${body}`}>
          {entry.members.length > 0
            ? entry.members.join(", ")
            : entry.participantCount === 1
              ? "Solo project"
              : `Team of ${entry.participantCount}`}
        </p>
        {alsoEntered.length > 0 && (
          <p className={`mt-1 ${deskMeta}`}>
            Also entered in {alsoEntered.map((c) => c.label).join(", ")}
          </p>
        )}

        {(links.length > 0 || entry.videoUrl) && (
          <ul className="mt-2 flex flex-wrap gap-x-5">
            {links.map((href) => (
              <li key={href}>
                <a
                  href={href}
                  target="_blank"
                  rel="noopener noreferrer"
                  className={`${textLink} min-h-11!`}
                >
                  {linkHost(href)}
                  <ExternalLink
                    className="h-3.5 w-3.5"
                    strokeWidth={ICON_STROKE}
                    aria-hidden="true"
                  />
                </a>
              </li>
            ))}
            {entry.videoUrl && (
              <li>
                <a
                  href={entry.videoUrl}
                  target="_blank"
                  rel="noopener noreferrer"
                  className={`${textLink} min-h-11!`}
                >
                  Demo video
                  <ExternalLink
                    className="h-3.5 w-3.5"
                    strokeWidth={ICON_STROKE}
                    aria-hidden="true"
                  />
                </a>
              </li>
            )}
          </ul>
        )}

        {entry.description && (
          <div className="mt-3">
            <p
              className={`${body} break-words whitespace-pre-line ${readMore ? "" : "line-clamp-4"}`}
            >
              {entry.description}
            </p>
            {entry.description.length > 240 && (
              <button
                type="button"
                className={`${textLink} min-h-11`}
                aria-expanded={readMore}
                onClick={() => setReadMore((open) => !open)}
              >
                {readMore ? "Show less" : "Read the whole description"}
              </button>
            )}
          </div>
        )}
        {entry.technologies.length > 0 && (
          <p className={`mt-2 ${deskMeta}`}>
            Built with {entry.technologies.join(", ")}
          </p>
        )}
      </header>

      <AccessNotice data={data} opensIn={opensIn} onPickRoom={onPickRoom} />

      {refusal && (
        <div role="alert" className="mt-6">
          <p className={deskStatus("warning")}>Not open to you yet</p>
          <p className={`mt-1 ${body}`}>{refusal}</p>
        </div>
      )}

      {onRetryOpen && (
        <div role="alert" className="mt-6">
          <p className={body}>This project did not open.</p>
          <button
            type="button"
            className={`${btnSecondary} mt-3 min-h-11`}
            onClick={onRetryOpen}
          >
            Try again
          </button>
        </div>
      )}

      {entry.flagged && (
        <div className="mt-6">
          <p className={deskStatus("warning")}>Flagged by organizers</p>
          <p className={`mt-1 ${body}`}>
            Flagged for a check-in rule. Judge it as usual; organizers decide
            prize eligibility.
          </p>
        </div>
      )}

      <form
        className="mt-8"
        onSubmit={(e) => {
          e.preventDefault();
          void send();
        }}
      >
        {ratingItems.length > 0 && (
          <section className={sectionRule} aria-label="Ratings">
            <h2 className={itemTitle}>Ratings</h2>
            <p className={`mt-1 ${deskMeta}`}>1 is weak, 5 is outstanding.</p>
            <div className="mt-4 space-y-7">
              {ratingItems.map((item) => (
                <fieldset key={item.id} disabled={!editable}>
                  <legend className="text-[15px] font-semibold text-[var(--text-primary)]">
                    {item.label}
                  </legend>
                  {item.description && (
                    <p className={`mt-1 ${deskMeta}`}>{item.description}</p>
                  )}
                  {missingIds.has(item.id) && (
                    <p className={`mt-1 ${deskStatus("danger")}`}>
                      Pick a rating
                    </p>
                  )}
                  <div className="mt-3 grid grid-cols-5 gap-2">
                    {[1, 2, 3, 4, 5].map((value) => {
                      const picked = ratings[item.id] === value;
                      return (
                        <label
                          key={value}
                          className={`has-[:focus-visible]:outline-accent flex h-12 items-center justify-center rounded-[var(--radius-sm)] border text-[17px] font-semibold tabular-nums transition-colors has-[:focus-visible]:outline-2 has-[:focus-visible]:outline-offset-2 ${
                            picked
                              ? "border-[var(--text-primary)] bg-[var(--text-primary)] text-[var(--bg-primary)]"
                              : "border-[var(--border-medium)] bg-[var(--bg-input)] text-[var(--text-primary)]"
                          } ${editable ? "cursor-pointer hover:border-[var(--border-hover)]" : "cursor-not-allowed opacity-60"}`}
                        >
                          <input
                            type="radio"
                            className="sr-only"
                            name={item.id}
                            value={value}
                            checked={picked}
                            onChange={() =>
                              setRatings((current) => ({
                                ...current,
                                [item.id]: value,
                              }))
                            }
                          />
                          {value}
                        </label>
                      );
                    })}
                  </div>
                  <div
                    aria-hidden="true"
                    className={`mt-1.5 flex justify-between ${deskMeta}`}
                  >
                    <span>Weak</span>
                    <span>Outstanding</span>
                  </div>
                </fieldset>
              ))}
            </div>
          </section>
        )}

        {responseItems.length > 0 && (
          <section
            className={`mt-10 ${sectionRule}`}
            aria-label="Written feedback"
          >
            <h2 className={itemTitle}>Written feedback</h2>
            <div className="mt-4 space-y-7">
              {responseItems.map((item) => {
                const answer = responses[item.id];
                const shared =
                  item.visibility === "public" ||
                  (item.visibility === "optional" && answer?.isPublic === true);
                return (
                  <div key={item.id}>
                    <label
                      htmlFor={`response-${item.id}`}
                      className="block text-[15px] font-semibold text-[var(--text-primary)]"
                    >
                      {item.label}
                      {!item.required && (
                        <span className="font-normal text-[var(--text-muted)]">
                          {" "}
                          (optional)
                        </span>
                      )}
                    </label>
                    {item.description && (
                      <p className={`mt-1 ${deskMeta}`}>{item.description}</p>
                    )}
                    {missingIds.has(item.id) && (
                      <p className={`mt-1 ${deskStatus("danger")}`}>
                        Write an answer
                      </p>
                    )}
                    <textarea
                      id={`response-${item.id}`}
                      className={`${input} mt-2 min-h-28 resize-y`}
                      maxLength={MAX_RESPONSE}
                      disabled={!editable}
                      value={answer?.value ?? ""}
                      onChange={(e) => {
                        const value = e.target.value;
                        setResponses((current) => ({
                          ...current,
                          [item.id]: {
                            value,
                            isPublic: current[item.id]?.isPublic ?? false,
                          },
                        }));
                      }}
                    />
                    {item.visibility === "optional" ? (
                      <label className="mt-1 flex min-h-11 cursor-pointer items-center gap-2.5 text-[15px] text-[var(--text-muted)]">
                        <input
                          type="checkbox"
                          className="h-5 min-h-0! w-5 min-w-0! shrink-0 cursor-pointer accent-[var(--accent)]"
                          disabled={!editable}
                          checked={answer?.isPublic === true}
                          onChange={(e) => {
                            const isPublic = e.target.checked;
                            setResponses((current) => ({
                              ...current,
                              [item.id]: {
                                value: current[item.id]?.value ?? "",
                                isPublic,
                              },
                            }));
                          }}
                        />
                        Share this answer with the team
                      </label>
                    ) : null}
                    <p className={`mt-1 flex items-center gap-1.5 ${deskMeta}`}>
                      {shared ? (
                        <Eye
                          className="h-3.5 w-3.5 shrink-0"
                          strokeWidth={ICON_STROKE}
                          aria-hidden="true"
                        />
                      ) : (
                        <EyeOff
                          className="h-3.5 w-3.5 shrink-0"
                          strokeWidth={ICON_STROKE}
                          aria-hidden="true"
                        />
                      )}
                      {shared
                        ? "The team reads this, without your name."
                        : "Only organizers and judges read this."}
                    </p>
                  </div>
                );
              })}
            </div>
          </section>
        )}

        {data.scores && <Scores data={data} />}

        <div className="sticky bottom-[var(--portal-tabbar,0px)] z-10 -mx-5 mt-10 border-t border-[var(--border-subtle)] bg-[var(--bg-primary)] px-5 pt-3 pb-[calc(0.75rem+max(0px,env(safe-area-inset-bottom)_-_var(--portal-tabbar,0px)))] sm:-mx-8 sm:px-8">
          <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:gap-4">
            <div className="min-w-0 sm:flex-1">
              {/* On a phone the clock and the save line share one row, so the bar stays short. */}
              <div className="flex flex-wrap items-baseline gap-x-3 sm:block">
                {/* A finished task gets no ticking clock. */}
                {secondsLeft !== null && !submitted && (
                  <p
                    role="timer"
                    aria-label="Time left to judge"
                    className={`text-xl leading-tight font-semibold tabular-nums ${toneText[countdownTone(secondsLeft)]}`}
                  >
                    {minutesLeft}
                    <span className="normal-nums">:</span>
                    {secondsPart}
                    <span className="ml-1.5 text-[13px] font-normal text-[var(--text-muted)]">
                      left
                    </span>
                  </p>
                )}
                <div aria-live="polite">
                  {submitted && evaluation && (
                    <p className={deskStatus("success")}>
                      Submitted {clockTime(evaluation.submittedAt)}
                    </p>
                  )}
                  <p className={deskMeta}>
                    {timeUp
                      ? "Time is up. Checking what was saved…"
                      : saveLine(
                          autosave.status,
                          writable,
                          draft?.updatedAt ?? null,
                          submitted,
                        )}
                  </p>
                </div>
              </div>
              {submitted && writable && secondsLeft !== null && (
                <p className={`mt-0.5 ${deskMeta}`}>
                  {countdown(secondsLeft)} left to edit answers
                </p>
              )}
              {autosave.status.kind === "stopped" && (
                <span className="flex flex-wrap gap-x-4">
                  <button
                    type="button"
                    className={`${textLink} min-h-11`}
                    onClick={autosave.retry}
                  >
                    Try saving again
                  </button>
                  <button
                    type="button"
                    className={`${textLink} min-h-11`}
                    onClick={async () => {
                      if (
                        !(await confirmDialog(
                          "Reload the saved answers? Anything on this screen that has not saved will be lost.",
                        ))
                      ) {
                        return;
                      }
                      if (storageKey) clearMirror(storageKey);
                      onReload();
                    }}
                  >
                    Reload saved answers
                  </button>
                </span>
              )}
            </div>
            <div
              className={
                canShortlist
                  ? "grid grid-cols-2 gap-3 sm:flex sm:shrink-0"
                  : "sm:shrink-0"
              }
            >
              {canShortlist && (
                <ShortlistButton
                  hackathonId={hackathonId}
                  entryId={entry.id}
                  ready={submitted && !!evaluation?.isComplete}
                  onError={setSubmitError}
                />
              )}
              {submitted ? (
                <button
                  type="button"
                  className={`${btnPrimary} min-h-11 w-full sm:w-auto`}
                  onClick={onNext}
                >
                  Back to projects
                </button>
              ) : (
                <button
                  type="submit"
                  className={`${btnPrimary} min-h-11 w-full sm:w-auto`}
                  disabled={!editable || !changed}
                >
                  {sending && !submit.isSuccess
                    ? "Submitting…"
                    : submit.isSuccess || (evaluation && !changed)
                      ? "Submitted"
                      : evaluation
                        ? "Update score"
                        : "Submit score"}
                </button>
              )}
            </div>
          </div>
          {submitError && (
            <Alert size={13} className="mt-2">
              {submitError}
            </Alert>
          )}
        </div>
      </form>
    </>
  );
}

function saveLine(
  saving: SaveStatus,
  writable: boolean,
  restoredAt: DateLike | null,
  submitted: boolean,
): string {
  switch (saving.kind) {
    case "saving":
      return "Saving…";
    case "saved":
      return `Saved ${clockTime(saving.at)}`;
    case "retrying":
      return "Not saved yet. Retrying…";
    case "stopped":
      return `Saving stopped. ${saving.message}`;
    case "idle":
      if (submitted || !writable) return "";
      return restoredAt
        ? `Draft from ${clockTime(restoredAt)} restored`
        : "Answers save as you go";
  }
}

/** Why the judge cannot write yet, or what happened to what they wrote. */
function AccessNotice({
  data,
  opensIn,
  onPickRoom,
}: {
  data: ProjectSheet;
  opensIn: number | null;
  onPickRoom?: () => void;
}) {
  const { access, evaluation } = data;

  if (!access.canEdit && access.reason) {
    const heading = access.opensAt
      ? `Opens ${clockTime(access.opensAt)}${opensIn !== null && opensIn > 0 ? `, ${startsIn(opensIn)}` : ""}`
      : access.judgingState === "closed"
        ? "Read-only"
        : access.gradedElsewhere
          ? data.grading === "graded"
            ? "Already graded"
            : "Being graded"
          : access.ended
            ? "Time is up"
            : "Not open to you yet";
    return (
      <div className="mt-6">
        <p className={deskStatus("warning")}>{heading}</p>
        <p className={`mt-1 ${body}`}>{access.reason}</p>
        {access.ended && evaluation && (
          <p className={`mt-1 ${deskMeta}`}>
            {evaluation.autoSubmittedAt
              ? `Submitted for you at ${clockTime(evaluation.autoSubmittedAt)}${evaluation.isComplete ? "" : ", incomplete"}`
              : `Submitted ${clockTime(evaluation.submittedAt)}`}
          </p>
        )}
        {access.needsRoom && onPickRoom && (
          <button
            type="button"
            className={`${textLink} mt-1 min-h-11`}
            onClick={onPickRoom}
          >
            Pick your room or table
          </button>
        )}
      </div>
    );
  }

  if (!evaluation) return null;

  if (evaluation.autoSubmittedAt) {
    return (
      <div className="mt-6">
        <p className={deskStatus("warning")}>
          Submitted for you at {clockTime(evaluation.autoSubmittedAt)}
        </p>
        <p className={`mt-1 ${body}`}>
          {evaluation.isComplete
            ? "Time ran out with every question answered."
            : evaluation.score !== undefined
              ? "Time ran out before you wrote every answer. Every rating is in, so it counts."
              : "Time ran out before you rated everything, so it does not count."}
        </p>
      </div>
    );
  }

  const edited =
    (epochMs(evaluation.updatedAt) ?? 0) >
    (epochMs(evaluation.submittedAt) ?? 0);
  return (
    <p className={`mt-6 ${deskStatus("success")}`}>
      Submitted {clockTime(evaluation.submittedAt)}
      {edited ? `, last changed ${clockTime(evaluation.updatedAt)}` : ""}
    </p>
  );
}

function Scores({ data }: { data: ProjectSheet }) {
  const { scores, evaluation, challenge } = data;
  if (!scores?.challenge) return null;
  const count = (n: number) => `${n} ${n === 1 ? "evaluation" : "evaluations"}`;
  // One number leads: the judge's own, or the challenge's before they have one.
  const own = evaluation?.score ?? null;
  const line = (name: string, s: { score?: number; count: number }) => (
    <p className={`mt-3 ${deskMeta}`}>
      {name}:{" "}
      <span className="text-[var(--text-primary)]">{formatScore(s.score)}</span>
      {s.count > 0 && ` from ${count(s.count)}`}
    </p>
  );

  return (
    <section className={`mt-10 ${sectionRule}`} aria-label="Scores">
      <h2 className={itemTitle}>Scores so far</h2>
      <dl className="mt-3">
        <dt className={deskMeta}>
          {own !== null ? "Your score" : challenge.label}
        </dt>
        <dd className="mt-0.5 font-[family-name:var(--font-display)] text-2xl font-semibold text-[var(--text-primary)] tabular-nums">
          {formatScore(own ?? scores.challenge.score)}
        </dd>
        {own === null && (
          <dd className={deskMeta}>{count(scores.challenge.count)}</dd>
        )}
      </dl>
      {own !== null && line(challenge.label, scores.challenge)}
      {scores.overall && line("Every challenge", scores.overall)}
    </section>
  );
}
