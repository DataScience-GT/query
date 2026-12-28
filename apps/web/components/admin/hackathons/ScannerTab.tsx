"use client";

import type { Timestamp } from "@bufbuild/protobuf/wkt";
import { useEffect, useRef, useState } from "react";
import Link from "next/link";
import { ManualCheckIn } from "@/components/admin/hackathons/points/ManualCheckIn";
import { parsePass } from "@/components/admin/hackathons/points/pass";
import { ShiftGate } from "@/components/admin/hackathons/ShiftGate";
import { ScanButton } from "@/components/checkin-desk/ScanButton";
import { QRScannerModal } from "@/components/portal/QRScannerModal";
import { ScanResultModal } from "@/components/portal/ScanResultModal";
import { eventDayPoll } from "@/lib/event-days";
import { errorText } from "@/lib/rpc/errors";
import { Code } from "@connectrpc/connect";
import { toDate } from "@/lib/rpc/time";
import {
  READ_ONLY_TITLE,
  useIsAdmin,
  useReadOnly,
} from "@/lib/use-portal-context";
import {
  createConnectQueryKey,
  useMutation,
  useQuery,
} from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { Check } from "lucide-react";

import { HackathonCheckInService } from "@query/contract/gen/query/v1/hackathon_checkin_pb";
import { Alert } from "@query/ui/Alert";
import {
  fieldHint,
  fieldLabel,
  input,
  itemTitle,
  meta,
  sectionRule,
  status,
  textLink,
} from "@query/ui/classes";
import { confirmDialog } from "@query/ui/ConfirmDialog";
import { EmptyState } from "@query/ui/EmptyState";
import { Skeleton } from "@query/ui/Skeleton";

// How a roster row was made, for the volunteer reading the list.
const METHOD_LABEL: Record<string, string> = {
  scan: "Pass",
  code: "Poster QR",
  manual: "By name",
};

// An event with no time reads as the epoch: already started and already over.
const ms = (t: Timestamp | undefined) => (t ? toDate(t).getTime() : 0);

// How long the strip for a good scan stays up, and how long the same badge is
// ignored after a read so one held in front of the camera is not read twice.
const STRIP_MS = 2500;
const REPEAT_MS = 3000;

/**
 * Hacker passes into one event. Judges and volunteers check in on their own
 * desk (StaffCheckInTab), and a volunteer who is not checked in yet sees why
 * instead.
 */
export function ScannerTab({ hackathonId }: { hackathonId: string }) {
  return (
    <ShiftGate hackathonId={hackathonId}>
      <EventScanner hackathonId={hackathonId} />
    </ShiftGate>
  );
}

