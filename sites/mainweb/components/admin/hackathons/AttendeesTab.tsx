"use client";

import React, { useState } from "react";
import Image from "next/image";
import { trpc } from "@/lib/trpc";
import { csvCell } from "@/lib/csv";
import { downloadBlob } from "@/components/admin/download-blob";
import { foodGroupByKey } from "@query/api/discord-config";
import { READ_ONLY_TITLE, useReadOnly } from "@/lib/use-portal-context";
import {
  ChevronDown,
  ChevronUp,
  ExternalLink,
  Download,
} from "lucide-react";
import { Alert } from "@query/ui/Alert";
import {
  body,
  btnDanger,
  btnPrimary,
  btnSecondary,
  input,
  meta,
  sectionRule,
  sectionTitle,
  status as statusPill,
  textLink,
} from "@query/ui/classes";
/**
 * Recipients per request, shared with the server so the chunk size and the
 * procedure's cap cannot drift — a chunk larger than the cap fails every send
 * on input validation.
 */
import { MASS_EMAIL_BATCH } from "@query/api/email-limits";

/** Rows per page. Each row carries the columns the expanded detail view draws
 *  (see adminGetAttendees), so the roster is also kept small by row count. */
const PAGE_SIZE = 50;

const NO_SCHOOL = "No school given";

/** School is typed free text, so a dropdown option's label is the most common
 *  spelling of a group and can change under a pick. Compared folded, as the
 *  server groups them: its edge-whitespace set is the one String.trim strips
 *  (EDGE_WHITESPACE, kept equal by a test). */
const sameSchool = (a: string, b: string) =>
  a.trim().toLowerCase() === b.trim().toLowerCase();

import { RegistrationControls } from "./RegistrationControls";
import { AcceptanceWaves } from "./AcceptanceWaves";
import { AttendeeStats } from "./AttendeeStats";
import { StatusBadge } from "@/components/hackathon/StatusBadge";
import { useDebounced } from "./points/use-debounced";
import type { HackathonStatus, ParticipantStatus } from "@query/db/constants";
import { venueFormat } from "@/lib/venue-time";
import { useIsClient } from "@/lib/use-is-client";
import { confirmDialog } from "@query/ui/ConfirmDialog";
import { useEmailLimitDialog } from "@query/ui/EmailLimitDialog";
import { SendProgress } from "@/components/admin/SendProgress";

// What toLocaleString() prints in en-US, on the venue's clock.
const DATE_TIME = { year: "numeric", month: "numeric", day: "numeric", hour: "numeric", minute: "2-digit", second: "2-digit" } as const;

const yesNoCell = (v: boolean | null) =>
  v == null ? "Not asked" : v ? "Yes" : "No";

const detailLabel = "text-[13px] font-medium text-[var(--text-subtle)] mb-1";
const detailValue = "text-sm text-[var(--text-primary)]";
const detailQuote =
  "border-l-2 border-[var(--border-medium)] pl-3 text-sm text-[var(--text-muted)] whitespace-pre-wrap leading-relaxed";

/** A label over a value in the expanded row. */
function Detail({
  label,
  className = detailValue,
  children,
}: {
  label: string;
  className?: string;
  children: React.ReactNode;
}) {
  return (
    <div>
      <p className={detailLabel}>{label}</p>
      <p className={className}>{children}</p>
    </div>
  );
}

