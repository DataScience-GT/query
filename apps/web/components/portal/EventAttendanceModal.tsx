"use client";

import { useState } from "react";
import { downloadBlob } from "@/components/admin/download-blob";
import { csvCell } from "@/lib/csv";
import { errorText } from "@/lib/rpc/errors";
import { toDate } from "@/lib/rpc/time";
import { READ_ONLY_TITLE, useReadOnly } from "@/lib/use-portal-context";
import { eventWhen } from "@/lib/venue-time";
import {
  createConnectQueryKey,
  useMutation,
  useQuery,
} from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { Download } from "lucide-react";

import { BootcampService } from "@query/contract/gen/query/v1/bootcamp_pb";
import { ClubEventService } from "@query/contract/gen/query/v1/club_event_pb";
import {
  btnSecondary,
  fieldHint,
  fieldLabel,
  input,
  itemTitle,
  label,
  meta,
  table,
  tableRow,
  tableWrap,
  td,
  th,
} from "@query/ui/classes";
import { EmptyState } from "@query/ui/EmptyState";
import { Modal } from "@query/ui/Modal";

const removeButton =
  "inline-flex min-h-11 shrink-0 items-center rounded-[var(--radius-sm)] px-3 text-[13px] font-semibold text-[var(--danger)] transition-colors hover:bg-[var(--danger-glow)] disabled:cursor-not-allowed disabled:opacity-50 md:min-h-9";

/**
 * Officer-side attendance for one event: who is in, check someone in by email,
 * undo a mis-scan, export the list.
 *
 * The QR path only records people who are signed in and scanning for
 * themselves, so a queue at the door, a flat phone battery or a guest at a
 * recruiting event all ended with nothing written down.
 */
