"use client";

import { READ_ONLY_TITLE, useReadOnly } from "@/lib/use-portal-context";
import {
  btnPrimary,
  btnSecondary,
  label,
  meta,
  sectionRule,
  sectionTitle,
  status,
  textLink,
} from "@query/ui/classes";
import type { Tone } from "@query/ui/classes";
import {
  ErrorLine,
  SwitchRow,
  shortTime,
  useRefreshJudging,
} from "@/components/admin/judging/shared";
import type { Overview } from "@/components/admin/judging/shared";
import { confirmDialog } from "@query/ui/ConfirmDialog";
import { useMutation } from "@connectrpc/connect-query";
import { JudgingAdminService } from "@query/contract/gen/query/v1/judging_admin_pb";
import { errorText } from "@/lib/rpc/errors";

type State = Overview["config"]["state"];

const STATE: Record<State, { label: string; tone: Tone; line: string }> = {
  draft: {
    label: "Draft",
    tone: "neutral",
    line: "Judges can take their seats and see projects but cannot submit evaluations.",
  },
  open: {
    label: "Open",
    tone: "success",
    line: "Judges can submit and edit evaluations.",
  },
  closed: {
    label: "Closed",
    tone: "warning",
    line: "Evaluations are frozen. Reopen to let judges submit again.",
  },
};

/** Judging's state and the switches flipped on judging day. */
export function LaunchSection({
  hackathonId,
  overview,
}: {
  hackathonId: string;
  overview: Overview;
}) {
  const readOnly = useReadOnly();
  const refresh = useRefreshJudging();
  const { config, counts, schedule } = overview;

  const setState = useMutation(JudgingAdminService.method.setState, {
    onSuccess: () => void refresh(),
  });
  const setShowAllScores = useMutation(
    JudgingAdminService.method.setShowAllScores,
    {
      onSuccess: () => void refresh(),
    },
  );
  const setLaunch = useMutation(JudgingAdminService.method.setLaunch, {
    onSuccess: () => void refresh(),
  });

  const scored = counts.evaluations.total + counts.evaluations.drafts > 0;
  const noRatings = counts.rubric.ratings === 0;
  const current = STATE[config.state] ?? {
    ...STATE.draft,
    label: config.state,
    line: "",
  };

  const change = async (to: State, question?: string) => {
    if (question && !await confirmDialog(question)) return;
    setState.mutate({ hackathonId, state: to });
  };

  const writeTitle = readOnly ? READ_ONLY_TITLE : undefined;
  const error = setState.error ?? setShowAllScores.error ?? setLaunch.error;

  return (
    <div className="space-y-10">
      <div>
        <h2 className={sectionTitle}>State and launch</h2>
        <p className={`mt-1 max-w-2xl ${meta}`}>
          Changes show on screens within 30 seconds.
        </p>
      </div>

      <section>
        <h3 className={label}>Judging</h3>
        <p className={`mt-3 ${status(current.tone)}`}>{current.label}</p>
        <p className="mt-1 text-[15px] text-[var(--text-primary)]">
          {current.line}
        </p>
        <p className={`mt-1 ${meta}`}>
          {config.openedAt && `First opened ${shortTime(config.openedAt)}.`}
          {config.closedAt && ` Closed ${shortTime(config.closedAt)}.`}
        </p>

        <div className="mt-5 flex flex-wrap items-center gap-3">
          {config.state === "draft" && (
            <button
              type="button"
              onClick={() =>
                change(
                  "open",
                  "Open judging? Judges can submit evaluations from now on, and the rubric is fixed.",
                )
              }
              disabled={readOnly || noRatings || setState.isPending}
              title={writeTitle}
              className={btnPrimary}
            >
              Open judging
            </button>
          )}
          {config.state === "open" && (
            <button
              type="button"
              onClick={() =>
                change(
                  "closed",
                  "Close judging? Judges can no longer submit or edit evaluations.",
                )
              }
              disabled={readOnly || setState.isPending}
              title={writeTitle}
              className={btnSecondary}
            >
              Close judging
            </button>
          )}
          {config.state === "closed" && (
            <button
              type="button"
              onClick={() => change("open")}
              disabled={readOnly || setState.isPending}
              title={writeTitle}
              className={btnSecondary}
            >
              Reopen judging
            </button>
          )}
          {config.state !== "draft" && (
            <button
              type="button"
              onClick={() =>
                change(
                  "draft",
                  "Set judging back to draft? Judges cannot submit until it opens again.",
                )
              }
              disabled={readOnly || scored || setState.isPending}
              title={
                writeTitle ??
                (scored
                  ? "Judges have scored; close judging instead, or drop evaluations from the danger zone."
                  : undefined)
              }
              className={btnSecondary}
            >
              Back to draft
            </button>
          )}
        </div>
        {config.state === "draft" && noRatings && (
          <p className={`mt-3 ${meta}`}>
            Add at least one rating to the{" "}
            <a href="#rubric" className={textLink}>
              rubric
            </a>{" "}
            before opening judging.
          </p>
        )}
      </section>

      <section className={sectionRule}>
        <h3 className={label}>Judges</h3>
        <div className="mt-1 divide-y divide-[var(--border-subtle)]">
          <SwitchRow
            id="show-all-scores"
            label="Show every project's scores to member judges"
            hint="Off: a judge sees a project's scores only after scoring it. Guest judges never see scores."
            checked={config.showAllScores}
            disabled={readOnly || setShowAllScores.isPending}
            title={writeTitle}
            onChange={(next) =>
              setShowAllScores.mutate({ hackathonId, showAllScores: next })
            }
          />
        </div>
      </section>

      <section className={sectionRule}>
        <h3 className={label}>Hackers</h3>
        <div className="mt-1 divide-y divide-[var(--border-subtle)]">
          <SwitchRow
            id="itinerary-published"
            label="Publish the itinerary"
            hint={
              !schedule && !config.itineraryPublished
                ? "Shows each team where and when it presents. No schedule is saved yet, so teams would see where but not when."
                : "Shows each team where and when it presents."
            }
            checked={config.itineraryPublished}
            disabled={readOnly || setLaunch.isPending}
            title={writeTitle}
            onChange={(next) =>
              setLaunch.mutate({ hackathonId, itineraryPublished: next })
            }
          />
          <SwitchRow
            id="emergency-mode"
            label="Emergency mode"
            hint={
              config.emergencyMode ? (
                <span className={status("danger")}>
                  {config.itineraryPublished
                    ? "On: hackers can search any project. Team rosters and feedback are hidden."
                    : "On: team rosters and feedback are hidden. Search opens when the itinerary is published."}
                </span>
              ) : (
                "Opens project search while the itinerary is published. Hides team rosters and feedback."
              )
            }
            checked={config.emergencyMode}
            disabled={readOnly || setLaunch.isPending}
            title={writeTitle}
            onChange={async (next) => {
              if (
                next &&
                !(await confirmDialog(
                  "Turn on emergency mode? Hackers can search any project while the itinerary is published, and lose team rosters and feedback.",
                ))
              )
                return;
              setLaunch.mutate({ hackathonId, emergencyMode: next });
            }}
          />
        </div>
      </section>

      {error && (
        <ErrorLine>
          {(error ? errorText(error) : "") || "That change did not save."}
        </ErrorLine>
      )}
    </div>
  );
}
