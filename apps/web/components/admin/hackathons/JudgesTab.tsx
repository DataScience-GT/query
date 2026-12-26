"use client";

import React, { useRef, useState } from "react";
import Image from "next/image";
import Link from "next/link";
import {
  READ_ONLY_TITLE,
  usePortalContext,
  useReadOnly,
} from "@/lib/use-portal-context";
import {
  UserPlus,
  Copy,
  ChevronDown,
  Download,
  CalendarClock,
} from "lucide-react";
import { Alert } from "@query/ui/Alert";
import {
  btnDanger,
  btnInk,
  btnSecondary,
  itemTitle,
  meta,
  sectionRule,
  sectionTitle,
  status,
  textLink,
} from "@query/ui/classes";
import { FormInput } from "@query/ui/FormInput";
import { confirmDialog } from "@query/ui/ConfirmDialog";
import { EmptyState } from "@query/ui/EmptyState";
import { Skeleton } from "@query/ui/Skeleton";
import {
  useQuery,
  useMutation,
  createConnectQueryKey,
} from "@connectrpc/connect-query";
import { JudgeService } from "@query/contract/gen/query/v1/judge_pb";
import type {
  JudgeServiceAssignment,
  JudgeServiceListedJudge,
  JudgeServiceScheduleApprovalsResponse,
} from "@query/contract/gen/query/v1/judge_pb";
import { useQueryClient } from "@tanstack/react-query";
import { errorText } from "@/lib/rpc/errors";
import { toDate } from "@/lib/rpc/time";
import type { DateLike } from "@/lib/rpc/time";
import { csvCell, csvColumn } from "@/lib/csv";
import { easternDay } from "@/lib/eastern-time";
import { downloadBlob } from "@/components/admin/download-blob";

type StatusFilter =
  "all" | "waiting" | "approved" | "unanswered" | "unaccepted";

const FILTERS: { value: StatusFilter; label: string }[] = [
  { value: "all", label: "All" },
  { value: "waiting", label: "Waiting" },
  { value: "approved", label: "Approved" },
];

// Judges who applied before the in-person question existed, and never answered.
const UNANSWERED: { value: StatusFilter; label: string } = {
  value: "unanswered",
  label: "In person: not answered",
};

const UNACCEPTED: { value: StatusFilter; label: string } = {
  value: "unaccepted",
  label: "Approved, not accepted",
};

// What an approved judge has said about their spot.
const spot = (judge: JudgeServiceListedJudge) =>
  judge.spotAcceptedAt
    ? { label: "Spot accepted", csv: "Accepted", tone: "success" as const }
    : judge.canAttendInPerson === false
      ? { label: "Spot declined", csv: "Declined", tone: "warning" as const }
      : {
          label: "Spot not answered",
          csv: "Not answered",
          tone: "neutral" as const,
        };

type JudgeDetailsProps = {
  judge: JudgeServiceListedJudge;
  email: string | null | undefined;
  track: string | null | undefined;
  isLead: boolean | undefined;
  /** Sets the in-person answer; null puts it back to "not asked". */
  onSetAttendance: (value: boolean | null) => void;
  attendanceLocked: boolean;
};

const iso = (value: DateLike | undefined) =>
  value ? toDate(value).toISOString() : "";

// Header and cell side by side, so a column cannot drift from its label.
const CSV_COLUMNS: [
  string,
  (judge: JudgeServiceListedJudge, application?: JudgeServiceAssignment) => unknown,
][] = [
  ["Name", (j) => j.user?.name || j.name],
  ["Email", (j) => j.user?.email ?? j.email],
  ["Status", (j) => (j.isActive ? "Approved" : "Waiting")],
  ["Checked in", (j) => iso(j.checkedInAt)],
  ["Preferred track", (_, a) => a?.track],
  ["Lead judge", (_, a) => (a?.isLead ? "Yes" : "No")],
  [
    "Attends in person",
    (j) =>
      j.canAttendInPerson == null
        ? "Not asked"
        : j.canAttendInPerson
          ? "Yes"
          : "No",
  ],
  ["Spot", (j) => (j.isActive ? spot(j).csv : "")],
  ["Phone", (j) => j.phone],
  ["Company", (j) => j.company],
  ["Title", (j) => j.title],
  ["Expertise", (j) => j.specialty],
  ["LinkedIn", (j) => j.linkedinUrl],
  ["GitHub", (j) => j.githubUrl],
  ["Previous judging experience", (j) => j.previousExperience],
  ["Why they want to judge", (j) => j.whyJudge],
  ["Dietary restrictions", (j) => j.dietaryRestrictions.join(", ")],
  ["Shirt size", (j) => j.shirtSize],
  ["Applied", (j) => iso(j.createdAt)],
];

