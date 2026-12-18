"use client";

import Link from "next/link";
import { errorText } from "@/lib/rpc/errors";
import { READ_ONLY_TITLE } from "@/lib/use-portal-context";
import { useMutation } from "@connectrpc/connect-query";

import type { HackathonCheckInServiceAdminGetEventsResponse } from "@query/contract/gen/query/v1/hackathon_checkin_pb";
import { HackathonCheckInService } from "@query/contract/gen/query/v1/hackathon_checkin_pb";
import { Alert } from "@query/ui/Alert";
import { Checkbox } from "@query/ui/Checkbox";
import { btnSecondary, meta, status, textLink } from "@query/ui/classes";
import { confirmDialog } from "@query/ui/ConfirmDialog";

type AdminEvent =
  HackathonCheckInServiceAdminGetEventsResponse["items"][number];

/**
 * Self check-in for one event: the switch and the poster QR that hackers scan
 * at the door. Check-in is QR only, so the code behind the QR is never shown
 * here; the door screen carries the QR. Replacing the QR stops the old one at
 * once, which is the answer to a poster that got photographed and shared.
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
  const hasQr = !!event.checkInCode;

  return (
    <div className="mt-3 space-y-2">
      <div className="flex flex-wrap items-center gap-x-5 gap-y-3">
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

        {hasQr ? (
          <>
            <Link
              href={`/admin/hackathons/${hackathonId}/events/${event.id}/code`}
              target="_blank"
              rel="noopener"
              className={`${textLink} min-h-11`}
            >
              Show QR at the door
            </Link>
            <button
              type="button"
              disabled={readOnly || pending}
              title={readOnly ? READ_ONLY_TITLE : undefined}
              onClick={async () => {
                if (
                  !(await confirmDialog(
                    `Replace the QR for ${event.name}? The current one stops working straight away, and the door screen and any printed poster need the new one.`,
                  ))
                )
                  return;
                generate.mutate(scope);
              }}
              className={`${btnSecondary} min-h-11`}
            >
              {generate.isPending ? "Replacing…" : "Replace QR"}
            </button>
            <button
              type="button"
              disabled={readOnly || pending}
              title={readOnly ? READ_ONLY_TITLE : undefined}
              onClick={async () => {
                if (
                  !(await confirmDialog(
                    `Remove the QR for ${event.name}? Nobody can self check in until a new one is made.`,
                  ))
                )
                  return;
                clear.mutate(scope);
              }}
              className={`${btnSecondary} min-h-11`}
            >
              Remove QR
            </button>
          </>
        ) : (
          <button
            type="button"
            disabled={readOnly || pending}
            title={readOnly ? READ_ONLY_TITLE : undefined}
            onClick={() => generate.mutate(scope)}
            className={`${btnSecondary} min-h-11`}
          >
            {generate.isPending ? "Making the QR…" : "Make a check-in QR"}
          </button>
        )}
      </div>

      {event.selfCheckIn && !hasQr && (
        <p className={status("warning")}>
          Self check-in is on but there is no QR yet, so nobody can use it.
        </p>
      )}
      {!event.selfCheckIn && hasQr && (
        <p className={meta}>The QR is refused until self check-in is on.</p>
      )}
      {error && (
        <Alert size={13} rule>
          {(error ? errorText(error) : "") || "Couldn't change self check-in."}
        </Alert>
      )}
    </div>
  );
}