export function AttendeesTab({
  hackathonId,
  hackathonName,
  status,
}: {
  hackathonId: string;
  hackathonName: string;
  status: HackathonStatus;
}) {
  const utils = trpc.useUtils();
  const readOnly = useReadOnly();
  const isClient = useIsClient();

  const [page, setPage] = useState(0);
  const [searchQuery, setSearchQuery] = useState("");
  const [statusFilter, setStatusFilter] = useState<"all" | ParticipantStatus>(
    "all",
  );
  // Accepted and silent: the seats worth chasing before the event.
  const [unconfirmedOnly, setUnconfirmedOnly] = useState(false);
  // One college at a time; "" is the applicants who gave none.
  const [schoolFilter, setSchoolFilter] = useState<string | null>(null);

  // Typing straight into the query would fire a request per keystroke against
  // a table this size. 300ms is below the point where the list feels detached
  // from the box.
  const debouncedSearch = useDebounced(searchQuery, 300);

  // Everything but the college, which is what the dropdown counts under: the
  // other colleges stay listed while one is picked.
  const baseFilter = {
    hackathonId,
    search: debouncedSearch.trim() || undefined,
    status: statusFilter === "all" ? undefined : statusFilter,
    unconfirmedOnly: unconfirmedOnly || undefined,
  };
  // What the list, select-all and the CSV all send, so they cannot disagree.
  const filter = { ...baseFilter, school: schoolFilter ?? undefined };

  const query = {
    ...filter,
    limit: PAGE_SIZE,
    offset: page * PAGE_SIZE,
  };

  const { data, isLoading, isFetching, isError, error, refetch } =
    trpc.hackathon.adminGetAttendees.useQuery(query, {
      // Keeps the current page on screen while the next one loads, instead of
      // dropping back to the skeleton on every page turn or filter change.
      placeholderData: (previous) => previous,
    });

  // Stat tiles come from the aggregate, not from counting the rows on screen.
  // Counting a page would report "12 pending" when 400 are.
  const { data: analytics } = trpc.hackathon.analytics.useQuery({ hackathonId });
  // Parent already fetched getById with the route slug; this UUID query
  // misses that cache. Until it returns, fall back to the status the
  // dashboard already has so announced editions don't flash the empty queue.
  const { data: hackathon } = trpc.hackathon.getById.useQuery({
    id: hackathonId,
  });
  const announced = (hackathon?.status ?? status) === "announced";
  const { data: interestRows, isLoading: interestLoading } =
    trpc.hackathon.listInterest.useQuery(
      { hackathonId },
      { enabled: announced },
    );
  const { data: schools } = trpc.hackathon.adminApplicantSchools.useQuery(
    baseFilter,
    { enabled: !announced, placeholderData: (previous) => previous },
  );

  const attendees = data?.attendees;

  const updateStatus = trpc.hackathon.updateParticipantStatus.useMutation({
    onSuccess: (_result, variables) => {
      // Patch the row that changed rather than refetching the page. An
      // organiser working through a queue of applications triggers this on
      // every click.
      utils.hackathon.adminGetAttendees.setData(query, (previous) =>
        previous
          ? {
              ...previous,
              attendees: previous.attendees.map((a) =>
                a.id === variables.participantId
                  ? { ...a, registrationStatus: variables.status }
                  : a,
              ),
            }
          : previous,
      );
      // Under a status filter the counts move with the status.
      utils.hackathon.adminApplicantSchools.invalidate();
      utils.hackathon.analytics.invalidate({ hackathonId });
      utils.hackathon.getById.invalidate({ id: hackathonId });
      utils.hackathon.listAll.invalidate();
      utils.hackathon.waveStatus.invalidate({ hackathonId });
    },
    // Same reasoning as the batch mutation below. This is the action an
    // organiser repeats 2000 times; a rate-limit or NOT_FOUND leaves the badge
    // on "pending", which looks exactly like a missed click — so those
    // applicants are never approved and never emailed.
    onError: (error) => setBulkError(error.message),
  });

  const batchUpdateStatus =
    trpc.hackathon.batchUpdateParticipantStatus.useMutation({
      onSuccess: () => {
        // A bulk action can move rows out of the current filter, so unlike the
        // single-row path this genuinely has to refetch the page.
        utils.hackathon.adminGetAttendees.invalidate();
        utils.hackathon.adminApplicantSchools.invalidate();
        utils.hackathon.analytics.invalidate({ hackathonId });
        utils.hackathon.getById.invalidate({ id: hackathonId });
        utils.hackathon.listAll.invalidate();
        utils.hackathon.waveStatus.invalidate({ hackathonId });
        setSelectedIds(new Set());
        setBulkError(null);
      },
      // Without this a rejected batch looks identical to a successful one: the
      // selection stays highlighted and nothing on screen changes. An organiser
      // working through 2000 applications has no way to tell.
      onError: (error) => setBulkError(error.message),
    });

  const [expandedRow, setExpandedRow] = useState<string | null>(null);
  const toggleExpanded = (id: string) =>
    setExpandedRow(expandedRow === id ? null : id);
  const [selectedIds, setSelectedIds] = useState<Set<string>>(new Set());
  const [bulkError, setBulkError] = useState<string | null>(null);
  const [emailProgress, setEmailProgress] = useState<string | null>(null);
  /** How far a running mass send has got; null when none is running. */
  const [sendRun, setSendRun] = useState<{ done: number; total: number } | null>(
    null,
  );
  const [emailSending, setEmailSending] = useState(false);
  const emailLimit = useEmailLimitDialog();
  const [exporting, setExporting] = useState(false);
  /** True once the selection covers every matching row, not just this page. */
  const [selectedAllMatching, setSelectedAllMatching] = useState(false);

  const massAccept = trpc.hackathon.sendMassAcceptanceEmails.useMutation();

  const stats = {
    total: analytics?.totalRegistrations ?? 0,
    pending: analytics?.statusBreakdown.pending ?? 0,
    approved: analytics?.statusBreakdown.approved ?? 0,
    rejected: analytics?.statusBreakdown.rejected ?? 0,
    waitlisted: analytics?.statusBreakdown.waitlisted ?? 0,
    checked_in: analytics?.statusBreakdown.checked_in ?? 0,
  };

  if (isLoading)
    return <p className={`py-16 ${body}`}>Loading registrations…</p>;

  // Without this a failed fetch renders as "No matching registrations.".
  if (isError && !data)
    return (
      <div className="flex flex-col items-start gap-4 py-8">
        <p className="border-l-2 border-[var(--danger)] pl-3 text-[15px] text-[var(--danger)]">
          Couldn&apos;t load registrations. {error.message}
        </p>
        <button
          type="button"
          onClick={() => refetch()}
          className={btnSecondary}
        >
          Try again
        </button>
      </div>
    );

  // Already filtered and paged by the database.
  const filteredAttendees = attendees ?? [];
  const matching = data?.matching ?? 0;
  const pageCount = Math.max(1, Math.ceil(matching / PAGE_SIZE));

  /**
   * Exports every row matching the current filter, not just the page on
   * screen. Fetched on demand through its own endpoint so the bulk-PII read
   * happens exactly when an organiser asks for it.
   */
  const exportToCSV = async () => {
    setExporting(true);
    let all: Awaited<
      ReturnType<typeof utils.hackathon.exportAttendees.fetch>
    >;
    try {
      all = await utils.hackathon.exportAttendees.fetch(filter);
    } catch (error) {
      setBulkError(error instanceof Error ? error.message : "Export failed");
      setExporting(false);
      return;
    }
    setExporting(false);

    if (all.length === 0) return;
    const headers = [
      "Name",
      "Email",
      "Status",
      "Team",
      "School",
      "Major",
      "Grad Year",
      "Why Attend",
      "GT Student",
      "DS@GT Member",
      "Attended Hacklytics Before",
      "US Citizen",
      "Travel Reimbursement",
      "Travel From City",
      "Travel From State",
      "Travel From Country",
      "Travel Distance",
      "Travel Method",
      "Tech Journey",
      "Helpful Feedback",
      "Track Interest",
      "Dream Build",
      "Referral Source",
      "Ramadan Fasting",
      "Anything Else",
      "Favorite Flower",
      "Favorite Snack",
      "Excitement (1-10)",
      "Shirt Size",
      "Dietary Restrictions",
      "Emergency Contact",
      "Emergency Phone",
      "Discord",
      "Food Group",
      "Ramadan Role",
      "Registered At",
    ];
    // Every cell goes through csvCell: names, schools and answers are typed
    // by applicants, and a leading = + - @ would run as a formula in Excel.
    const rows = all.map((a) => [
      `${a.firstName || ""} ${a.lastName || ""}`,
      a.user?.email || "Unknown",
      a.registrationStatus,
      a.team?.name || "No Team",
      a.school || "",
      a.major || "",
      a.graduationYear || "",
      a.whyAttend || "",
      yesNoCell(a.isGtStudent),
      yesNoCell(a.isDsgtMember),
      yesNoCell(a.attendedHacklyticsBefore),
      a.usCitizen ?? "",
      yesNoCell(a.travelReimbursement),
      a.travelFromCity ?? "",
      a.travelFromState ?? "",
      a.travelFromCountry ?? "",
      a.travelDistance ?? "",
      a.travelMethod ?? "",
      a.techJourney ?? "",
      a.helpfulFeedback ?? "",
      a.trackInterest ?? "",
      a.dreamBuild ?? "",
      a.referralSource ?? "",
      a.ramadanFasting ?? "",
      a.anythingElse ?? "",
      a.favoriteFlower ?? "",
      a.favoriteSnack ?? "",
      a.excitement ?? "",
      a.shirtSize || "None",
      (a.dietaryRestrictions || []).join(", ") || "None",
      a.emergencyContact || "",
      a.emergencyPhone || "",
      a.discordUsername ?? "",
      foodGroupByKey(a.foodGroup)?.name ?? "",
      yesNoCell(a.ramadanRoleOptIn),
      new Date(a.registeredAt).toISOString(),
    ]);
    const csvContent = [
      headers.map(csvCell).join(","),
      ...rows.map((r) => r.map(csvCell).join(",")),
    ].join("\n");
    downloadBlob(
      new Blob([csvContent], { type: "text/csv;charset=utf-8;" }),
      `${hackathonName.replace(/[^a-z0-9]/gi, "_").toLowerCase()}_attendees.csv`,
    );
  };

  const handleStatusUpdate = (
    participantId: string,
    newStatus: ParticipantStatus,
  ) => {
    // Clear the last failure so a stale "seats left" message does not sit
    // above a row that has since gone through.
    setBulkError(null);
    updateStatus.mutate({ hackathonId, participantId, status: newStatus });
  };

  const handleBulkAction = (newStatus: ParticipantStatus) => {
    setBulkError(null);
    batchUpdateStatus.mutate({
      hackathonId,
      participantIds: Array.from(selectedIds),
      status: newStatus,
    });
  };

  // Accepting moves rows between filters and changes seat counts, the wave
  // tally and the Emailed column, so it refetches rather than patching a row.
  const refreshAfterAccept = () => {
    utils.hackathon.adminGetAttendees.invalidate();
    utils.hackathon.adminApplicantSchools.invalidate();
    utils.hackathon.analytics.invalidate({ hackathonId });
    utils.hackathon.getById.invalidate({ id: hackathonId });
    utils.hackathon.listAll.invalidate();
    utils.hackathon.waveStatus.invalidate({ hackathonId });
  };

  /**
   * Approve the selection and mail each of them, in server-sized batches.
   *
   * Sequential on purpose: this is thousands of SMTP sends against one
   * provider, and firing the batches concurrently is how you get rate-limited
   * halfway through your acceptance list. Progress is reported per batch
   * because the whole run takes minutes.
   */
  const handleMassAccept = async () => {
    const ids = Array.from(selectedIds);
    if (
      !await confirmDialog(
        `Approve ${ids.length} applicant(s) and send each an acceptance email?\n\nAcceptance emails cannot be unsent.`,
      )
    )
      return;

    setBulkError(null);
    setEmailProgress(null);
    setEmailSending(true);
    let approved = 0;
    let emailed = 0;
    let failed = 0;
    let notEmailed = 0;
    let reached = 0;
    let limited = false;

    for (let i = 0; i < ids.length; i += MASS_EMAIL_BATCH) {
      const chunk = ids.slice(i, i + MASS_EMAIL_BATCH);
      setSendRun({ done: i, total: ids.length });
      try {
        const result = await massAccept.mutateAsync({
          hackathonId,
          participantIds: chunk,
        });
        approved += result.approved;
        emailed += result.emailed;
        failed += result.failedEmails.length;
        notEmailed += result.notEmailed;
        reached = i + chunk.length;
        // The mail account is out of quota: every batch after this one would
        // fail the same way, so stop here. The server left the people it did
        // not reach unmarked, so a run later mails exactly them.
        if (result.limited) {
          limited = true;
          break;
        }
      } catch (error) {
        // Stop rather than continue: whatever broke this batch — a timeout, a
        // provider limit — will break the next one too, and every extra
        // attempt costs the organiser minutes they do not have.
        setBulkError(
          error instanceof Error ? error.message : "Mass accept failed",
        );
        break;
      }
    }

    setSendRun(null);
    if (limited) emailLimit.show();
    const notStarted = ids.length - reached;
    setEmailProgress(
      limited
        ? `Paused at the email limit. Approved ${approved} and emailed ${emailed}. ${notEmailed} approved but not emailed yet${notStarted > 0 ? `, and ${notStarted} not started` : ""}. In an hour, select the approved applicants and use Accept and email again. Anyone already emailed is skipped.`
        : `Approved ${approved}. Emailed ${emailed}.${failed > 0 ? ` ${failed} could not be delivered.` : ""}`,
    );
    setEmailSending(false);
    setSelectedIds(new Set());
    refreshAfterAccept();
  };

  /**
   * Accept one applicant and mail them: the bulk call with a single id, so the
   * row button tells the hacker the same way "Accept and email" does. Safe to
   * repeat on somebody already approved — the server skips anyone whose
   * acceptanceEmailSentAt is set, so it only sends the mail they have not had.
   */
  const handleAcceptAndEmail = async (participantId: string, email?: string) => {
    if (
      !await confirmDialog(
        `Approve ${email ?? "this applicant"} and send an acceptance email?\n\nAcceptance emails cannot be unsent.`,
      )
    )
      return;

    setBulkError(null);
    setEmailProgress(null);
    setEmailSending(true);
    try {
      const result = await massAccept.mutateAsync({
        hackathonId,
        participantIds: [participantId],
      });
      setEmailProgress(result.message);
      if (result.limited) emailLimit.show();
    } catch (error) {
      setBulkError(error instanceof Error ? error.message : "Accept failed");
    }
    setEmailSending(false);
    refreshAfterAccept();
  };

  const toggleSelect = (id: string) => {
    const next = new Set(selectedIds);
    if (next.has(id)) next.delete(id);
    else next.add(id);
    setSelectedIds(next);
  };

  const pageFullySelected =
    filteredAttendees.length > 0 &&
    filteredAttendees.every((a) => selectedIds.has(a.id));

  const selectAllVisible = () => {
    if (pageFullySelected) {
      setSelectedIds(new Set());
      setSelectedAllMatching(false);
    } else {
      setSelectedIds(new Set(filteredAttendees.map((a) => a.id)));
    }
  };

  /**
   * Extends the selection past the current page to everything matching the
   * filter.
   *
   * The ids are fetched rather than inferred: the mutation stays id-based, so
   * the set is fixed at the moment the organiser chose it and cannot quietly
   * grow if somebody registers while they are reading the confirmation.
   */
  const selectAllMatching = async () => {
    setBulkError(null);
    try {
      const ids = await utils.hackathon.adminGetAttendeeIds.fetch(filter);
      setSelectedIds(new Set(ids));
      setSelectedAllMatching(true);
    } catch (error) {
      setBulkError(
        error instanceof Error ? error.message : "Could not select all",
      );
    }
  };

  // Both of these change which rows match, so the current page number stops
  // meaning anything — landing on page 8 of a 2-page result shows nothing.
  const changeFilter = (next: "all" | ParticipantStatus) => {
    setStatusFilter(next);
    setUnconfirmedOnly(false);
    setPage(0);
    setSelectedIds(new Set());
    setSelectedAllMatching(false);
  };

  // Implies approved, so it replaces the status tile filter rather than
  // stacking on it: "pending" and "unconfirmed" together can only be empty.
  const toggleUnconfirmed = () => {
    setUnconfirmedOnly(!unconfirmedOnly);
    setStatusFilter("all");
    setPage(0);
    setSelectedIds(new Set());
    setSelectedAllMatching(false);
  };

  /**
   * Turning the page drops the selection.
   *
   * Ids from page 1 surviving onto page 2 is how "Reject all" rejects fifty
   * people the organiser is not looking at: the rows on screen render
   * unchecked while the bar still reads "50 selected". A selection that spans
   * the whole roster is made explicitly through the banner instead, which says
   * so in words.
   */
  const goToPage = (next: number) => {
    setPage(Math.max(0, Math.min(pageCount - 1, next)));
    if (!selectedAllMatching) {
      setSelectedIds(new Set());
    }
  };

  const changeSearch = (next: string) => {
    setSearchQuery(next);
    setPage(0);
    // A selection made under the old filter no longer means what its banner
    // says, so it is dropped rather than silently re-labelled.
    setSelectedIds(new Set());
    setSelectedAllMatching(false);
  };

  const changeSchool = (next: string | null) => {
    setSchoolFilter(next);
    setPage(0);
    setSelectedIds(new Set());
    setSelectedAllMatching(false);
  };

  const isPickedSchool = (school: string) =>
    schoolFilter !== null && sameSchool(school, schoolFilter);
  // A picked college whose last applicant just left the counts (a search, a
  // status) stays on screen at zero, or the filter would have no way off.
  const counted = schools ?? [];
  const schoolRows =
    schoolFilter !== null && !counted.some((row) => isPickedSchool(row.school))
      ? [...counted, { school: schoolFilter, count: 0 }]
      : counted;
  // Options are addressed by position, since the labels are free text and
  // "" (no school) cannot also stand for "All colleges".
  const pickedSchool = schoolRows.findIndex((row) => isPickedSchool(row.school));

  const th = "px-3 py-2.5 text-[13px] font-medium text-[var(--text-subtle)]";
  const rowAction =
    "rounded-[var(--radius-sm)] border border-[var(--border-medium)] px-2.5 py-1 text-[13px] font-semibold text-[var(--text-primary)] hover:border-[var(--border-hover)] hover:bg-[var(--bg-primary)] transition-colors disabled:opacity-50 disabled:cursor-not-allowed focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent";
  const rowActionPrimary =
    "rounded-[var(--radius-sm)] bg-accent px-2.5 py-1 text-[13px] font-semibold text-[var(--text-on-accent)] hover:bg-[var(--accent-hover)] transition-colors disabled:opacity-50 disabled:cursor-not-allowed focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent";
  const rowActionDanger =
    "rounded-[var(--radius-sm)] border border-[var(--danger)]/40 px-2.5 py-1 text-[13px] font-semibold text-[var(--danger)] hover:bg-[var(--danger-glow)] transition-colors disabled:opacity-50 disabled:cursor-not-allowed focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent";
  const detailGroup =
    "border-t border-[var(--border-subtle)] pt-3 text-[13px] font-semibold text-[var(--text-primary)]";

  return (
    <div className="space-y-8">
      {emailLimit.dialog}
      {/* Its deadline and inputs are in the organiser's own time zone, which
          the server does not know: drawn after hydration so both agree. */}
      {isClient && (
        <RegistrationControls hackathonId={hackathonId} status={status} />
      )}

      {announced ? (
        <section className={sectionRule}>
          <h2 className={sectionTitle}>Interest list</h2>
          <p className={`mt-1 mb-6 max-w-2xl ${body}`}>
            People who asked to be told when{" "}
            <span className="text-[var(--text-primary)]">{hackathonName}</span>{" "}
            opens. This is not an application queue; opening registration lets
            them apply.
          </p>
          {interestLoading ? (
            <p className={body}>Loading this edition&apos;s list…</p>
          ) : (interestRows?.length ?? 0) === 0 ? (
            <p className={body}>
              Nobody has joined this edition yet. The public form writes here.
            </p>
          ) : (
            <div className="overflow-x-auto">
              <table className="w-full text-left text-sm">
                <thead>
                  <tr className="border-b border-[var(--border-subtle)]">
                    <th className={`${th} pl-0`}>Name</th>
                    <th className={th}>Email</th>
                    <th className={th}>School</th>
                    <th className={th}>Country</th>
                    <th className={`${th} text-right`}>Grad year</th>
                    <th className={th}>Experience</th>
                  </tr>
                </thead>
                <tbody className="text-[var(--text-muted)]">
                  {interestRows?.map((row) => (
                    <tr
                      key={row.userId}
                      className="border-b border-[var(--border-subtle)] hover:bg-[var(--bg-secondary)] transition-colors"
                    >
                      <td className="py-2.5 pr-3 text-[var(--text-primary)]">
                        {row.name ?? "—"}
                      </td>
                      <td className="px-3 py-2.5">{row.email}</td>
                      <td className="px-3 py-2.5">{row.school ?? "—"}</td>
                      <td className="px-3 py-2.5">{row.country ?? "—"}</td>
                      <td className="px-3 py-2.5 text-right tabular-nums">
                        {row.graduationYear ?? "—"}
                      </td>
                      <td className="px-3 py-2.5">{row.experience ?? "—"}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </section>
      ) : (
        <>
      <AcceptanceWaves hackathonId={hackathonId} />

      <AttendeeStats
        stats={stats}
        statusFilter={statusFilter}
        onFilterChange={changeFilter}
      />

      <div className={`flex flex-col sm:flex-row justify-between items-start sm:items-end gap-4 ${sectionRule}`}>
        <div>
          <h2 className={sectionTitle}>Applications</h2>
          <p className={`mt-1 tabular-nums ${meta}`}>
            {matching === 0
              ? "No matching registrations."
              : `Showing ${page * PAGE_SIZE + 1}-${page * PAGE_SIZE + filteredAttendees.length} of ${matching}`}
            {schoolFilter !== null && ` · ${schoolFilter || NO_SCHOOL}`}
            {isFetching && " · updating…"}
          </p>
        </div>
        <button
          type="button"
          onClick={exportToCSV}
          disabled={exporting}
          className={btnSecondary}
        >
          <Download size={16} strokeWidth={1.75} aria-hidden="true" />
          {exporting ? "Exporting…" : "Export CSV"}
        </button>
      </div>

      {selectedIds.size > 0 && (
        <div className="flex flex-wrap items-center gap-3 border-y border-[var(--border-subtle)] py-3">
          <span className="mr-1 text-[15px] font-semibold tabular-nums text-[var(--text-primary)]">
            {selectedIds.size} selected
          </span>
          <button
            type="button"
            onClick={handleMassAccept}
            disabled={readOnly || emailSending || batchUpdateStatus.isPending}
            title={readOnly ? READ_ONLY_TITLE : undefined}
            className={btnPrimary}
          >
            {emailSending ? "Sending…" : "Accept and email"}
          </button>
          <button
            type="button"
            onClick={() => handleBulkAction("approved")}
            disabled={readOnly || batchUpdateStatus.isPending}
            title={
              readOnly
                ? READ_ONLY_TITLE
                : "Sets the status only. No email is sent; use Accept and email to notify."
            }
            className={btnSecondary}
          >
            Approve without email
          </button>
          <button
            type="button"
            onClick={() => handleBulkAction("waitlisted")}
            disabled={readOnly || batchUpdateStatus.isPending}
            title={readOnly ? READ_ONLY_TITLE : undefined}
            className={btnSecondary}
          >
            Waitlist
          </button>
          <button
            type="button"
            onClick={() => handleBulkAction("rejected")}
            disabled={readOnly || batchUpdateStatus.isPending}
            title={readOnly ? READ_ONLY_TITLE : undefined}
            className={btnDanger}
          >
            Reject
          </button>
        </div>
      )}

      {/* Without this, "select all" silently means "select this page" and a
          bulk approve covers 50 of 2000 while reporting success. */}
      {pageFullySelected && matching > filteredAttendees.length && (
        <div className="flex flex-wrap items-center justify-between gap-3 border-l-2 border-accent pl-3 text-[15px] text-[var(--text-primary)]">
          {selectedAllMatching ? (
            <>
              <span className="tabular-nums">
                All {selectedIds.size} matching applicant(s) are selected.
              </span>
              <button
                type="button"
                onClick={() => {
                  setSelectedIds(new Set());
                  setSelectedAllMatching(false);
                }}
                className={textLink}
              >
                Clear selection
              </button>
            </>
          ) : (
            <>
              <span className="tabular-nums">
                All {filteredAttendees.length} on this page are selected.
              </span>
              <button
                type="button"
                onClick={selectAllMatching}
                className={textLink}
              >
                Select all {matching} matching
              </button>
            </>
          )}
        </div>
      )}

      {bulkError && (
        <Alert rule>That action did not go through: {bulkError}</Alert>
      )}

      {sendRun && <SendProgress done={sendRun.done} total={sendRun.total} />}

      {emailProgress && (
        <p
          role="status"
          className="border-l-2 border-accent pl-3 text-[15px] tabular-nums text-[var(--text-primary)]"
        >
          {emailProgress}
        </p>
      )}

      <div className="flex flex-wrap items-center gap-3">
        <div className="min-w-[16rem] max-w-xl flex-1">
          <input
            type="search"
            aria-label="Search attendees"
            placeholder="Search by name, email, school, major or response"
            value={searchQuery}
            onChange={(e) => changeSearch(e.target.value)}
            className={input}
          />
        </div>
        {schoolRows.length > 0 && (
          <div className="w-64 max-w-full">
            <select
              aria-label="Filter by college"
              value={pickedSchool < 0 ? "" : pickedSchool}
              onChange={(e) =>
                changeSchool(
                  e.target.value === ""
                    ? null
                    : (schoolRows[Number(e.target.value)]?.school ?? null),
                )
              }
              className={`${input} cursor-pointer`}
            >
              <option value="">All colleges</option>
              {schoolRows.map((row, i) => (
                <option key={row.school} value={i}>
                  {row.school || NO_SCHOOL} ({row.count})
                </option>
              ))}
            </select>
          </div>
        )}
        <button
          type="button"
          aria-pressed={unconfirmedOnly}
          onClick={toggleUnconfirmed}
          title="Accepted hackers who have not said they are coming"
          className={unconfirmedOnly ? btnPrimary : btnSecondary}
        >
          Approved, not confirmed
        </button>
      </div>

      {/* placeholderData keeps the previous rows as `data`, so a failed
          refetch after a filter, page or search change would otherwise show
          them as if they were the new results. */}
      {isError && data && (
        <div
          role="alert"
          className="flex flex-wrap items-center justify-between gap-3 border-l-2 border-[var(--danger)] pl-3"
        >
          <p className="text-[15px] text-[var(--danger)]">
            Couldn&apos;t load these results. The rows below are from before.
          </p>
          <button
            type="button"
            onClick={() => refetch()}
            className={btnSecondary}
          >
            Try again
          </button>
        </div>
      )}

      <div className="overflow-x-auto border-t border-[var(--border-subtle)]">
        <table className="w-full text-left text-sm whitespace-nowrap min-w-[900px]">
          <thead>
            <tr className="border-b border-[var(--border-subtle)]">
              <th className={`${th} w-10`}>
                <input
                  type="checkbox"
                  aria-label="Select all on this page"
                  // Page-level, not roster-level: size equality would read as
                  // unchecked whenever the selection is the whole roster.
                  checked={pageFullySelected}
                  onChange={selectAllVisible}
                  className="w-4 h-4 rounded-sm accent-[var(--accent)] cursor-pointer align-middle"
                />
              </th>
              <th className={`${th} w-8`}>
                <span className="sr-only">Details</span>
              </th>
              <th className={th}>Applicant</th>
              <th className={th}>Status</th>
              <th className={th}>Emailed</th>
              <th className={th}>School and major</th>
              <th className={`${th} text-right`}>Applied</th>
              <th className={`${th} text-right`}>Actions</th>
            </tr>
          </thead>
          <tbody>
            {filteredAttendees.length === 0 ? (
              <tr>
                <td colSpan={8} className={`px-3 py-12 ${body}`}>
                  No registrations match this search or filter.
                </td>
              </tr>
            ) : (
              filteredAttendees.map((attendee) => (
                <React.Fragment key={attendee.id}>
                  <tr
                    className={`border-b border-[var(--border-subtle)] transition-colors cursor-pointer ${
                      selectedIds.has(attendee.id)
                        ? "bg-[var(--accent-dim)]"
                        : "hover:bg-[var(--bg-secondary)]"
                    }`}
                  >
                    <td
                      className="px-3 py-3"
                      onClick={(e) => {
                        e.stopPropagation();
                        toggleSelect(attendee.id);
                      }}
                    >
                      <input
                        type="checkbox"
                        checked={selectedIds.has(attendee.id)}
                        onChange={() => toggleSelect(attendee.id)}
                        aria-label={`Select ${attendee.user?.name || attendee.user?.email || "applicant"}`}
                        className="w-4 h-4 rounded-sm accent-[var(--accent)] cursor-pointer align-middle"
                      />
                    </td>
                    <td
                      className="px-3 py-3"
                      onClick={() => toggleExpanded(attendee.id)}
                    >
                      {/* The click lands on the cell's handler above; the button is
                          what a keyboard or screen reader can reach. */}
                      <button
                        type="button"
                        aria-expanded={expandedRow === attendee.id}
                        aria-label={`${expandedRow === attendee.id ? "Collapse" : "Expand"} details for ${attendee.user?.name || attendee.user?.email || "applicant"}`}
                        className="block"
                      >
                        {expandedRow === attendee.id ? (
                          <ChevronUp
                            size={16}
                            strokeWidth={1.75}
                            className="text-[var(--text-primary)]"
                          />
                        ) : (
                          <ChevronDown
                            size={16}
                            strokeWidth={1.75}
                            className="text-[var(--text-subtle)]"
                          />
                        )}
                      </button>
                    </td>
                    <td
                      className="px-3 py-3"
                      onClick={() => toggleExpanded(attendee.id)}
                    >
                      <div className="flex items-center gap-3">
                        <Image
                          src={
                            attendee.user?.image || "/avatars/default.svg"
                          }
                          alt="Avatar"
                          width={32}
                          height={32}
                          className="rounded-full bg-[var(--bg-secondary)] shrink-0"
                        />
                        <div>
                          <p className="text-[15px] font-semibold text-[var(--text-primary)]">
                            {attendee.firstName && attendee.lastName
                              ? `${attendee.firstName} ${attendee.lastName}`
                              : attendee.user?.name || "Unknown user"}
                          </p>
                          <p className={meta}>
                            {attendee.user?.email || "No email"}
                          </p>
                        </div>
                      </div>
                    </td>
                    <td
                      className="px-3 py-3"
                      onClick={() => toggleExpanded(attendee.id)}
                    >
                      <StatusBadge status={attendee.registrationStatus} />
                      {/* Only an accepted hacker has anything to confirm. */}
                      {attendee.registrationStatus === "approved" && (
                        <p className="mt-1">
                          {attendee.attendanceConfirmedAt ? (
                            <span
                              className={statusPill("success")}
                              title={venueFormat(attendee.attendanceConfirmedAt, DATE_TIME)}
                            >
                              Confirmed
                            </span>
                          ) : (
                            <span className={meta}>Not confirmed</span>
                          )}
                        </p>
                      )}
                    </td>
                    <td
                      className="px-3 py-3"
                      onClick={() => toggleExpanded(attendee.id)}
                    >
                      {/* Approved with no mail is the state worth seeing:
                          silent approvals, waves and walk-ins all land here. */}
                      {attendee.acceptanceEmailSentAt ? (
                        <span
                          className="tabular-nums text-[var(--text-muted)]"
                          title={venueFormat(attendee.acceptanceEmailSentAt, DATE_TIME)}
                        >
                          {venueFormat(attendee.acceptanceEmailSentAt)}
                        </span>
                      ) : attendee.registrationStatus === "approved" ? (
                        <span className={statusPill("warning")}>
                          Not emailed
                        </span>
                      ) : (
                        <span className="text-[var(--text-subtle)]">—</span>
                      )}
                    </td>
                    <td
                      className="px-3 py-3"
                      onClick={() => toggleExpanded(attendee.id)}
                    >
                      <p className="text-[var(--text-primary)] max-w-[200px] truncate">
                        {attendee.school || "N/A"}
                      </p>
                      <p className={`truncate max-w-[200px] ${meta}`}>
                        {attendee.major || "N/A"}
                      </p>
                    </td>
                    <td
                      className="px-3 py-3 text-right tabular-nums text-[var(--text-muted)]"
                      onClick={() => toggleExpanded(attendee.id)}
                    >
                      {venueFormat(attendee.registeredAt)}
                    </td>
                    <td
                      className="px-3 py-3 text-right"
                      onClick={(e) => e.stopPropagation()}
                    >
                      <div className="flex items-center justify-end gap-1.5">
                        {/* The primary approve tells the hacker. Somebody
                            already approved without the mail still gets the
                            button, as the way to send it later; once the
                            marker is set there is nothing left to send. */}
                        {attendee.registrationStatus !== "checked_in" &&
                          !(
                            attendee.registrationStatus === "approved" &&
                            attendee.acceptanceEmailSentAt
                          ) && (
                            <button
                              type="button"
                              onClick={() =>
                                handleAcceptAndEmail(
                                  attendee.id,
                                  attendee.user?.email ?? undefined,
                                )
                              }
                              disabled={
                                readOnly ||
                                updateStatus.isPending ||
                                emailSending
                              }
                              title={
                                readOnly
                                  ? READ_ONLY_TITLE
                                  : "Approve and send the acceptance email. It cannot be unsent."
                              }
                              className={rowActionPrimary}
                            >
                              {attendee.registrationStatus === "approved"
                                ? "Email acceptance"
                                : "Accept + email"}
                            </button>
                          )}
                        {attendee.registrationStatus !== "approved" && (
                          <button
                            type="button"
                            onClick={() =>
                              handleStatusUpdate(attendee.id, "approved")
                            }
                            disabled={readOnly || updateStatus.isPending}
                            title={
                              readOnly
                                ? READ_ONLY_TITLE
                                : "Sets the status only. No email is sent."
                            }
                            className={rowAction}
                          >
                            Approve (no email)
                          </button>
                        )}
                        {attendee.registrationStatus !== "waitlisted" && (
                          <button
                            type="button"
                            onClick={() =>
                              handleStatusUpdate(attendee.id, "waitlisted")
                            }
                            disabled={readOnly || updateStatus.isPending}
                            title={readOnly ? READ_ONLY_TITLE : "Waitlist"}
                            className={rowAction}
                          >
                            Waitlist
                          </button>
                        )}
                        {/* Checking somebody in by hand. The door scan does
                            this on its own, but it needs an event to scan
                            them into — and submitting a project requires the
                            status, so there has to be a path that does not
                            depend on the schedule existing yet. Offered only
                            for people who have been accepted; the server
                            refuses the rest. */}
                        {attendee.registrationStatus === "approved" && (
                          <button
                            type="button"
                            onClick={() =>
                              handleStatusUpdate(attendee.id, "checked_in")
                            }
                            disabled={readOnly || updateStatus.isPending}
                            title={readOnly ? READ_ONLY_TITLE : "Check in"}
                            className={rowAction}
                          >
                            Check in
                          </button>
                        )}
                        {attendee.registrationStatus !== "rejected" && (
                          <button
                            type="button"
                            onClick={() =>
                              handleStatusUpdate(attendee.id, "rejected")
                            }
                            disabled={readOnly || updateStatus.isPending}
                            title={readOnly ? READ_ONLY_TITLE : "Reject"}
                            className={rowActionDanger}
                          >
                            Reject
                          </button>
                        )}
                      </div>
                    </td>
                  </tr>
                  {expandedRow === attendee.id && (
                    <tr className="border-b border-[var(--border-subtle)] bg-[var(--bg-secondary)]">
                      <td colSpan={8} className="p-0">
                        <div className="px-4 py-6 md:px-8 whitespace-normal">
                          <div className="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-3 gap-8">
                            <div className="space-y-4">
                              <h4 className={detailGroup}>
                                Application details
                              </h4>
                              <div>
                                <p className={detailLabel}>Education</p>
                                <p className="text-sm text-[var(--text-primary)]">
                                  {attendee.school} · {attendee.levelOfStudy}
                                </p>
                                <p className="text-sm text-[var(--text-muted)]">
                                  {attendee.major} (class of{" "}
                                  {attendee.graduationYear})
                                </p>
                              </div>
                              <div>
                                <p className={detailLabel}>Personal</p>
                                <p className="text-sm text-[var(--text-primary)]">
                                  {attendee.age} years old ·{" "}
                                  {attendee.gender || "Not specified"}
                                </p>
                                <p className="text-sm text-[var(--text-primary)]">
                                  {attendee.country}
                                </p>
                                <p className="text-sm tabular-nums text-[var(--text-muted)] mt-1">
                                  {attendee.phone}
                                </p>
                              </div>
                            </div>

                            <div className="space-y-4">
                              <h4 className={detailGroup}>
                                Logistics and links
                              </h4>
                              <div className="flex flex-wrap gap-4">
                                {/* A resume uploaded in the portal is stored
                                    apart from the application, so the row's
                                    own URL is empty for those people. The
                                    route serves it to staff by user id. */}
                                {(attendee.resumeUrl ||
                                  attendee.hasStoredResume) && (
                                  <a
                                    href={
                                      attendee.resumeUrl ||
                                      `/api/resume/${attendee.userId}`
                                    }
                                    target="_blank"
                                    rel="noopener noreferrer"
                                    className={textLink}
                                  >
                                    Resume
                                    <ExternalLink
                                      size={14}
                                      strokeWidth={1.75}
                                      aria-hidden="true"
                                    />
                                  </a>
                                )}
                                {attendee.githubUrl && (
                                  <a
                                    href={attendee.githubUrl}
                                    target="_blank"
                                    rel="noopener noreferrer"
                                    className={textLink}
                                  >
                                    GitHub
                                    <ExternalLink
                                      size={14}
                                      strokeWidth={1.75}
                                      aria-hidden="true"
                                    />
                                  </a>
                                )}
                                {attendee.linkedinUrl && (
                                  <a
                                    href={attendee.linkedinUrl}
                                    target="_blank"
                                    rel="noopener noreferrer"
                                    className={textLink}
                                  >
                                    LinkedIn
                                    <ExternalLink
                                      size={14}
                                      strokeWidth={1.75}
                                      aria-hidden="true"
                                    />
                                  </a>
                                )}
                              </div>
                              <div className="grid grid-cols-2 gap-4 pt-2">
                                <Detail label="Shirt size">
                                  {attendee.shirtSize || "N/A"}
                                </Detail>
                                <Detail label="Dietary">
                                  {(attendee.dietaryRestrictions || []).join(
                                    ", ",
                                  ) || "None"}
                                </Detail>
                              </div>
                              <div>
                                <p className={detailLabel}>Emergency contact</p>
                                <p className="text-sm text-[var(--text-primary)]">
                                  {attendee.emergencyContact}
                                </p>
                                <p className="text-sm tabular-nums text-[var(--text-muted)]">
                                  {attendee.emergencyPhone}
                                </p>
                              </div>
                            </div>

                            <div className="space-y-4 lg:col-span-1 md:col-span-2">
                              <h4 className={detailGroup}>Questionnaire</h4>
                              <Detail label="Hackathons attended" className="text-sm tabular-nums text-[var(--text-primary)]">
                                {attendee.hackathonsAttended ?? 0}
                              </Detail>
                              <Detail label="What do they hope to learn or gain?" className={detailQuote}>
                                {attendee.whyAttend
                                  ? `"${attendee.whyAttend}"`
                                  : "No answer provided."}
                              </Detail>
                              <div className="grid grid-cols-1 gap-4">
                              <Detail label="Georgia Tech student">
                                {yesNoCell(attendee.isGtStudent)}
                              </Detail>
                              <Detail label="DS@GT member">
                                {yesNoCell(attendee.isDsgtMember)}
                              </Detail>
                              <Detail label="Been to Hacklytics before">
                                {yesNoCell(attendee.attendedHacklyticsBefore)}
                              </Detail>
                              <Detail label="U.S. citizen">
                                {attendee.usCitizen || "Not asked"}
                              </Detail>
                              <Detail label="Track interest">
                                {attendee.trackInterest || "Not asked"}
                              </Detail>
                              <Detail label="Heard about us">
                                {attendee.referralSource || "Not asked"}
                              </Detail>
                              </div>
                              <Detail label="Journey in tech" className={detailQuote}>
                                {attendee.techJourney || "Not asked"}
                              </Detail>
                              <Detail label="Most helpful feedback" className={detailQuote}>
                                {attendee.helpfulFeedback || "Not asked"}
                              </Detail>
                              <Detail label="What they would build" className={detailQuote}>
                                {attendee.dreamBuild || "Not asked"}
                              </Detail>
                              <Detail label="Anything else" className={detailQuote}>
                                {attendee.anythingElse || "Not asked"}
                              </Detail>
                              <h4 className={detailGroup}>Travel</h4>
                              <div className="grid grid-cols-1 gap-4">
                              <Detail label="Travel reimbursement">
                                {yesNoCell(attendee.travelReimbursement)}
                              </Detail>
                              <Detail label="Coming from">
                                {[attendee.travelFromCity, attendee.travelFromState, attendee.travelFromCountry].filter(Boolean).join(", ") || "Not asked"}
                              </Detail>
                              <Detail label="Distance">
                                {attendee.travelDistance || "Not asked"}
                              </Detail>
                              <Detail label="Method">
                                {attendee.travelMethod || "Not asked"}
                              </Detail>
                              <Detail label="Fasting for Ramadan">
                                {attendee.ramadanFasting || "Not asked"}
                              </Detail>
                              <Detail label="Discord">
                                {attendee.discordUsername
                                  ? `@${attendee.discordUsername}`
                                  : "Not linked"}
                              </Detail>
                              <Detail label="Food group">
                                {foodGroupByKey(attendee.foodGroup)?.name ??
                                  "Not assigned"}
                              </Detail>
                              <Detail label="Ramadan role">
                                {attendee.ramadanRoleOptIn ? "Opted in" : "No"}
                              </Detail>
                              </div>
                              <h4 className={detailGroup}>Just for fun</h4>
                              <div className="grid grid-cols-1 gap-4">
                              <Detail label="Favorite flower">
                                {attendee.favoriteFlower || "Not asked"}
                              </Detail>
                              <Detail label="Favorite snack">
                                {attendee.favoriteSnack || "Not asked"}
                              </Detail>
                              <Detail label="Excitement (1-10)" className="text-sm tabular-nums text-[var(--text-primary)]">
                                {attendee.excitement ?? "Not asked"}
                              </Detail>
                              </div>

                              <div className="pt-4 flex flex-wrap items-center gap-2 border-t border-[var(--border-subtle)]">
                                <span className="mr-1 text-[13px] font-medium text-[var(--text-subtle)]">
                                  Decision
                                </span>
                                <button
                                  type="button"
                                  onClick={() =>
                                    handleStatusUpdate(attendee.id, "approved")
                                  }
                                  disabled={
                                    readOnly ||
                                    updateStatus.isPending ||
                                    attendee.registrationStatus === "approved"
                                  }
                                  title={
                                    readOnly
                                      ? READ_ONLY_TITLE
                                      : "Sets the status only. No email is sent; use Accept and email to notify."
                                  }
                                  className={rowAction}
                                >
                                  Approve without email
                                </button>
                                <button
                                  type="button"
                                  onClick={() =>
                                    handleStatusUpdate(
                                      attendee.id,
                                      "waitlisted",
                                    )
                                  }
                                  disabled={
                                    readOnly ||
                                    updateStatus.isPending ||
                                    attendee.registrationStatus === "waitlisted"
                                  }
                                  title={readOnly ? READ_ONLY_TITLE : undefined}
                                  className={rowAction}
                                >
                                  Waitlist
                                </button>
                                <button
                                  type="button"
                                  onClick={() =>
                                    handleStatusUpdate(attendee.id, "rejected")
                                  }
                                  disabled={
                                    readOnly ||
                                    updateStatus.isPending ||
                                    attendee.registrationStatus === "rejected"
                                  }
                                  title={readOnly ? READ_ONLY_TITLE : undefined}
                                  className={rowActionDanger}
                                >
                                  Reject
                                </button>
                              </div>
                            </div>
                          </div>
                        </div>
                      </td>
                    </tr>
                  )}
                </React.Fragment>
              ))
            )}
          </tbody>
        </table>
      </div>

      {pageCount > 1 && (
        <nav
          aria-label="Attendee pages"
          className="flex items-center justify-between gap-4"
        >
          <button
            type="button"
            onClick={() => goToPage(page - 1)}
            disabled={page === 0 || isFetching}
            className={btnSecondary}
          >
            Previous
          </button>
          <span className={`tabular-nums ${meta}`}>
            Page {page + 1} of {pageCount}
          </span>
          <button
            type="button"
            onClick={() => goToPage(page + 1)}
            disabled={page >= pageCount - 1 || isFetching}
            className={btnSecondary}
          >
            Next
          </button>
        </nav>
      )}
        </>
      )}
    </div>
  );
}