function EventScanner({ hackathonId }: { hackathonId: string }) {
  const [selectedEventId, setSelectedEventId] = useState("");
  // Whether the event the desk opens on has been chosen yet.
  const [eventPreselected, setEventPreselected] = useState(false);
  // The clock for "has this event ended", so a desk left open all day follows it.
  const [now, setNow] = useState(() => Date.now());
  // Search is for people without their pass on them.
  const [mode, setMode] = useState<"scan" | "search">("scan");
  const [showScanner, setShowScanner] = useState(false);
  // Only a scan that failed needs a tap; a good one shows as a strip.
  const [scanError, setScanError] = useState<string | null>(null);
  const [lastCheckIn, setLastCheckIn] = useState<{
    name: string;
    firstArrival: boolean;
    points: number;
  } | null>(null);
  const [isPaused, setIsPaused] = useState(false);
  const [isProcessing, setIsProcessing] = useState(false);
  // An undo the server refused, shown beside the list instead of a browser alert.
  const [undoError, setUndoError] = useState<string | null>(null);
  // Scans from this station that also marked the person arrived, which an undo
  // does not take back.
  const arrivals = useRef(new Set<string>());
  const [stillArrived, setStillArrived] = useState(false);
  const lastRead = useRef({ value: "", at: 0 });
  const stripTimer = useRef<ReturnType<typeof setTimeout> | undefined>(
    undefined,
  );

  useEffect(() => {
    const clock = setInterval(() => setNow(Date.now()), 60_000);
    return () => {
      clearInterval(clock);
      clearTimeout(stripTimer.current);
    };
  }, []);

  const {
    data: events,
    isLoading,
    isError,
    refetch,
  } = useQuery(
    HackathonCheckInService.method.getEvents,
    { hackathonId },
    { refetchInterval: (query) => eventDayPoll(query.state.data?.items) },
  );
  const queryClient = useQueryClient();
  const readOnly = useReadOnly();
  // Volunteers work this same desk at /scan, and the staff page refuses them.
  const isAdmin = useIsAdmin();

  // An ended event refuses every scan, so it is not offered, unless it is the
  // one already selected. The schedule arrives in start order.
  const notEnded = events?.items.filter((e) => ms(e.endTime) > now);
  const selectableEvents = events?.items.filter(
    (e) => ms(e.endTime) > now || e.id === selectedEventId,
  );

  // The desk opens on the event running now, else the next one. Chosen once:
  // moving on to the next event while someone is scanning would file their
  // badges under the wrong one.
  if (!eventPreselected && notEnded) {
    setEventPreselected(true);
    const opening = notEnded.find((e) => ms(e.startTime) <= now) ?? notEnded[0];
    if (opening) setSelectedEventId(opening.id);
  }

  // Polled: hackers typing the event code land here without this station
  // doing anything.
  const roster = useQuery(
    HackathonCheckInService.method.getEventAttendees,
    { hackathonId, eventId: selectedEventId },
    {
      enabled: !!selectedEventId,
      // A refusal does not change on the next poll; other failures can.
      refetchInterval: (query) =>
        query.state.error?.code === Code.PermissionDenied ? false : 10_000,
    },
  );

  const removeAttendance = useMutation(
    HackathonCheckInService.method.removeEventAttendance,
    {
      onSuccess: (_, input) => {
        setStillArrived(
          arrivals.current.has(`${input.eventId}:${input.participantId}`),
        );
        queryClient.invalidateQueries({
          queryKey: createConnectQueryKey({
            schema: HackathonCheckInService.method.getEventAttendees,
            input: {
              hackathonId,
              eventId: selectedEventId,
            },
            cardinality: undefined,
          }),
        });
        queryClient.invalidateQueries({
          queryKey: createConnectQueryKey({
            schema: HackathonCheckInService.method.getEvents,
            input: { hackathonId },
            cardinality: undefined,
          }),
        });
      },
      onError: (error) =>
        setUndoError(errorText(error) || "That undo did not go through."),
    },
  );

  const scanPassMutation = useMutation(
    HackathonCheckInService.method.scanParticipantPass,
    {
      onSuccess: () => {
        // Keeps the list below the scanner honest as badges come in.
        queryClient.invalidateQueries({
          queryKey: createConnectQueryKey({
            schema: HackathonCheckInService.method.getEventAttendees,
            input: {
              hackathonId,
              eventId: selectedEventId,
            },
            cardinality: undefined,
          }),
        });
      },
    },
  );

  const handleScan = async (detectedCodes: { rawValue: string }[]) => {
    if (isProcessing || !detectedCodes || detectedCodes.length === 0) return;

    const scannedData = detectedCodes[0]?.rawValue;
    if (!scannedData) return;

    // The camera keeps reading a badge that is still in front of it, and the
    // second read would only come back as "already checked in". Reads of the
    // same badge keep the window open for as long as it is held there.
    const readAt = Date.now();
    const repeat =
      lastRead.current.value === scannedData &&
      readAt - lastRead.current.at < REPEAT_MS;
    lastRead.current = { value: scannedData, at: readAt };
    if (repeat) return;

    setIsPaused(true);
    setIsProcessing(true);

    try {
      // A pass from another edition would be looked up against this tab's
      // event and come back as "Event not found", which reads like a setup
      // problem at the door, so parsePass refuses it here.
      const pass = parsePass(scannedData, hackathonId);
      if ("error" in pass) throw new Error(pass.error);
      if (pass.kind !== "hacker") {
        throw new Error(
          `This is a ${pass.kind} pass. Check judges and volunteers in on the judge and volunteer desk.`,
        );
      }

      const res = await scanPassMutation.mutateAsync({
        hackathonId,
        eventId: selectedEventId,
        participantId: pass.participantId,
      });

      if (res.checkedIn) {
        arrivals.current.add(`${selectedEventId}:${pass.participantId}`);
      }
      setStillArrived(false);

      // The scanner stays open for the next badge.
      setLastCheckIn({
        name: res.name,
        firstArrival: res.checkedIn,
        points: res.pointsAwarded,
      });
      clearTimeout(stripTimer.current);
      stripTimer.current = setTimeout(() => setLastCheckIn(null), STRIP_MS);
    } catch (error: unknown) {
      console.error("Check-in error:", error);
      // A retry of this badge should not be swallowed as a repeat.
      lastRead.current = { value: "", at: 0 };
      // The strip would sit over the modal with the previous badge's name.
      clearTimeout(stripTimer.current);
      setLastCheckIn(null);
      setScanError(errorText(error) || "Check-in failed");
      setShowScanner(false);
    } finally {
      // Re-arm on every exit path. Clearing this only in the modal's onClose
      // meant the scanner took one badge per page load.
      setIsProcessing(false);
      setIsPaused(false);
      // The wait for the server should not eat into the repeat window.
      if (lastRead.current.value) lastRead.current.at = Date.now();
    }
  };

  // A failed fetch also leaves events empty; only call it "none yet" when the
  // list actually loaded.
  const noEvents = !isLoading && !isError && (events?.items.length ?? 0) === 0;
  const allEnded =
    !isLoading && (events?.items.length ?? 0) > 0 && !selectableEvents?.length;
  // Why the big button is off, in words for someone at the door. Absent when it
  // works.
  const blockedReason = readOnly
    ? READ_ONLY_TITLE
    : isLoading
      ? "Loading events…"
      : isError
        ? "Events did not load."
        : noEvents
          ? `No events yet.${isAdmin ? "" : " Ask an organizer to add one."}`
          : allEnded
            ? "Every event has ended."
            : !selectedEventId
              ? "Choose an event."
              : null;

  return (
    <div className="w-full max-w-md">
      <h2 className={itemTitle}>Hacker check-in</h2>
      <p className={`mt-1 mb-6 ${meta}`}>
        Judges and volunteers have their own desk.
      </p>

      {showScanner && (
        <QRScannerModal
          onClose={() => {
            setShowScanner(false);
            setIsPaused(false);
          }}
          onScan={handleScan}
          onError={(e: unknown) => console.error(e)}
          isProcessing={isProcessing}
          isPaused={isPaused}
        />
      )}

      {/* Over the camera, which is a full-screen dialog: a good scan shows here
          and the next badge can follow without a tap. */}
      {lastCheckIn && (
        <div
          role="status"
          className="fixed inset-x-4 bottom-[calc(1rem+env(safe-area-inset-bottom))] z-[110] mx-auto flex max-w-md items-start gap-3 rounded-[var(--radius-md)] border border-l-4 border-[var(--border-subtle)] border-l-[var(--success)] bg-[var(--bg-card)] px-4 py-3.5 shadow-[var(--shadow-xl)]"
        >
          <Check
            aria-hidden="true"
            strokeWidth={2}
            className="mt-0.5 h-6 w-6 shrink-0 text-[var(--success)]"
          />
          <div className="min-w-0 flex-1">
            <p className="line-clamp-2 text-[17px] leading-snug font-semibold break-words text-[var(--text-primary)]">
              {lastCheckIn.name}
            </p>
            {(lastCheckIn.firstArrival || lastCheckIn.points > 0) && (
              <p className="mt-1 flex flex-wrap items-center gap-x-3 text-[15px] text-[var(--text-secondary)] tabular-nums">
                {lastCheckIn.firstArrival && (
                  <span className={status("success")}>First arrival</span>
                )}
                {lastCheckIn.points > 0 && (
                  <span>+{lastCheckIn.points} pts</span>
                )}
              </p>
            )}
          </div>
        </div>
      )}

      {scanError && (
        <ScanResultModal
          success={false}
          message={scanError}
          onClose={() => setScanError(null)}
          onScanAgain={() => {
            setScanError(null);
            setShowScanner(true);
          }}
        />
      )}

      <section>
        <div>
          {/* With no event at all there is nothing to choose, so the reason
              sits under the button instead. */}
          {!noEvents && (
            <>
              <label htmlFor="target-event" className={fieldLabel}>
                Event
              </label>
              {isLoading ? (
                <Skeleton className="h-11" />
              ) : (
                <select
                  id="target-event"
                  className={`min-h-11 ${input}`}
                  value={selectedEventId}
                  onChange={(e) => {
                    setSelectedEventId(e.target.value);
                    setStillArrived(false);
                  }}
                >
                  <option value="" disabled>
                    Select an event…
                  </option>
                  {selectableEvents?.map((e) => (
                    <option key={e.id} value={e.id}>
                      {e.name}
                    </option>
                  ))}
                </select>
              )}
            </>
          )}
          {isError && (
            <Alert className="mt-3">
              Couldn&apos;t load events.{" "}
              <button
                type="button"
                onClick={() => void refetch()}
                className="font-semibold underline underline-offset-2 hover:text-[var(--text-primary)]"
              >
                Try again
              </button>
            </Alert>
          )}
        </div>

        {mode === "search" && selectedEventId ? (
          <div className="mt-4">
            <ManualCheckIn
              // A different event is a different list of who is already in.
              key={selectedEventId}
              hackathonId={hackathonId}
              eventId={selectedEventId}
              readOnly={readOnly}
              onCheckedIn={(arrivedId) => {
                if (arrivedId) {
                  arrivals.current.add(`${selectedEventId}:${arrivedId}`);
                }
                setStillArrived(false);
                void queryClient.invalidateQueries({
                  queryKey: createConnectQueryKey({
                    schema: HackathonCheckInService.method.getEventAttendees,
                    input: {
                      hackathonId,
                      eventId: selectedEventId,
                    },
                    cardinality: undefined,
                  }),
                });
              }}
            />
            <button
              type="button"
              onClick={() => setMode("scan")}
              className={`mt-3 min-h-11 ${textLink}`}
            >
              Scan a pass instead
            </button>
          </div>
        ) : (
          <>
            <ScanButton
              label="Scan pass"
              onClick={() => setShowScanner(true)}
              blockedReason={blockedReason}
            />
            {isAdmin && noEvents && (
              <p className={fieldHint}>
                <Link
                  href={`/admin/hackathons/${hackathonId}#schedule`}
                  className={textLink}
                >
                  Add an event in the Schedule tab
                </Link>
              </p>
            )}
            {/* For a hacker without their pass on them. Only once there is an
                event to put them in. */}
            {selectedEventId && (
              <button
                type="button"
                onClick={() => setMode("search")}
                className={`mt-2 min-h-11 ${textLink}`}
              >
                No pass? Find them by name
              </button>
            )}
          </>
        )}
      </section>

      {/* Who has been scanned into this event, and the way back out. A station
          left on the wrong event used to produce check-ins nobody could see or
          remove. */}
      {selectedEventId && (
        <section className={`mt-10 ${sectionRule}`}>
          <div className="mb-2 flex items-baseline justify-between">
            <h3 className={itemTitle}>Checked in</h3>
            {roster.data && (
              <span className={`tabular-nums ${meta}`}>
                {roster.data.attendees.length < roster.data.matching
                  ? `Latest ${roster.data.attendees.length} of ${roster.data.matching}`
                  : `${roster.data.matching} total`}
              </span>
            )}
          </div>

          {undoError && <Alert className="mb-2">{undoError}</Alert>}
          {stillArrived && (
            <p role="status" className={`mb-2 ${meta}`}>
              Still marked as arrived
            </p>
          )}

          {roster.isLoading ? (
            <Skeleton className="h-20" />
          ) : roster.error && !roster.data ? (
            <Alert>{errorText(roster.error)}</Alert>
          ) : (roster.data?.attendees.length ?? 0) === 0 ? (
            <EmptyState>Nobody has scanned yet</EmptyState>
          ) : (
            <ul>
              {roster.data?.attendees.map((row) => {
                const name =
                  row.participant?.user?.name ||
                  [row.participant?.firstName, row.participant?.lastName]
                    .filter(Boolean)
                    .join(" ") ||
                  row.participant?.user?.email ||
                  "Unknown";
                return (
                  <li
                    key={row.id}
                    className="flex items-center justify-between gap-3 border-b border-[var(--border-subtle)] py-2.5"
                  >
                    <div className="min-w-0">
                      <p className="truncate text-[15px] text-[var(--text-primary)]">
                        {name}
                      </p>
                      <p className={`tabular-nums ${meta}`}>
                        {row.checkedInAt &&
                          toDate(row.checkedInAt).toLocaleTimeString([], {
                            hour: "numeric",
                            minute: "2-digit",
                          })}
                        {row.method && METHOD_LABEL[row.method]
                          ? ` · ${METHOD_LABEL[row.method]}`
                          : ""}
                      </p>
                    </div>
                    <button
                      type="button"
                      disabled={readOnly || removeAttendance.isPending}
                      title={readOnly ? READ_ONLY_TITLE : undefined}
                      onClick={async () => {
                        if (!row.participant?.id) return;
                        if (
                          !(await confirmDialog(
                            `Remove ${name}'s check-in from this event?`,
                          ))
                        )
                          return;
                        setUndoError(null);
                        setStillArrived(false);
                        removeAttendance.mutate({
                          hackathonId,
                          eventId: selectedEventId,
                          participantId: row.participant.id,
                        });
                      }}
                      className="-mr-2 min-h-11 shrink-0 px-2 text-[13px] font-semibold text-[var(--text-muted)] transition-colors hover:text-[var(--danger)] disabled:opacity-50"
                    >
                      Undo
                    </button>
                  </li>
                );
              })}
            </ul>
          )}
        </section>
      )}

      {isAdmin && (
        <p className={`mt-8 ${fieldHint}`}>
          <Link href="/admin/staff" className={textLink}>
            Add check-in volunteers
          </Link>
        </p>
      )}
    </div>
  );
}