export function EventAttendancePanel({
  eventId,
  eventTitle,
}: {
  eventId: string;
  eventTitle: string;
}) {
  const queryClient = useQueryClient();
  const readOnly = useReadOnly();
  const [email, setEmail] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);

  const roster = useQuery(ClubEventService.method.getById, { id: eventId });
  const attendees = roster.data?.checkIns ?? [];

  const refresh = async () => {
    await Promise.all([
      queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: ClubEventService.method.getById,
          input: { id: eventId },
          cardinality: undefined,
        }),
      }),
      queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: ClubEventService.method.listAll,
          cardinality: undefined,
        }),
      }),
      // Opened from the bootcamp page too, whose grid counts these rows.
      queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: BootcampService.method.attendance,
          cardinality: undefined,
        }),
      }),
    ]);
  };

  const checkIn = useMutation(ClubEventService.method.manualCheckIn, {
    onSuccess: async (result) => {
      setEmail("");
      setError(null);
      setNotice(
        result.isMember
          ? `${result.name} checked in.`
          : `${result.name} checked in. Not a member yet.`,
      );
      await refresh();
    },
    onError: (e) => {
      setNotice(null);
      setError(errorText(e));
    },
  });

  const remove = useMutation(ClubEventService.method.removeAttendance, {
    onSuccess: async () => {
      setError(null);
      setNotice("Check-in removed.");
      await refresh();
    },
    onError: (e) => {
      setNotice(null);
      setError(errorText(e));
    },
  });

  const submit = () => {
    if (email.trim() && !readOnly && !checkIn.isPending) {
      checkIn.mutate({ eventId, email: email.trim() });
    }
  };

  const exportCsv = () => {
    if (attendees.length === 0) return;
    const rows = attendees.map((a) =>
      [
        a.member ? `${a.member.firstName} ${a.member.lastName}` : a.user?.name,
        a.user?.email,
        a.checkInMethod,
        a.checkedInAt ? toDate(a.checkedInAt).toISOString() : "",
      ].map(csvCell),
    );
    // No "Points" column: every row carried the same schema default, so the
    // export presented a constant as though it were tracked data.
    const csv = [
      ["Name", "Email", "Method", "Checked in at"].map(csvCell),
      ...rows,
    ]
      .map((r) => r.join(","))
      .join("\n");
    downloadBlob(
      new Blob([csv], { type: "text/csv;charset=utf-8;" }),
      `${eventTitle.replace(/[^a-z0-9]/gi, "_").toLowerCase() || "event"}_attendees.csv`,
    );
  };

  return (
    <div className="space-y-6">
      <form
        onSubmit={(e) => {
          e.preventDefault();
          submit();
        }}
      >
        <label htmlFor="attendance-email" className={fieldLabel}>
          Check someone in by email
        </label>
        <div className="flex gap-2">
          <input
            id="attendance-email"
            type="email"
            autoComplete="off"
            spellCheck={false}
            value={email}
            onChange={(e) => setEmail(e.target.value)}
            placeholder="Their email address"
            className={`${input} min-h-11 min-w-0 flex-1`}
          />
          <button
            type="submit"
            disabled={
              readOnly || checkIn.isPending || email.trim().length === 0
            }
            title={readOnly ? READ_ONLY_TITLE : undefined}
            className={`${btnSecondary} min-h-11 shrink-0`}
          >
            {checkIn.isPending ? "Checking in…" : "Check in"}
          </button>
        </div>
        <p className={fieldHint}>
          Recorded as a manual check-in. They don&apos;t need to be a member,
          but they must have signed in to the portal at least once.
        </p>
      </form>

      {error && (
        <p
          role="alert"
          className="rounded-[var(--radius-sm)] bg-[var(--danger-glow)] px-4 py-3 text-sm text-[var(--danger)]"
        >
          {error}
        </p>
      )}

      {notice && !error && (
        <p
          role="status"
          className="rounded-[var(--radius-sm)] bg-[var(--bg-secondary)] px-4 py-3 text-sm text-[var(--text-primary)]"
        >
          {notice}
        </p>
      )}

      <div>
        <div className="mb-2 flex flex-wrap items-center justify-between gap-3">
          <p className={`${label} tabular-nums`}>
            Checked in ({attendees.length})
          </p>
          {attendees.length > 0 && (
            <button
              type="button"
              onClick={exportCsv}
              className={`${btnSecondary} min-h-11 md:min-h-9`}
            >
              <Download
                aria-hidden="true"
                strokeWidth={1.75}
                className="h-4 w-4"
              />
              Export CSV
            </button>
          )}
        </div>

        {roster.isLoading ? (
          <p className={meta}>Loading the list…</p>
        ) : roster.isError ? (
          <p role="alert" className="text-sm text-[var(--danger)]">
            The list could not be loaded. Reload the page to try again.
          </p>
        ) : attendees.length === 0 ? (
          <EmptyState title="Nobody has checked in yet">
            People appear here as they scan the QR code. Use the field above for
            anyone who cannot.
          </EmptyState>
        ) : (
          <div className={tableWrap}>
            <table className={table}>
              <caption className="sr-only">
                Everyone checked in to {eventTitle}, newest first.
              </caption>
              <thead className="border-b border-[var(--border-subtle)]">
                <tr>
                  <th scope="col" className={th}>
                    Person
                  </th>
                  <th scope="col" className={`${th} hidden sm:table-cell`}>
                    How
                  </th>
                  <th scope="col" className={`${th} hidden sm:table-cell`}>
                    Checked in
                  </th>
                  <th scope="col" className={`${th} text-right`}>
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {attendees.map((row) => {
                  const name =
                    row.user?.name ||
                    `${row.member?.firstName ?? ""} ${row.member?.lastName ?? ""}`.trim() ||
                    row.user?.email ||
                    "Unknown";
                  const when = row.checkedInAt
                    ? eventWhen(row.checkedInAt)
                    : "—";
                  return (
                    <tr key={row.id} className={tableRow}>
                      <td className={td}>
                        <p className="font-semibold break-words text-[var(--text-primary)]">
                          {name}
                        </p>
                        <p className={`${meta} break-all`}>
                          {row.user?.email}
                          <span className="sm:hidden"> · {when}</span>
                        </p>
                      </td>
                      <td
                        className={`${td} hidden whitespace-nowrap text-[var(--text-muted)] sm:table-cell`}
                      >
                        {row.checkInMethod === "qr_code"
                          ? "QR code"
                          : row.checkInMethod === "manual"
                            ? "By email"
                            : row.checkInMethod}
                      </td>
                      <td
                        className={`${td} hidden whitespace-nowrap text-[var(--text-muted)] tabular-nums sm:table-cell`}
                      >
                        {when}
                      </td>
                      <td className={`${td} text-right`}>
                        <button
                          type="button"
                          onClick={() =>
                            row.user &&
                            remove.mutate({ eventId, userId: row.user.id })
                          }
                          disabled={readOnly || remove.isPending}
                          title={readOnly ? READ_ONLY_TITLE : undefined}
                          aria-label={`Remove ${name}'s check-in`}
                          className={removeButton}
                        >
                          Remove
                        </button>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
      </div>
    </div>
  );
}

const closeButton =
  "inline-flex min-h-11 shrink-0 items-center rounded-[var(--radius-sm)] px-3 text-sm font-semibold text-[var(--text-subtle)] transition-colors hover:bg-[var(--bg-secondary)] hover:text-[var(--text-primary)] md:min-h-9";

/** The same attendance, in a dialog, for pages that list events elsewhere (bootcamp). */
export function EventAttendanceModal({
  eventId,
  eventTitle,
  onClose,
}: {
  eventId: string;
  eventTitle: string;
  onClose: () => void;
}) {
  return (
    <Modal onClose={onClose} maxWidth="2xl">
      <div className="mb-6 flex items-start justify-between gap-4 border-b border-[var(--border-subtle)] pb-4">
        <div className="min-w-0">
          <p className={label}>Attendance</p>
          <h2 className={`${itemTitle} mt-1`}>{eventTitle}</h2>
        </div>
        <button type="button" onClick={onClose} className={closeButton}>
          Close
        </button>
      </div>
      <EventAttendancePanel eventId={eventId} eventTitle={eventTitle} />
    </Modal>
  );
}
