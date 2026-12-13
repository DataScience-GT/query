"use client";

import { useEffect, useRef, useState } from "react";
import { Check, Info, QrCode } from "lucide-react";
import {
  READ_ONLY_TITLE,
  useIsAdmin,
  useReadOnly,
} from "@/lib/use-portal-context";
import {
  body,
  btnPrimary,
  itemTitle,
  meta,
  status,
  tab,
  tabList,
} from "@query/ui/classes";
import { Alert } from "@query/ui/Alert";
import { EmptyState } from "@query/ui/EmptyState";
import { FormInput } from "@query/ui/FormInput";
import { QRScannerModal } from "@/components/portal/QRScannerModal";
import { ScanResultModal } from "@/components/portal/ScanResultModal";
import { ShiftGate } from "@/components/admin/hackathons/ShiftGate";
import { parsePass } from "@/components/admin/hackathons/points/pass";
import { useDebounced } from "@/components/admin/hackathons/points/use-debounced";
import {
  useMutation,
  useQuery,
  createConnectQueryKey,
} from "@connectrpc/connect-query";
import { HackathonCheckInService } from "@query/contract/gen/query/v1/hackathon_checkin_pb";
import { VolunteerService } from "@query/contract/gen/query/v1/volunteer_pb";
import { useQueryClient } from "@tanstack/react-query";
import { errorText } from "@/lib/rpc/errors";
import { Code, ConnectError } from "@connectrpc/connect";

// How long the strip for a scan stays up, and how long the same pass is
// ignored after a read so one held in front of the camera is not read twice.
const STRIP_MS = 2500;
const REPEAT_MS = 3000;

// "staff" is a volunteer-role holder with no approved application: the id is
// their account, and checking them in approves (or creates) their application.
const KIND_LABEL = {
  judge: "Judge",
  volunteer: "Volunteer",
  staff: "Volunteer",
} as const;
type Kind = keyof typeof KIND_LABEL;
const isKind = (kind: string): kind is Kind =>
  kind === "judge" || kind === "volunteer" || kind === "staff";

// How the staffer knew who it was: a pass read by the camera, or a name tapped.
type Method = "scan" | "manual";

type Target = { kind: Kind; id: string };

const APPLICATION_NOTE = {
  none: "has not applied",
  pending: "application pending",
  declined: "application declined",
  withdrawn: "application withdrawn",
} as const;

type Strip = { text: string; badge: string | null; repeat: boolean };

const rowClass =
  "flex min-h-11 w-full items-center justify-between gap-3 border-b border-[var(--border-subtle)] px-1 py-2.5";

/** A second check-in of the same person: the server's CONFLICT, which is not a failure. */
const isRepeat = (error: unknown) =>
  ConnectError.from(error).code === Code.AlreadyExists;

/**
 * The registration desk for judges and volunteers: scan the pass they show, or
 * find them by name. Hackers check in to events on the event scanner, which is
 * a different desk with its own points and attendance. A volunteer's pass can
 * only be taken by an admin; a checked-in volunteer works the judges alone.
 */
export function StaffCheckInTab({ hackathonId }: { hackathonId: string }) {
  return (
    <ShiftGate hackathonId={hackathonId}>
      <StaffDesk hackathonId={hackathonId} />
    </ShiftGate>
  );
}

