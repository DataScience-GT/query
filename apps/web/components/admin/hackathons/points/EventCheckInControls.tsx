"use client";

import Link from "next/link";
import { READ_ONLY_TITLE } from "@/lib/use-portal-context";
import { Alert } from "@query/ui/Alert";
import { btnSecondary, meta, status, textLink } from "@query/ui/classes";
import { Checkbox } from "@query/ui/Checkbox";
import { confirmDialog } from "@query/ui/ConfirmDialog";
import { useMutation } from "@connectrpc/connect-query";
import { HackathonCheckInService } from "@query/contract/gen/query/v1/hackathon_checkin_pb";
import type { HackathonCheckInServiceAdminGetEventsResponse } from "@query/contract/gen/query/v1/hackathon_checkin_pb";
import { errorText } from "@/lib/rpc/errors";

type AdminEvent =
  HackathonCheckInServiceAdminGetEventsResponse["items"][number];

/**
 * Self check-in for one event: the switch, the code hackers type, and the
 * screen that shows it at the door. Rotating replaces the code at once, which
 * is the answer to one that got posted in a group chat.
 */
export function EventCheckInControls({
  hackathonId,
  event,
  readOnly,
  onChanged,
}: {
  hackathonId: string;
  event: AdminEvent;
  readOnly: boolean;
  onChanged: () => void;
}) {
  const setSelfCheckIn = useMutation(
    HackathonCheckInService.method.updateEvent,
    {
      onSuccess: onChanged,
    },
  );
  const generate = useMutation(
    HackathonCheckInService.method.generateEventCheckInCode,
    {
      onSuccess: onChanged,
    },
  );
  const clear = useMutation(
    HackathonCheckInService.method.clearEventCheckInCode,
    {
      onSuccess: onChanged,
    },
  );

  const pending =
    setSelfCheckIn.isPending || generate.isPending || clear.isPending;
  const error = setSelfCheckIn.error ?? generate.error ?? clear.error;
  const scope = { hackathonId, eventId: event.id };

  return (
    <div className="mt-3 space-y-2">
      <div className="flex flex-wrap items-center gap-x-5 gap-y-2">
        <Checkbox
          id={`self-check-in-${event.id}`}
          checked={event.selfCheckIn}
          disabled={readOnly || pending}
          title={readOnly ? READ_ONLY_TITLE : undefined}
          onChange={(selfCheckIn) =>
            setSelfCheckIn.mutate({ eventId: event.id, selfCheckIn })
          }
          label="Self check-in"
        />

        {event.checkInCode ? (
          <>
            <span
              aria-label={`Check-in code ${event.checkInCode.split("").join(" ")}`}
              className="font-mono text-[17px] font-semibold tracking-[0.15em] text-[var(--text-primary)]"
            >
              {event.checkInCode}
            </span>
            <Link
              href={`/admin/hackathons/${hackathonId}/events/${event.id}/code`}
              target="_blank"
              rel="noopener"
              className={textLink}
            >
              Show at the door
            </Link>
            <button
              type="button"
              disabled={readOnly || pending}
              title={readOnly ? READ_ONLY_TITLE : undefined}
              onClick={async () => {
                if (
                  !(await confirmDialog(
                    `Replace the code for ${event.name}? ${event.checkInCode} stops working straight away, and the door screen and poster QR need the new one.`,
                  ))
                )
                  return;
                generate.mutate(scope);
              }}
              className={btnSecondary}
            >
              {generate.isPending ? "Rotating…" : "Rotate"}
            </button>
            <button
              type="button"
              disabled={readOnly || pending}
              title={readOnly ? READ_ONLY_TITLE : undefined}
              onClick={async () => {
                if (
                  !(await confirmDialog(
                    `Remove the code for ${event.name}? Nobody can self check in until a new one is made.`,
                  ))
                )
                  return;
                clear.mutate(scope);
              }}
              className={btnSecondary}
            >
              Clear code
            </button>
          </>
        ) : (
          <button
            type="button"
            disabled={readOnly || pending}
            title={readOnly ? READ_ONLY_TITLE : undefined}
            onClick={() => generate.mutate(scope)}
            className={btnSecondary}
          >
            {generate.isPending ? "Making a code…" : "Make a check-in code"}
          </button>
        )}
      </div>

      {event.selfCheckIn && !event.checkInCode && (
        <p className={status("warning")}>
          Self check-in is on but there is no code yet, so nobody can use it.
        </p>
      )}
      {!event.selfCheckIn && event.checkInCode && (
        <p className={meta}>The code is refused until self check-in is on.</p>
      )}
      {error && (
        <Alert size={13} rule>
          {(error ? errorText(error) : "") || "Couldn't change self check-in."}
        </Alert>
      )}
    </div>
  );
}