function judgesCsv(judges: JudgeServiceListedJudge[], hackathonId: string) {
  const rows = judges.map((judge) => {
    const application = judge.assignments.find(
      (a) => a.hackathon?.id === hackathonId,
    );
    return CSV_COLUMNS.map(([, cell]) => cell(judge, application));
  });
  return [CSV_COLUMNS.map(([label]) => label), ...rows]
    .map((row) => row.map(csvCell).join(","))
    .join("\n");
}

// The most emails one schedule takes, as the server caps it.
const MAX_EMAILS = 500;

// "2030-03-15" as "Mar 15". The day has no zone, so none is applied to it.
const shortDay = (day: string) =>
  new Date(day).toLocaleDateString("en-US", {
    month: "short",
    day: "numeric",
    timeZone: "UTC",
  });

// The emails of a file, or why they can't be used.
type Parsed = { emails: string[] } | { problem: string };

function emailsOf(text: string): Parsed {
  const column = csvColumn(text, "Email");
  if (!column) return { problem: "No Email column" };
  const emails = [...new Set(column.map((email) => email.toLowerCase()))];
  if (emails.length === 0) return { problem: "No emails" };
  if (emails.length > MAX_EMAILS) {
    return { problem: `At most ${MAX_EMAILS} emails` };
  }
  return { emails };
}

