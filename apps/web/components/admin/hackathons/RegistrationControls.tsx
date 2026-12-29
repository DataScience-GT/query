"use client";

import React from "react";
import { deadlineNote } from "@/components/admin/hackathons/constants";
import { errorText } from "@/lib/rpc/errors";
import { toDate } from "@/lib/rpc/time";
import { READ_ONLY_TITLE, useReadOnly } from "@/lib/use-portal-context";
import { fromVenueInput, toVenueInput } from "@/lib/venue-time";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import {
  createConnectQueryKey,
  useMutation,
  useQuery,
} from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";

import { HackathonService } from "@query/contract/gen/query/v1/hackathon_pb";
import { Alert } from "@query/ui/Alert";
import {
  body,
  btnDanger,
  btnPrimary,
  btnSecondary,
  fieldLabel,
  input,
  itemTitle,
  meta,
} from "@query/ui/classes";
import { useEmailLimitDialog } from "@query/ui/EmailLimitDialog";

/**
 * Registration deadline and open/close controls for one hackathon. The
 * edition's status is in the page header; this says only what the deadline
 * means for sign-ups, once.
 * Extracted from AttendeesTab; owns its own mutation so the parent stays lean.
 */
export function RegistrationControls({
  hackathonId,
  status,
}: {
  hackathonId: string;
  status: string;
}) {
  const queryClient = useQueryClient();
  const readOnly = useReadOnly();
  const { data: hackathon } = useQuery(HackathonService.method.getById, {
    id: hackathonId,
  });
  const editionStatus = hackathon?.status ?? status;

  const refresh = () => {
    // Every key: the page header reads this edition by slug, not by id.
    queryClient.invalidateQueries({
      queryKey: createConnectQueryKey({
        schema: HackathonService.method.getById,
        cardinality: undefined,
      }),
    });
    queryClient.invalidateQueries({
      queryKey: createConnectQueryKey({
        schema: HackathonService.method.listAll,
        cardinality: undefined,
      }),
    });
  };

  // Which of Open / Close is waiting on its inline "are you sure".
  const [confirming, setConfirming] = React.useState<"open" | "close" | null>(
    null,
  );

  const updateHackathon = useMutation(HackathonService.method.update, {
    onSuccess: () => {
      setConfirming(null);
      refresh();
    },
  });
  // The deadline saves on its own as a field is left, so it gets its own
  // saving / saved / error state apart from the Open and Close buttons.
  const saveDeadline = useMutation(HackathonService.method.update, {
    onSuccess: refresh,
  });

  const regDeadline = hackathon?.registrationDeadline
    ? toDate(hackathon.registrationDeadline)
    : null;
  // oxlint-disable-next-line react/purity
  const deadlinePassed = !!regDeadline && regDeadline < new Date();

  const registrationOpen =
    editionStatus === "open" || editionStatus === "in_progress";

  // Opening an edition that is in progress, finished or cancelled would rewind
  // it; only a draft, an announced edition or a closed one is ever opened here.
  const canOpen =
    editionStatus === "draft" ||
    editionStatus === "announced" ||
    editionStatus === "closed";

  /**
   * The interest list exists for one moment — this one — and nothing used to
   * send it, so the people who asked to be told found out from somewhere else
   * or not at all. Offered rather than automatic: the send is thousands of
   * messages through a consumer Gmail account, and an organiser should choose
   * when it starts.
   */
  const interestStatus = useQuery(
    HackathonService.method.registrationOpenEmailStatus,
    { hackathonId },
    {
      enabled:
        editionStatus === "announced" ||
        editionStatus === "open" ||
        editionStatus === "in_progress",
    },
  );
  const { data: interestCountData } = useQuery(
    HackathonService.method.interestCount,
    { hackathonId },
    { enabled: editionStatus === "announced" },
  );
  const interestCount = interestCountData?.value;

  const [notifyError, setNotifyError] = React.useState<string | null>(null);
  const emailLimit = useEmailLimitDialog();

  const notifyInterest = useMutation(
    HackathonService.method.notifyRegistrationOpen,
    {
      onSuccess: (result) => {
        // The list above says how many are still waiting; pressing the button
        // again after the hour sends only them.
        if (result.limited) emailLimit.show();
        setNotifyError(
          [
            result.unreachable &&
              "Could not reach the mail server. Try again later.",
            result.failed.length > 0 &&
              `The mail provider rejected ${result.failed.length} ${result.failed.length === 1 ? "address" : "addresses"}: ${result.failed.slice(0, 5).join(", ")}`,
          ]
            .filter(Boolean)
            .join(" ") || null,
        );
        interestStatus.refetch();
      },
      onError: (error) => setNotifyError(errorText(error)),
    },
  );

  const note = deadlineNote(
    regDeadline,
    // oxlint-disable-next-line react/purity
    new Date(),
    registrationOpen,
  );

  return (
    <section>
      {emailLimit.dialog}
      <h2 className={itemTitle}>Registration</h2>
      <div className="mt-4 flex flex-col gap-4">
        <div className="flex flex-wrap items-end gap-3">
          <div>
            <label
              htmlFor={`reg-deadline-${hackathonId}`}
              className={fieldLabel}
            >
              Registration deadline (Atlanta time)
              <span
                role="status"
                className={`ml-2 font-normal ${saveDeadline.isError ? "text-[var(--danger)]" : "text-[var(--text-subtle)]"}`}
              >
                {saveDeadline.isPending
                  ? "Saving…"
                  : saveDeadline.isError
                    ? "Not saved"
                    : saveDeadline.isSuccess
                      ? "Saved"
                      : ""}
              </span>
            </label>
            {/* Saved as the field is left, not on every keystroke of a
                datetime-local, which fires change per segment. Keyed on the
                saved value so a refetch (or a late first load) shows it. */}
            <input
              key={regDeadline?.toISOString() ?? "none"}
              id={`reg-deadline-${hackathonId}`}
              type="datetime-local"
              aria-label="Registration deadline (Atlanta time)"
              defaultValue={regDeadline ? toVenueInput(regDeadline) : ""}
              onChange={() => saveDeadline.reset()}
              onBlur={(e) => {
                // A half-typed date reads as "", and saving that would clear
                // the deadline the organiser was only part-way through editing.
                if (e.target.validity.badInput) return;
                const value = e.target.value;
                if (value === (regDeadline ? toVenueInput(regDeadline) : "")) {
                  return;
                }
                saveDeadline.mutate({
                  id: hackathonId,
                  registrationDeadline: value
                    ? timestampFromDate(fromVenueInput(value))
                    : undefined,
                  clearRegistrationDeadline: !value,
                });
              }}
              disabled={readOnly}
              title={readOnly ? READ_ONLY_TITLE : undefined}
              className={`min-h-11 ${input.replace("w-full", "w-auto")}`}
            />
          </div>
          {canOpen &&
            (confirming === "open" ? (
              <div className="flex flex-col gap-2">
                <span className={meta}>
                  {deadlinePassed
                    ? "Applications open again and the deadline moves to the event end."
                    : "Applications open to everyone."}
                </span>
                <div className="flex gap-2">
                  <button
                    type="button"
                    onClick={() =>
                      updateHackathon.mutate({
                        id: hackathonId,
                        status: "open",
                        // A passed deadline blocks signups even when status is
                        // open, so reopening must also push the deadline out.
                        ...(deadlinePassed && hackathon?.endDate
                          ? { registrationDeadline: hackathon.endDate }
                          : {}),
                      })
                    }
                    disabled={readOnly || updateHackathon.isPending}
                    title={readOnly ? READ_ONLY_TITLE : undefined}
                    className={btnPrimary}
                  >
                    {updateHackathon.isPending ? "Opening…" : "Yes, open"}
                  </button>
                  <button
                    type="button"
                    onClick={() => setConfirming(null)}
                    disabled={updateHackathon.isPending}
                    className={btnSecondary}
                  >
                    Cancel
                  </button>
                </div>
              </div>
            ) : (
              <div className="flex flex-col gap-1">
                <button
                  type="button"
                  onClick={() => setConfirming("open")}
                  disabled={readOnly || updateHackathon.isPending}
                  title={readOnly ? READ_ONLY_TITLE : undefined}
                  className={btnPrimary}
                >
                  {deadlinePassed ? "Reopen registration" : "Open registration"}
                </button>
                {deadlinePassed && (
                  <span className={meta}>
                    Also moves the deadline to the event end
                  </span>
                )}
              </div>
            ))}
          {editionStatus === "open" &&
            (confirming === "close" ? (
              <div className="flex flex-col gap-2">
                <span className={meta}>
                  New applications stop. Existing ones are kept.
                </span>
                <div className="flex gap-2">
                  <button
                    type="button"
                    onClick={() =>
                      updateHackathon.mutate({
                        id: hackathonId,
                        status: "closed",
                      })
                    }
                    disabled={readOnly || updateHackathon.isPending}
                    title={readOnly ? READ_ONLY_TITLE : undefined}
                    className={btnDanger}
                  >
                    {updateHackathon.isPending ? "Closing…" : "Yes, close"}
                  </button>
                  <button
                    type="button"
                    onClick={() => setConfirming(null)}
                    disabled={updateHackathon.isPending}
                    className={btnSecondary}
                  >
                    Cancel
                  </button>
                </div>
              </div>
            ) : (
              <button
                type="button"
                onClick={() => setConfirming("close")}
                disabled={readOnly || updateHackathon.isPending}
                title={readOnly ? READ_ONLY_TITLE : undefined}
                className={btnDanger}
              >
                Close registration
              </button>
            ))}
        </div>
        <p className={meta}>{note}</p>
      </div>

      {(updateHackathon.isError || saveDeadline.isError) && (
        <Alert size={13} rule className="mt-4">
          {updateHackathon.isError
            ? errorText(updateHackathon.error)
            : `The deadline was not saved: ${errorText(saveDeadline.error)}`}
        </Alert>
      )}

      {editionStatus === "announced" && (
        <div className="mt-6 border-t border-[var(--border-subtle)] pt-5">
          <p className="text-[15px] font-semibold text-[var(--text-primary)]">
            Interest list for this edition
          </p>
          <p className={`mt-1 max-w-2xl ${body}`}>
            {interestCount === undefined
              ? "Checking this edition's list…"
              : interestCount === 0
                ? "Nobody has joined yet"
                : `${interestCount} ${interestCount === 1 ? "person is" : "people are"} on this edition's list.`}
          </p>
        </div>
      )}

      {registrationOpen && (interestStatus.data?.total ?? 0) > 0 && (
        <div className="mt-6 flex flex-col justify-between gap-4 border-t border-[var(--border-subtle)] pt-5 sm:flex-row sm:items-center">
          <div>
            <p className="text-[15px] font-semibold text-[var(--text-primary)]">
              Interest list
            </p>
            <p className={`mt-1 tabular-nums ${meta}`}>
              {interestStatus.data?.pending ?? 0} waiting to be told ·{" "}
              {interestStatus.data?.sent ?? 0} already emailed
              {(interestStatus.data?.pending ?? 0) > 500
                ? " · sends 500 at a time, press again to continue"
                : ""}
            </p>
          </div>
          <button
            type="button"
            onClick={() => {
              setNotifyError(null);
              notifyInterest.mutate({ hackathonId });
            }}
            disabled={
              readOnly ||
              notifyInterest.isPending ||
              (interestStatus.data?.pending ?? 0) === 0
            }
            title={readOnly ? READ_ONLY_TITLE : undefined}
            className={btnSecondary}
          >
            {notifyInterest.isPending
              ? "Sending…"
              : (interestStatus.data?.pending ?? 0) === 0
                ? "Everyone notified"
                : `Email ${interestStatus.data?.pending} interested`}
          </button>
        </div>
      )}

      {notifyError && (
        <Alert size={13} rule className="mt-4">
          {notifyError}
        </Alert>
      )}
    </section>
  );
}
