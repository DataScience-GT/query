"use client";

import { useState } from "react";
import { READ_ONLY_TITLE, useReadOnly } from "@/lib/use-portal-context";
import { Modal } from "@query/ui/Modal";
import {
  body,
  btnPrimary,
  btnSecondary,
  fieldLabel,
  input,
  itemTitle,
  label,
  meta,
} from "@query/ui/classes";
import { ErrorLine, plural } from "@/components/admin/judging/shared";
import { dateOf, slotTime } from "./format";
import {
  useQuery,
  useMutation,
  createConnectQueryKey,
} from "@connectrpc/connect-query";
import { JudgingScheduleService } from "@query/contract/gen/query/v1/judging_schedule_pb";
import { useQueryClient } from "@tanstack/react-query";
import { errorText } from "@/lib/rpc/errors";

/**
 * Who grades one appointment: a select of the judges who may grade it there,
 * those already grading something else at that time left out of reach.
 */
export function JudgeDialog({
  hackathonId,
  appointmentId,
  windowStart,
  onClose,
}: {
  hackathonId: string;
  appointmentId: string;
  windowStart: Date;
  onClose: () => void;
}) {
  const queryClient = useQueryClient();
  const readOnly = useReadOnly();
  const [picked, setPicked] = useState<string | null>(null);

  const query = useQuery(
    JudgingScheduleService.method.judgeChoices,
    { hackathonId, appointmentId },
    { retry: false },
  );
  const refresh = () =>
    queryClient.invalidateQueries({
      queryKey: createConnectQueryKey({
        schema: JudgingScheduleService.method.get,
        input: { hackathonId },
        cardinality: undefined,
      }),
    });
  const save = useMutation(JudgingScheduleService.method.setAssignedJudge, {
    onSuccess: async () => {
      await refresh();
      onClose();
    },
    // Someone else took the judge, or the presentation started: both the
    // board and the choices are out of date.
    onError: () => {
      void refresh();
      void query.refetch();
    },
  });

  const data = query.data;
  const appointment = data?.appointment;
  const current = appointment?.assignedJudgeId ?? "";
  const selected = picked ?? current;
  const choices = data?.choices ?? [];

  return (
    <Modal
      onClose={() => {
        if (!save.isPending) onClose();
      }}
      maxWidth="lg"
      label="Choose a judge"
    >
      <div className="space-y-6">
        <div>
          <p className={label}>Choose a judge</p>
          <h2 className={`${itemTitle} mt-1 break-words`}>
            {appointment?.entryTitle ?? "Appointment"}
          </h2>
          {appointment && (
            <p className={`mt-1 ${meta}`}>
              {[
                appointment.challengeLabel,
                appointment.roomName,
                slotTime(dateOf(appointment.startsAt), windowStart),
              ].join(" · ")}
            </p>
          )}
        </div>

        {query.isLoading ? (
          <p className={body} role="status">
            Finding judges…
          </p>
        ) : query.error ? (
          <ErrorLine>
            {(query.error ? errorText(query.error) : "") ||
              "Could not load the judges."}
          </ErrorLine>
        ) : (
          <div>
            <label htmlFor="judge-pick" className={fieldLabel}>
              Judge
            </label>
            <select
              id="judge-pick"
              value={selected}
              disabled={save.isPending || !appointment?.canAssignJudge}
              onChange={(e) => {
                save.reset();
                setPicked(e.target.value);
              }}
              className={input}
            >
              <option value="">No judge</option>
              {choices.map((choice) => (
                <option
                  key={choice.judgeId}
                  value={choice.judgeId}
                  disabled={choice.booked && choice.judgeId !== current}
                >
                  {choice.name}
                  {choice.kind === "guest" ? " (guest)" : ""} ·{" "}
                  {plural(choice.load, "presentation")}
                  {choice.booked
                    ? ` · grading ${choice.bookedWith ?? "another project"} then`
                    : ""}
                </option>
              ))}
            </select>
            {appointment && !appointment.canAssignJudge ? (
              <p className={`mt-2 ${meta}`}>
                This presentation has started, or a judge has begun on it, so
                its judge stays.
              </p>
            ) : choices.length === 0 ? (
              <p className={`mt-2 ${meta}`}>
                No judge can grade this yet. A guest grades only at their own
                room or table, and a table judge appears once they have joined.
              </p>
            ) : null}
          </div>
        )}

        {save.error && (
          <ErrorLine>
            {(save.error ? errorText(save.error) : "") ||
              "Could not set the judge."}
          </ErrorLine>
        )}

        <div className="flex flex-wrap items-center gap-3">
          <button
            type="button"
            onClick={() =>
              save.mutate({
                hackathonId,
                appointmentId,
                judgeId: selected === "" ? undefined : selected,
              })
            }
            disabled={
              readOnly ||
              save.isPending ||
              !appointment?.canAssignJudge ||
              selected === current
            }
            title={readOnly ? READ_ONLY_TITLE : undefined}
            className={btnPrimary}
          >
            {save.isPending ? "Saving…" : "Save judge"}
          </button>
          <button
            type="button"
            onClick={onClose}
            disabled={save.isPending}
            className={btnSecondary}
          >
            Cancel
          </button>
        </div>
      </div>
    </Modal>
  );
}