/** A CSV of emails and the date from which those judges are approved. */
function ScheduleApprovals({
  hackathonId,
  judges,
  disabled,
  onScheduled,
  onError,
}: {
  hackathonId: string;
  judges: JudgeServiceListedJudge[];
  disabled: boolean;
  onScheduled: () => void;
  onError: (message: string) => void;
}) {
  const [parsed, setParsed] = useState<Parsed | null>(null);
  const [today] = useState(() => easternDay(new Date()));
  const [date, setDate] = useState("");
  const [result, setResult] =
    useState<JudgeServiceScheduleApprovalsResponse | null>(null);
  // Counts file reads, so one that finishes after a newer one is ignored.
  const reads = useRef(0);
  const schedule = useMutation(JudgeService.method.scheduleApprovals, {
    onSuccess: (response) => {
      onScheduled();
      setResult(response);
    },
    onError: (e) => onError(errorText(e)),
  });
  // One listed judge, by id. The list stays.
  const scheduleOne = useMutation(JudgeService.method.scheduleApprovals, {
    onSuccess: () => onScheduled(),
    onError: (e) => onError(errorText(e)),
  });
  const emails = parsed && "emails" in parsed ? parsed.emails : null;

  const clearFile = () => {
    reads.current += 1;
    setParsed(null);
  };

  const readFile = async (file: File) => {
    const read = reads.current;
    let next: Parsed;
    try {
      next = emailsOf(await file.text());
    } catch {
      next = { problem: "Couldn't read the file" };
    }
    if (read === reads.current) setParsed(next);
  };

  return (
    <section className="space-y-4 border-y border-[var(--border-subtle)] py-6">
      <form
        className="grid gap-4 sm:grid-cols-[1fr_auto_auto] items-end"
        onSubmit={(e) => {
          e.preventDefault();
          if (!emails || !date) return;
          setResult(null);
          schedule.mutate({ hackathonId, emails, date });
        }}
      >
        <FormInput
          label="CSV file"
          id="schedule-file"
          type="file"
          accept=".csv,text/csv"
          // Emptied, so that the same file can be read again.
          onClick={(e) => {
            e.currentTarget.value = "";
            clearFile();
          }}
          onChange={(e) => {
            const file = e.target.files?.[0];
            setResult(null);
            clearFile();
            if (file) void readFile(file);
          }}
        />
        <FormInput
          label="Approval date"
          id="schedule-date"
          type="date"
          min={today}
          value={date}
          onChange={(e) => setDate(e.target.value)}
        />
        <button
          type="submit"
          disabled={disabled || !emails || !date || schedule.isPending}
          title={disabled ? READ_ONLY_TITLE : undefined}
          className={`${btnInk} whitespace-nowrap`}
        >
          {schedule.isPending ? "Scheduling…" : "Schedule"}
        </button>
      </form>
      {parsed && (
        <p className={meta} role="status">
          {"problem" in parsed
            ? parsed.problem
            : `${parsed.emails.length} ${parsed.emails.length === 1 ? "email" : "emails"}`}
        </p>
      )}
      {result && (
        <div className="space-y-2">
          <p className={meta} role="status">
            {result.scheduled} scheduled · {result.alreadyApproved} already
            approved · {result.notFound.length} no application
            {result.ineligible > 0 && ` · ${result.ineligible} not eligible`}
          </p>
          {result.notFound.length > 0 && (
            <ul aria-label="No application" className={`break-all ${meta}`}>
              {result.notFound.map((email) => (
                <li key={email}>{email}</li>
              ))}
            </ul>
          )}
          {result.differentAccount.length > 0 && (
            <>
              <p className={meta}>Different account email</p>
              <ul aria-label="Different account email" className="space-y-2">
                {result.differentAccount.map((row) => {
                  const approveOn = judges.find(
                    (j) => j.id === row.judgeId,
                  )?.approveOn;
                  return (
                    <li
                      key={row.judgeId}
                      className="flex flex-wrap items-center gap-3"
                    >
                      <span className={`break-all ${meta}`}>
                        {row.name || "No name"} · Account {row.accountEmail} ·
                        Application {row.applicationEmail}
                      </span>
                      {approveOn ? (
                        <span className={status("neutral")}>
                          Approves {shortDay(approveOn)}
                        </span>
                      ) : (
                        <button
                          type="button"
                          aria-label={`Schedule ${row.name || row.accountEmail}`}
                          disabled={disabled || !date || scheduleOne.isPending}
                          title={disabled ? READ_ONLY_TITLE : undefined}
                          onClick={() =>
                            scheduleOne.mutate({
                              hackathonId,
                              judgeIds: [row.judgeId],
                              date,
                            })
                          }
                          className={btnSecondary}
                        >
                          Schedule
                        </button>
                      )}
                    </li>
                  );
                })}
              </ul>
            </>
          )}
        </div>
      )}
    </section>
  );
}

const safeHref = (value: string) =>
  /^https?:\/\//i.test(value) ? value : null;