function StaffDesk({ hackathonId }: { hackathonId: string }) {
  const queryClient = useQueryClient();
  const readOnly = useReadOnly();
  const isAdmin = useIsAdmin();
  const [mode, setMode] = useState<"scan" | "search">("scan");
  const [showScanner, setShowScanner] = useState(false);
  const [scanError, setScanError] = useState<string | null>(null);
  const [strip, setStrip] = useState<Strip | null>(null);
  const [isPaused, setIsPaused] = useState(false);
  const [isProcessing, setIsProcessing] = useState(false);
  const lastRead = useRef({ value: "", at: 0 });
  const stripTimer = useRef<ReturnType<typeof setTimeout> | undefined>(
    undefined,
  );

  // The strip's own timer, so it cannot fire into an unmounted desk.
  useEffect(() => () => clearTimeout(stripTimer.current), []);

  const checkInJudge = useMutation(
    HackathonCheckInService.method.scanJudgePass,
  );
  const checkInVolunteer = useMutation(
    HackathonCheckInService.method.scanVolunteerPass,
  );
  const checkInByUser = useMutation(VolunteerService.method.checkInByUser);
  // One write for a scan and a tapped name: the same person, the same rules,
  // told apart in the audit log by `method`.
  const checkIn = (target: Target, method: Method) =>
    target.kind === "judge"
      ? checkInJudge.mutateAsync({ hackathonId, judgeId: target.id, method })
      : target.kind === "volunteer"
        ? checkInVolunteer.mutateAsync({
            hackathonId,
            applicationId: target.id,
            method,
          })
        : checkInByUser.mutateAsync({ hackathonId, userId: target.id });

  const showStrip = (next: Strip) => {
    setStrip(next);
    clearTimeout(stripTimer.current);
    stripTimer.current = setTimeout(() => setStrip(null), STRIP_MS);
  };

  const handleScan = async (detectedCodes: { rawValue: string }[]) => {
    if (isProcessing || !detectedCodes || detectedCodes.length === 0) return;

    const scannedData = detectedCodes[0]?.rawValue;
    if (!scannedData) return;

    // The camera keeps reading a pass that is still in front of it, and the
    // second read would only come back as "already checked in".
    const readAt = Date.now();
    const repeat =
      lastRead.current.value === scannedData &&
      readAt - lastRead.current.at < REPEAT_MS;
    lastRead.current = { value: scannedData, at: readAt };
    if (repeat) return;

    setIsPaused(true);
    setIsProcessing(true);

    let kind: Kind | null = null;
    try {
      const pass = parsePass(scannedData, hackathonId);
      if ("error" in pass) throw new Error(pass.error);
      if (pass.kind === "hacker") {
        throw new Error("This is a hacker pass. Use the event scanner.");
      }

      // The server refuses it too, but its message would only say "Admin
      // access required".
      if (pass.kind === "volunteer" && !isAdmin) {
        throw new Error(
          "Only an admin can check a volunteer in. Ask one to scan this pass.",
        );
      }

      kind = pass.kind;
      const res = await checkIn(
        pass.kind === "judge"
          ? { kind: "judge", id: pass.judgeId }
          : { kind: "volunteer", id: pass.applicationId },
        "scan",
      );
      // The scanner stays open for the next pass.
      showStrip({
        text: res.name,
        badge: `${KIND_LABEL[pass.kind]} checked in`,
        repeat: false,
      });
    } catch (error: unknown) {
      if (kind && isRepeat(error)) {
        // The message names them: "Ada Judge is already checked in."
        showStrip({
          text: errorText(error) || "Already checked in.",
          badge: null,
          repeat: true,
        });
      } else {
        console.error("Staff check-in error:", error);
        // A retry of this pass should not be swallowed as a repeat.
        lastRead.current = { value: "", at: 0 };
        // The strip would sit over the modal with the previous pass's name.
        clearTimeout(stripTimer.current);
        setStrip(null);
        setScanError(errorText(error) || "Check-in failed");
        setShowScanner(false);
      }
    } finally {
      setIsProcessing(false);
      setIsPaused(false);
      // The wait for the server should not eat into the repeat window.
      if (lastRead.current.value) lastRead.current.at = Date.now();
    }
  };

  return (
    <div className="w-full max-w-md">
      <h2 className={itemTitle}>Staff check-in</h2>
      <p className={`mt-1 ${meta}`}>
        Judges and volunteers check in here when they arrive. Hackers check in
        to events on the event scanner.
        {!isAdmin && " An admin has to scan volunteers."}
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

      {/* Over the camera, which is a full-screen dialog: a result shows here
          and the next pass can follow without a tap. */}
      {strip && (
        <div
          role="status"
          className={`fixed inset-x-4 bottom-[calc(1rem+env(safe-area-inset-bottom))] z-[110] mx-auto flex max-w-md items-start gap-3 rounded-[var(--radius-md)] border border-[var(--border-subtle)] border-l-4 bg-[var(--bg-card)] px-4 py-3.5 shadow-[var(--shadow-xl)] ${
            strip.repeat
              ? "border-l-[var(--warning)]"
              : "border-l-[var(--success)]"
          }`}
        >
          {strip.repeat ? (
            <Info
              aria-hidden="true"
              strokeWidth={2}
              className="mt-0.5 h-6 w-6 shrink-0 text-[var(--warning)]"
            />
          ) : (
            <Check
              aria-hidden="true"
              strokeWidth={2}
              className="mt-0.5 h-6 w-6 shrink-0 text-[var(--success)]"
            />
          )}
          <div className="min-w-0 flex-1">
            <p className="line-clamp-2 break-words text-[17px] font-semibold leading-snug text-[var(--text-primary)]">
              {strip.text}
            </p>
            {strip.badge && (
              <p className="mt-1 text-[15px] text-[var(--text-secondary)]">
                <span className={status("success")}>{strip.badge}</span>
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

      <div
        role="tablist"
        aria-label="Staff check-in method"
        className={`mt-5 ${tabList}`}
      >
        <button
          type="button"
          role="tab"
          aria-selected={mode === "scan"}
          onClick={() => setMode("scan")}
          className={`min-h-11 ${tab(mode === "scan")}`}
        >
          Scan pass
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={mode === "search"}
          onClick={() => setMode("search")}
          className={`min-h-11 ${tab(mode === "search")}`}
        >
          Find by name
        </button>
      </div>

      {mode === "scan" ? (
        <button
          type="button"
          onClick={() => setShowScanner(true)}
          disabled={readOnly || showScanner}
          title={readOnly ? READ_ONLY_TITLE : undefined}
          className={`mt-4 w-full py-4 ${btnPrimary}`}
        >
          <QrCode className="w-4 h-4" strokeWidth={1.75} aria-hidden="true" />
          <span>Scan pass</span>
        </button>
      ) : (
        <div className="mt-4">
          <NameSearch
            hackathonId={hackathonId}
            readOnly={readOnly}
            checkIn={checkIn}
            onCheckedIn={() =>
              void queryClient.invalidateQueries({
                queryKey: createConnectQueryKey({
                  schema: HackathonCheckInService.method.searchStaffCheckIn,
                  input: {
                    hackathonId,
                  },
                  cardinality: undefined,
                }),
              })
            }
          />
        </div>
      )}
    </div>
  );
}

/** For people without their pass: find them by name and tap. */
function NameSearch({
  hackathonId,
  readOnly,
  checkIn,
  onCheckedIn,
}: {
  hackathonId: string;
  readOnly: boolean;
  checkIn: (target: Target, method: Method) => Promise<{ name: string }>;
  onCheckedIn: () => void;
}) {
  const [query, setQuery] = useState("");
  const term = useDebounced(query.trim(), 300);
  const searching = term.length >= 2;
  const [busyId, setBusyId] = useState<string | null>(null);
  // The volunteer-role holder whose approval is being confirmed.
  const [confirmingId, setConfirmingId] = useState<string | null>(null);
  const [outcome, setOutcome] = useState<{ ok: boolean; text: string } | null>(
    null,
  );

  const results = useQuery(
    HackathonCheckInService.method.searchStaffCheckIn,
    { hackathonId, query: term },
    { enabled: searching },
  );

  const tap = async (target: Target) => {
    setOutcome(null);
    setConfirmingId(null);
    setBusyId(target.id);
    try {
      const res = await checkIn(target, "manual");
      setOutcome({ ok: true, text: `${res.name} is checked in.` });
      onCheckedIn();
    } catch (error: unknown) {
      setOutcome({
        ok: false,
        text: errorText(error) || "That check-in did not go through.",
      });
    } finally {
      setBusyId(null);
    }
  };

  return (
    <div className="space-y-3">
      <FormInput
        label="Name"
        id="staff-check-in-search"
        type="search"
        autoComplete="off"
        spellCheck={false}
        value={query}
        onChange={(e) => setQuery(e.target.value)}
        placeholder="Ada Lovelace"
        className="min-h-11"
        hint="Tap a name to check them in. Look at their ID first."
      />

      {outcome &&
        (outcome.ok ? (
          <p
            role="status"
            className="text-[15px] leading-snug text-[var(--text-primary)]"
          >
            {outcome.text}
          </p>
        ) : (
          <Alert className="leading-snug">{outcome.text}</Alert>
        ))}

      {searching &&
        (results.isLoading ? (
          <p className={meta}>Searching…</p>
        ) : results.isError ? (
          <Alert>
            {(results.error ? errorText(results.error) : "") ||
              "Search failed. Try again."}
          </Alert>
        ) : (results.data?.items.length ?? 0) === 0 ? (
          <EmptyState>
            No approved judge or volunteer matches &ldquo;{term}&rdquo;.
          </EmptyState>
        ) : (
          <ul className="border-t border-[var(--border-subtle)]">
            {results.data?.items.map((person) => {
              if (!isKind(person.kind)) return null;
              const note = person.application
                ? (APPLICATION_NOTE[person.application] ?? person.application)
                : undefined;
              const target = { kind: person.kind, id: person.id };
              return (
                <li key={`${person.kind}-${person.id}`}>
                  {person.checkedIn ? (
                    // Not a disabled button: the portal dims every :disabled to
                    // half, which made the finished state look unavailable.
                    <div className={rowClass}>
                      <PersonLabel name={person.name} kind={target.kind} />
                      <span className={`shrink-0 ${status("success")}`}>
                        Checked in
                      </span>
                    </div>
                  ) : confirmingId === person.id ? (
                    <div className={`${rowClass} flex-wrap`}>
                      <p className={`min-w-0 flex-1 ${body}`}>
                        {person.name} holds the volunteer role but {note}.
                        Checking them in approves their application.
                      </p>
                      <div className="flex shrink-0 gap-2">
                        <button
                          type="button"
                          disabled={busyId !== null}
                          onClick={() => void tap(target)}
                          className={`min-h-11 ${btnPrimary}`}
                        >
                          {busyId === person.id
                            ? "Checking in…"
                            : "Approve and check in"}
                        </button>
                        <button
                          type="button"
                          disabled={busyId !== null}
                          onClick={() => setConfirmingId(null)}
                          className="inline-flex min-h-11 items-center rounded-[var(--radius-sm)] border border-[var(--border-medium)] px-4 text-sm font-semibold text-[var(--text-primary)]"
                        >
                          Cancel
                        </button>
                      </div>
                    </div>
                  ) : (
                    <button
                      type="button"
                      disabled={readOnly || busyId !== null}
                      title={readOnly ? READ_ONLY_TITLE : undefined}
                      onClick={() =>
                        target.kind === "staff"
                          ? setConfirmingId(person.id)
                          : void tap(target)
                      }
                      className={`${rowClass} text-left transition-colors enabled:hover:bg-[var(--bg-secondary)] disabled:cursor-default focus-visible:outline-2 focus-visible:outline-offset-[-2px] focus-visible:outline-accent`}
                    >
                      <PersonLabel
                        name={person.name}
                        kind={target.kind}
                        note={note}
                      />
                      <span className="inline-flex min-h-11 shrink-0 items-center rounded-[var(--radius-sm)] border border-[var(--border-medium)] px-4 text-sm font-semibold text-[var(--text-primary)]">
                        {busyId === person.id ? "Checking in…" : "Check in"}
                      </span>
                    </button>
                  )}
                </li>
              );
            })}
          </ul>
        ))}
    </div>
  );
}

function PersonLabel({
  name,
  kind,
  note,
}: {
  name: string;
  kind: Kind;
  note?: string;
}) {
  return (
    <span className="min-w-0">
      <span className="block truncate text-[15px] text-[var(--text-primary)]">
        {name}
      </span>
      <span className={`block truncate ${meta}`}>
        {KIND_LABEL[kind]}
        {note ? `, ${note}` : ""}
      </span>
    </span>
  );
}