/** Everything the judge submitted, so an organizer reads it before approving. */
function JudgeDetails({
  judge,
  email,
  track,
  isLead,
  onSetAttendance,
  attendanceLocked,
}: JudgeDetailsProps) {
  const link = (value: string | undefined) => {
    if (!value) return null;
    const href = safeHref(value);
    return href ? (
      <a
        href={href}
        target="_blank"
        rel="noopener noreferrer"
        className={textLink}
      >
        {value}
      </a>
    ) : (
      value
    );
  };
  const rows: [string, React.ReactNode][] = [
    [
      "Email",
      email ? (
        <a href={`mailto:${email}`} className={textLink}>
          {email}
        </a>
      ) : null,
    ],
    ["Phone", judge.phone],
    ["Company", judge.company],
    ["Title", judge.title],
    ["Expertise", judge.specialty],
    ["Preferred track", track],
    ["Lead judge", isLead ? "Yes" : null],
    ["LinkedIn", link(judge.linkedinUrl)],
    ["GitHub", link(judge.githubUrl)],
    ["Previous judging experience", judge.previousExperience],
    ["Why they want to judge", judge.whyJudge],
    [
      "Dietary restrictions",
      judge.dietaryRestrictions?.length
        ? judge.dietaryRestrictions.join(", ")
        : null,
    ],
    ["Shirt size", judge.shirtSize],
    [
      "Attends in person",
      <span key="attends" className="flex flex-wrap items-center gap-2">
        {judge.canAttendInPerson == null ? (
          "Not asked"
        ) : judge.canAttendInPerson ? (
          "Yes"
        ) : (
          <span className="font-medium text-[var(--danger)]">No</span>
        )}
        {([true, false, null] as const).map((value) => (
          <button
            key={String(value)}
            type="button"
            disabled={
              attendanceLocked || (judge.canAttendInPerson ?? null) === value
            }
            title={attendanceLocked ? READ_ONLY_TITLE : undefined}
            onClick={() => onSetAttendance(value)}
            className={textLink}
          >
            {value === null ? "Clear" : value ? "Set Yes" : "Set No"}
          </button>
        ))}
      </span>,
    ],
    ["Applied", judge.createdAt && toDate(judge.createdAt).toLocaleString()],
  ];
  return (
    <dl className="grid gap-x-6 gap-y-3 pb-4 sm:grid-cols-2">
      {rows.map(([label, value]) => (
        <div key={label} className="min-w-0">
          <dt className={meta}>{label}</dt>
          <dd className="whitespace-pre-line break-words text-[15px] text-[var(--text-primary)]">
            {value || "Not given"}
          </dd>
        </div>
      ))}
    </dl>
  );
}

/**
 * The judge roster for one edition: who applied, who is approved, adding a
 * judge by email and removing one. Running judging itself (rooms, schedule,
 * results) is on /admin/judging.
 */
export function JudgesTab({
  hackathonId,
  hackathonName,
}: {
  hackathonId: string;
  hackathonName: string;
}) {
  const queryClient = useQueryClient();
  const readOnly = useReadOnly();
  const { data: portalContext } = usePortalContext();
  // judge.remove is super-admin only; other staff would only meet the refusal.
  const canRemove = portalContext?.role === "super_admin";

  const {
    data: judges,
    isLoading,
    isError,
    error: listError,
    refetch,
  } = useQuery(JudgeService.method.list, {
    hackathonId,
  });

  const [error, setError] = useState<string | null>(null);
  const [showAddForm, setShowAddForm] = useState(false);
  const [showSchedule, setShowSchedule] = useState(false);
  const [newJudgeEmail, setNewJudgeEmail] = useState("");
  const [linkCopied, setLinkCopied] = useState(false);
  const [filter, setFilter] = useState<StatusFilter>("all");
  const [openId, setOpenId] = useState<string | null>(null);

  const refresh = () => {
    void queryClient.invalidateQueries({
      queryKey: createConnectQueryKey({
        schema: JudgeService.method.list,
        input: { hackathonId },
        cardinality: undefined,
      }),
    });
    setError(null);
  };

  const createJudge = useMutation(JudgeService.method.create, {
    onSuccess: () => {
      refresh();
      setNewJudgeEmail("");
      setShowAddForm(false);
    },
    onError: (e) => setError(errorText(e)),
  });

  // Judges who applied through /judge/register arrive inactive; this is the
  // only thing that approves them.
  const setActive = useMutation(JudgeService.method.setActive, {
    onSuccess: refresh,
    onError: (e) => setError(errorText(e)),
  });

  // Cancels one judge's scheduled approval: the same call, with no date.
  const unschedule = useMutation(JudgeService.method.scheduleApprovals, {
    onSuccess: refresh,
    onError: (e) => setError(errorText(e)),
  });

  // Covers judges who answer the in-person question by email.
  const setAttendance = useMutation(JudgeService.method.setCanAttendInPerson, {
    onSuccess: refresh,
    onError: (e) => setError(errorText(e)),
  });

  // The registration desk by hand, for a judge with no phone to show a pass.
  const setCheckedIn = useMutation(JudgeService.method.setCheckedIn, {
    onSuccess: refresh,
    onError: (e) => setError(errorText(e)),
  });

  const removeJudge = useMutation(JudgeService.method.remove, {
    onSuccess: refresh,
    onError: (e) => setError(errorText(e)),
  });

  const applyLink =
    typeof window === "undefined"
      ? ""
      : `${window.location.origin}/judge/register?hackathonId=${hackathonId}`;

  if (isLoading) {
    return <Skeleton className="my-16 h-40" />;
  }

  if (isError) {
    return (
      <Alert className="my-16">
        {(listError ? errorText(listError) : "") ||
          "Could not load the judges."}{" "}
        <button type="button" onClick={() => refetch()} className={textLink}>
          Try again
        </button>
      </Alert>
    );
  }

  const roster = judges?.items ?? [];
  const approved = roster.filter((j) => j.isActive).length;
  const checkedIn = roster.filter((j) => j.isActive && j.checkedInAt).length;
  const unanswered = roster.filter((j) => j.canAttendInPerson == null).length;
  const unaccepted = roster.filter(
    (j) => j.isActive && !j.spotAcceptedAt,
  ).length;
  const shown = roster.filter((j) =>
    filter === "all"
      ? true
      : filter === "unanswered"
        ? j.canAttendInPerson == null
        : filter === "unaccepted"
          ? j.isActive && !j.spotAcceptedAt
          : filter === "approved"
            ? j.isActive
            : !j.isActive,
  );

  return (
    <div className="space-y-10">
      <section className="flex flex-col sm:flex-row justify-between items-start sm:items-end gap-4">
        <div>
          <h2 className={sectionTitle}>Judges</h2>
          <p className={`mt-2 ${meta}`}>
            {approved} approved · {checkedIn} checked in ·{" "}
            {roster.length - approved} waiting
          </p>
          <p className={`mt-1 max-w-xl ${meta}`}>
            Judges can&apos;t grade until checked in: scan their pass at the
            check-in desk, or use Check in below. Guest judges aren&apos;t
            listed.
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-3">
          <Link href={`/admin/judging/${hackathonId}`} className={textLink}>
            Run judging
          </Link>
          <button
            type="button"
            disabled={shown.length === 0}
            onClick={() =>
              downloadBlob(
                new Blob([judgesCsv(shown, hackathonId)], {
                  type: "text/csv;charset=utf-8;",
                }),
                `${hackathonName.replace(/[^a-z0-9]/gi, "_").toLowerCase()}_judges.csv`,
              )
            }
            className={btnSecondary}
          >
            <Download size={16} strokeWidth={1.75} aria-hidden="true" /> Export
            CSV
          </button>
          <button
            type="button"
            onClick={() => setShowSchedule(!showSchedule)}
            aria-expanded={showSchedule}
            disabled={readOnly}
            title={readOnly ? READ_ONLY_TITLE : undefined}
            className={btnSecondary}
          >
            <CalendarClock size={16} strokeWidth={1.75} aria-hidden="true" />{" "}
            Schedule approvals
          </button>
          <button
            type="button"
            onClick={() => setShowAddForm(!showAddForm)}
            aria-expanded={showAddForm}
            disabled={readOnly}
            title={readOnly ? READ_ONLY_TITLE : undefined}
            className={btnSecondary}
          >
            <UserPlus size={16} strokeWidth={1.75} aria-hidden="true" /> Add
            judge
          </button>
        </div>
      </section>

      {error && (
        <Alert rule>{error}</Alert>
      )}

      {showSchedule && (
        <ScheduleApprovals
          key={hackathonId}
          hackathonId={hackathonId}
          judges={roster}
          disabled={readOnly}
          onScheduled={refresh}
          onError={setError}
        />
      )}

      {showAddForm && (
        <section className="space-y-4 border-y border-[var(--border-subtle)] py-6">
          <form
            className="grid gap-4 sm:grid-cols-[1fr_auto] items-end"
            onSubmit={(e) => {
              e.preventDefault();
              if (!newJudgeEmail.trim()) return;
              setError(null);
              createJudge.mutate({ email: newJudgeEmail.trim(), hackathonId });
            }}
          >
            <FormInput
              label="Email"
              id="new-judge-email"
              type="email"
              autoComplete="off"
              spellCheck={false}
              value={newJudgeEmail}
              onChange={(e) => setNewJudgeEmail(e.target.value)}
              placeholder="judge@company.com"
            />
            <button
              type="submit"
              disabled={readOnly || !newJudgeEmail.trim() || createJudge.isPending}
              title={readOnly ? READ_ONLY_TITLE : undefined}
              className={`${btnInk} whitespace-nowrap`}
            >
              {createJudge.isPending ? "Adding…" : "Add judge"}
            </button>
          </form>
          <p className={meta}>
            They must have signed in once. Added judges are approved right away.
          </p>
          <div className="flex flex-col sm:flex-row sm:items-center gap-3 pt-4 border-t border-[var(--border-subtle)]">
            <p className={`flex-1 ${meta}`}>Or send the application link.</p>
            <button
              type="button"
              onClick={() => {
                // writeText rejects when the page lacks clipboard permission,
                // and an organiser must still be able to read the link.
                const copyFailed = `Couldn't copy. The link is ${applyLink}`;
                const fail = () => setError(copyFailed);
                if (!navigator.clipboard) return fail();
                void navigator.clipboard.writeText(applyLink).then(() => {
                  // Clear an earlier copy failure, but not some other error.
                  setError((current) =>
                    current === copyFailed ? null : current,
                  );
                  setLinkCopied(true);
                  setTimeout(() => setLinkCopied(false), 2000);
                }, fail);
              }}
              className={btnSecondary}
            >
              <Copy size={16} strokeWidth={1.75} aria-hidden="true" />
              {linkCopied ? "Copied" : "Copy apply link"}
            </button>
          </div>
        </section>
      )}

      <section className={sectionRule}>
        {roster.length === 0 ? (
          <EmptyState>No judges yet</EmptyState>
        ) : (
          <>
          <div
            role="group"
            aria-label="Filter judges"
            className="mb-4 flex flex-wrap gap-2"
          >
            {[...FILTERS, UNANSWERED, UNACCEPTED].map((f) => (
              <button
                key={f.value}
                type="button"
                aria-pressed={filter === f.value}
                onClick={() => setFilter(f.value)}
                className={filter === f.value ? btnInk : btnSecondary}
              >
                {f.label}
                {f.value === "unanswered" ? ` (${unanswered})` : ""}
                {f.value === "unaccepted" ? ` (${unaccepted})` : ""}
              </button>
            ))}
          </div>
          {shown.length === 0 && (
            <EmptyState>No judges match this filter.</EmptyState>
          )}
          <ul className="border-t border-[var(--border-subtle)]">
            {shown.map((judge) => {
              const application = judge.assignments.find(
                (a) => a.hackathon?.id === hackathonId,
              );
              const name =
                judge.user?.name || judge.name || judge.user?.email || "Unnamed judge";
              const isOpen = openId === judge.id;
              return (
                <li
                  key={judge.id}
                  className="border-b border-[var(--border-subtle)]"
                >
                  <div className="flex flex-col sm:flex-row sm:items-center gap-4 py-4">
                    <div className="flex items-center gap-3 flex-1 min-w-0">
                      <Image
                        unoptimized
                        src={judge.user?.image || "/avatars/default.svg"}
                        alt=""
                        width={36}
                        height={36}
                        className="rounded-full bg-[var(--bg-secondary)] shrink-0"
                      />
                      <div className="min-w-0">
                        <p className={`${itemTitle} truncate`}>
                          {name}
                        </p>
                        <p className={`truncate ${meta}`}>
                          {[
                            judge.user?.email ?? judge.email,
                            application?.track
                              ? `Prefers ${application.track}`
                              : null,
                          ]
                            .filter(Boolean)
                            .join(" · ")}
                        </p>
                      </div>
                    </div>
                    <div className="flex flex-wrap items-center gap-x-4 gap-y-2 sm:shrink-0">
                      <span className="flex items-center gap-4 sm:min-w-56">
                        <span
                          className={`${status(judge.isActive ? "success" : "warning")} whitespace-nowrap`}
                        >
                          {judge.isActive ? "Approved" : "Waiting"}
                        </span>
                        {!judge.isActive && judge.approveOn && (
                          <span
                            className={`${status("neutral")} whitespace-nowrap`}
                          >
                            Approves {shortDay(judge.approveOn)}
                          </span>
                        )}
                        {judge.isActive && (
                          <span
                            className={`${status(judge.checkedInAt ? "success" : "neutral")} whitespace-nowrap`}
                          >
                            {judge.checkedInAt
                              ? "Checked in"
                              : "Not checked in"}
                          </span>
                        )}
                        {judge.isActive && (
                          <span
                            className={`${status(spot(judge).tone)} whitespace-nowrap`}
                          >
                            {spot(judge).label}
                          </span>
                        )}
                      </span>
                      <button
                        type="button"
                        aria-expanded={isOpen}
                        onClick={() => setOpenId(isOpen ? null : judge.id)}
                        className={btnSecondary}
                      >
                        Details
                        <ChevronDown
                          size={16}
                          strokeWidth={1.75}
                          aria-hidden="true"
                          className={isOpen ? "rotate-180" : undefined}
                        />
                      </button>
                      {judge.isActive && (
                        <button
                          type="button"
                          disabled={readOnly || setCheckedIn.isPending}
                          title={readOnly ? READ_ONLY_TITLE : undefined}
                          onClick={() =>
                            setCheckedIn.mutate({
                              hackathonId,
                              judgeId: judge.id,
                              checkedIn: !judge.checkedInAt,
                            })
                          }
                          className={btnSecondary}
                        >
                          {judge.checkedInAt ? "Undo check-in" : "Check in"}
                        </button>
                      )}
                      <button
                        type="button"
                        disabled={readOnly || setActive.isPending}
                        title={readOnly ? READ_ONLY_TITLE : undefined}
                        onClick={async () => {
                          if (
                            !judge.isActive &&
                            judge.canAttendInPerson !== true &&
                            !(await confirmDialog(
                              judge.canAttendInPerson === false
                                ? `Approve ${name}? They said they can't attend in person.`
                                : `Approve ${name}? They haven't said whether they can attend in person.`,
                            ))
                          )
                            return;
                          setActive.mutate({
                            judgeId: judge.id,
                            isActive: !judge.isActive,
                          });
                        }}
                        className={btnSecondary}
                      >
                        {judge.isActive ? "Suspend" : "Approve"}
                      </button>
                      {!judge.isActive && judge.approveOn && (
                        <button
                          type="button"
                          disabled={readOnly || unschedule.isPending}
                          title={readOnly ? READ_ONLY_TITLE : undefined}
                          onClick={() =>
                            unschedule.mutate({
                              hackathonId,
                              judgeIds: [judge.id],
                              date: "",
                            })
                          }
                          className={btnSecondary}
                        >
                          Cancel schedule
                        </button>
                      )}
                      <button
                        type="button"
                        disabled={
                          readOnly || !canRemove || removeJudge.isPending
                        }
                        title={
                          readOnly
                            ? READ_ONLY_TITLE
                            : !canRemove
                              ? "Only a super admin can remove a judge. Suspend them instead."
                              : undefined
                        }
                        onClick={async () => {
                          if (
                            !(await confirmDialog(
                              `Remove ${name} from this edition's judges? Their application is deleted.`,
                            ))
                          )
                            return;
                          removeJudge.mutate({ judgeId: judge.id });
                        }}
                        className={btnDanger}
                      >
                        Remove
                      </button>
                    </div>
                  </div>
                  {isOpen && (
                    <JudgeDetails
                      judge={judge}
                      email={judge.user?.email ?? judge.email}
                      track={application?.track}
                      isLead={application?.isLead}
                      attendanceLocked={readOnly || setAttendance.isPending}
                      onSetAttendance={(canAttendInPerson) =>
                        setAttendance.mutate({
                          judgeId: judge.id,
                          canAttendInPerson: canAttendInPerson ?? undefined,
                        })
                      }
                    />
                  )}
                </li>
              );
            })}
          </ul>
          </>
        )}
      </section>
    </div>
  );
}
