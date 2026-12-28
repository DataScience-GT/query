"use client";

import type { ParticipantStatus } from "@/lib/db-constants";
import React, { useRef, useState } from "react";
import Image from "next/image";
import { downloadBlob } from "@/components/admin/download-blob";
import { SendProgress } from "@/components/admin/SendProgress";
import { EXPERIENCE_OPTIONS } from "@/components/hackathon/InterestForm";
import { StatusBadge } from "@/components/hackathon/StatusBadge";
import { isTrustedRemoteAvatar, safeAvatarSrc } from "@/lib/avatar";
import { csvCell, parseCsv } from "@/lib/csv";
import { foodGroupByKey } from "@/lib/discord-config";
/**
 * Recipients per request, shared with the server so the chunk size and the
 * procedure's cap cannot drift — a chunk larger than the cap fails every send
 * on input validation.
 */
import { MASS_EMAIL_BATCH } from "@/lib/email-limits";
import { errorText } from "@/lib/rpc/errors";
import { toDate } from "@/lib/rpc/time";
import { useIsClient } from "@/lib/use-is-client";
import { READ_ONLY_TITLE, useReadOnly } from "@/lib/use-portal-context";
import { venueFormat } from "@/lib/venue-time";
import {
  createConnectQueryKey,
  createQueryOptions,
  useMutation,
  useQuery,
  useTransport,
} from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import {
  ChevronDown,
  ChevronUp,
  Download,
  ExternalLink,
  Upload,
} from "lucide-react";

import type { HackathonAdminServiceExportAttendeesResponse } from "@query/contract/gen/query/v1/hackathon_admin_pb";
import { HackathonAdminService } from "@query/contract/gen/query/v1/hackathon_admin_pb";
import { HackathonService } from "@query/contract/gen/query/v1/hackathon_pb";
import { Alert } from "@query/ui/Alert";
import {
  body,
  btnPrimary,
  btnSecondary,
  input,
  meta,
  sectionRule,
  sectionTitle,
  status as statusPill,
  table,
  tableRow,
  tableWrap,
  td,
  textLink,
  th,
} from "@query/ui/classes";
import { confirmDialog } from "@query/ui/ConfirmDialog";
import { useEmailLimitDialog } from "@query/ui/EmailLimitDialog";
import { EmptyState } from "@query/ui/EmptyState";
import { Skeleton } from "@query/ui/Skeleton";

import type { RowAction } from "./attendee-actions";
import type { ApplicationFilter } from "./AttendeeStats";
import { AcceptanceWaves } from "./AcceptanceWaves";
import { ACTION_STATUS, rowActions } from "./attendee-actions";
import { AttendeeStats } from "./AttendeeStats";
import { useDebounced } from "./points/use-debounced";
import { RegistrationControls } from "./RegistrationControls";
import { MenuItem, rowButton, RowMenu } from "./RowMenu";

/** Rows per page. Each row carries the columns the expanded detail view draws
 *  (see adminGetAttendees), so the roster is also kept small by row count. */
const PAGE_SIZE = 50;

const NO_SCHOOL = "No school given";

/** The export's id column, which Import selection reads back. */
const PARTICIPANT_ID = "Participant ID";
const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;
/** What one import may check, and one bulk status call may take. */
const BATCH_LIMIT = 2500;

/** School is typed free text, so a dropdown option's label is the most common
 *  spelling of a group and can change under a pick. Compared folded, as the
 *  server groups them: its edge-whitespace set is the one String.trim strips
 *  (EDGE_WHITESPACE, kept equal by a test). */
const sameSchool = (a: string, b: string) =>
  a.trim().toLowerCase() === b.trim().toLowerCase();

// What toLocaleString() prints in en-US, on the venue's clock.
const DATE_TIME = {
  year: "numeric",
  month: "numeric",
  day: "numeric",
  hour: "numeric",
  minute: "2-digit",
  second: "2-digit",
} as const;

const yesNoCell = (v: boolean | null | undefined) =>
  v == null ? "Not asked" : v ? "Yes" : "No";

const experienceLabel = (value: string | null | undefined) =>
  EXPERIENCE_OPTIONS.find((o) => o.value === value)?.label ?? "—";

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
  status: string;
}) {
  const queryClient = useQueryClient();
  const transport = useTransport();
  const readOnly = useReadOnly();
  const isClient = useIsClient();

  const [page, setPage] = useState(0);
  const [searchQuery, setSearchQuery] = useState("");
  // One filter at a time: a status, or "unconfirmed" for the accepted people
  // who have not said they are coming (the seats worth chasing before the
  // event). Unconfirmed implies accepted, so it replaces the status rather
  // than stacking on it.
  const [view, setView] = useState<ApplicationFilter>("all");
  const unconfirmedOnly = view === "unconfirmed";
  const statusFilter = view === "all" || unconfirmedOnly ? "all" : view;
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

  const { data, isLoading, isFetching, isError, error, refetch } = useQuery(
    HackathonAdminService.method.adminGetAttendees,
    query,
    {
      // Keeps the current page on screen while the next one loads, instead of
      // dropping back to the skeleton on every page turn or filter change.
      placeholderData: (previous) => previous,
    },
  );

  // Stat tiles come from the aggregate, not from counting the rows on screen.
  // Counting a page would report "12 pending" when 400 are.
  const { data: analytics } = useQuery(HackathonAdminService.method.analytics, {
    hackathonId,
  });
  // Parent already fetched getById with the route slug; this UUID query
  // misses that cache. Until it returns, fall back to the status the
  // dashboard already has so announced editions don't flash the empty queue.
  const { data: hackathon } = useQuery(HackathonService.method.getById, {
    id: hackathonId,
  });
  const announced = (hackathon?.status ?? status) === "announced";
  const {
    data: interestRows,
    error: interestError,
    isLoading: interestLoading,
  } = useQuery(
    HackathonService.method.listInterest,
    { hackathonId },
    { enabled: announced },
  );
  const { data: schools } = useQuery(
    HackathonAdminService.method.adminApplicantSchools,
    baseFilter,
    { enabled: !announced, placeholderData: (previous) => previous },
  );

  const attendees = data?.attendees;

  const updateStatus = useMutation(
    HackathonAdminService.method.updateParticipantStatus,
    {
      onSuccess: (_result, variables) => {
        // Patch the row that changed rather than refetching the page. An
        // organiser working through a queue of applications triggers this on
        // every click.
        queryClient.setQueryData(
          createConnectQueryKey({
            schema: HackathonAdminService.method.adminGetAttendees,
            input: query,
            transport,
            cardinality: "finite",
          }),
          (previous) =>
            previous
              ? {
                  ...previous,
                  attendees: previous.attendees.map((a) =>
                    a.id === variables.participantId
                      ? {
                          ...a,
                          registrationStatus:
                            variables.status ?? a.registrationStatus,
                        }
                      : a,
                  ),
                }
              : previous,
        );
        // Other cached pages have shifted under a status filter. Stale, not
        // refetched: the row stays on screen until the page is left.
        queryClient.invalidateQueries({
          queryKey: createConnectQueryKey({
            schema: HackathonAdminService.method.adminGetAttendees,
            cardinality: undefined,
          }),
          refetchType: "none",
        });
        // Under a status filter the counts move with the status.
        queryClient.invalidateQueries({
          queryKey: createConnectQueryKey({
            schema: HackathonAdminService.method.adminApplicantSchools,
            cardinality: undefined,
          }),
        });
        queryClient.invalidateQueries({
          queryKey: createConnectQueryKey({
            schema: HackathonAdminService.method.analytics,
            input: { hackathonId },
            cardinality: undefined,
          }),
        });
        queryClient.invalidateQueries({
          queryKey: createConnectQueryKey({
            schema: HackathonService.method.getById,
            input: { id: hackathonId },
            cardinality: undefined,
          }),
        });
        queryClient.invalidateQueries({
          queryKey: createConnectQueryKey({
            schema: HackathonService.method.listAll,
            cardinality: undefined,
          }),
        });
        queryClient.invalidateQueries({
          queryKey: createConnectQueryKey({
            schema: HackathonAdminService.method.waveStatus,
            input: { hackathonId },
            cardinality: undefined,
          }),
        });
      },
      // Same reasoning as the batch mutation below. This is the action an
      // organiser repeats 2000 times; a rate-limit or NOT_FOUND leaves the badge
      // on "pending", which looks exactly like a missed click — so those
      // applicants are never approved and never emailed.
      onError: (error) => setBulkError(errorText(error)),
    },
  );

  const batchUpdateStatus = useMutation(
    HackathonAdminService.method.batchUpdateParticipantStatus,
    {
      onSuccess: (result) => {
        setEmailProgress(
          result.skipped > 0 ? `${result.skipped} skipped` : null,
        );
        // A bulk action can move rows out of the current filter, so unlike the
        // single-row path this genuinely has to refetch the page.
        queryClient.invalidateQueries({
          queryKey: createConnectQueryKey({
            schema: HackathonAdminService.method.adminGetAttendees,
            cardinality: undefined,
          }),
        });
        queryClient.invalidateQueries({
          queryKey: createConnectQueryKey({
            schema: HackathonAdminService.method.adminApplicantSchools,
            cardinality: undefined,
          }),
        });
        queryClient.invalidateQueries({
          queryKey: createConnectQueryKey({
            schema: HackathonAdminService.method.analytics,
            input: { hackathonId },
            cardinality: undefined,
          }),
        });
        queryClient.invalidateQueries({
          queryKey: createConnectQueryKey({
            schema: HackathonService.method.getById,
            input: { id: hackathonId },
            cardinality: undefined,
          }),
        });
        queryClient.invalidateQueries({
          queryKey: createConnectQueryKey({
            schema: HackathonService.method.listAll,
            cardinality: undefined,
          }),
        });
        queryClient.invalidateQueries({
          queryKey: createConnectQueryKey({
            schema: HackathonAdminService.method.waveStatus,
            input: { hackathonId },
            cardinality: undefined,
          }),
        });
        setSelectedIds(new Set());
        setSelectedAllMatching(false);
        setBulkError(null);
      },
      // Without this a rejected batch looks identical to a successful one: the
      // selection stays highlighted and nothing on screen changes. An organiser
      // working through 2000 applications has no way to tell.
      onError: (error) => setBulkError(errorText(error)),
    },
  );

  const [expandedRow, setExpandedRow] = useState<string | null>(null);
  const toggleExpanded = (id: string) =>
    setExpandedRow(expandedRow === id ? null : id);
  const [selectedIds, setSelectedIds] = useState<Set<string>>(new Set());
  const [bulkError, setBulkError] = useState<string | null>(null);
  const [emailProgress, setEmailProgress] = useState<string | null>(null);
  /** How far a running mass send has got; null when none is running. */
  const [sendRun, setSendRun] = useState<{
    done: number;
    total: number;
  } | null>(null);
  const [emailSending, setEmailSending] = useState(false);
  const emailLimit = useEmailLimitDialog();
  const [exporting, setExporting] = useState(false);
  /** True once the selection covers every matching row, not just this page. */
  const [selectedAllMatching, setSelectedAllMatching] = useState(false);
  /**
   * The last file imported and the selection it made. The note and the
   * cross-page selection last only while `selection` is still the selection:
   * any change to it makes a new Set.
   */
  const [imported, setImported] = useState<{
    file: string;
    missing: number;
    selection: Set<string>;
  } | null>(null);
  const activeImport = imported?.selection === selectedIds ? imported : null;
  const importInput = useRef<HTMLInputElement>(null);

  const massAccept = useMutation(
    HackathonAdminService.method.sendMassAcceptanceEmails,
  );

  const stats = {
    total: analytics?.totalRegistrations ?? 0,
    pending: analytics?.statusBreakdown?.pending ?? 0,
    approved: analytics?.statusBreakdown?.approved ?? 0,
    rejected: analytics?.statusBreakdown?.rejected ?? 0,
    waitlisted: analytics?.statusBreakdown?.waitlisted ?? 0,
    checked_in: analytics?.statusBreakdown?.checkedIn ?? 0,
  };

  if (isLoading) return <Skeleton className="my-16 h-48" />;

  // Without this a failed fetch renders as "No matching registrations.".
  if (isError && !data)
    return (
      <div className="flex flex-col items-start gap-4 py-8">
        <Alert rule>Couldn&apos;t load registrations. {errorText(error)}</Alert>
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
    let all: HackathonAdminServiceExportAttendeesResponse;
    try {
      all = await queryClient.fetchQuery({
        ...createQueryOptions(
          HackathonAdminService.method.exportAttendees,
          filter,
          { transport },
        ),
        // Statuses move; a cached file would list people as they were.
        staleTime: 0,
      });
    } catch (error) {
      setBulkError(errorText(error) || "Export failed");
      setExporting(false);
      return;
    }
    setExporting(false);

    if (all.items.length === 0) return;
    const headers = [
      "Name",
      "Email",
      "Resume",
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
      PARTICIPANT_ID,
    ];
    // Every cell goes through csvCell: names, schools and answers are typed
    // by applicants, and a leading = + - @ would run as a formula in Excel.
    const rows = all.items.map((a) => [
      `${a.firstName || ""} ${a.lastName || ""}`,
      a.user?.email || "Unknown",
      // An uploaded PDF opens for signed-in staff only, like the table's link.
      a.resumeUrl ||
        (a.hasStoredResume && a.user
          ? `${window.location.origin}/api/resume/${a.user.id}`
          : ""),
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
      a.registeredAt ? toDate(a.registeredAt).toISOString() : "",
      a.id,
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

  const handleBulkAction = async (newStatus: ParticipantStatus) => {
    if (
      newStatus === "rejected" &&
      !(await confirmDialog(
        `Mark ${selectedIds.size} ${selectedIds.size === 1 ? "applicant" : "applicants"} as not accepted? They also leave their teams.`,
      ))
    )
      return;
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
    queryClient.invalidateQueries({
      queryKey: createConnectQueryKey({
        schema: HackathonAdminService.method.adminGetAttendees,
        cardinality: undefined,
      }),
    });
    queryClient.invalidateQueries({
      queryKey: createConnectQueryKey({
        schema: HackathonAdminService.method.adminApplicantSchools,
        cardinality: undefined,
      }),
    });
    queryClient.invalidateQueries({
      queryKey: createConnectQueryKey({
        schema: HackathonAdminService.method.analytics,
        input: { hackathonId },
        cardinality: undefined,
      }),
    });
    queryClient.invalidateQueries({
      queryKey: createConnectQueryKey({
        schema: HackathonService.method.getById,
        input: { id: hackathonId },
        cardinality: undefined,
      }),
    });
    queryClient.invalidateQueries({
      queryKey: createConnectQueryKey({
        schema: HackathonService.method.listAll,
        cardinality: undefined,
      }),
    });
    queryClient.invalidateQueries({
      queryKey: createConnectQueryKey({
        schema: HackathonAdminService.method.waveStatus,
        input: { hackathonId },
        cardinality: undefined,
      }),
    });
  };

  /**
   * Accept the selection and mail each of them, in server-sized batches.
   *
   * Sequential on purpose: this is thousands of SMTP sends against one
   * provider, and firing the batches concurrently is how you get rate-limited
   * halfway through your acceptance list. Progress is reported per batch
   * because the whole run takes minutes.
   */
  const handleMassAccept = async () => {
    const ids = Array.from(selectedIds);
    if (
      !(await confirmDialog(
        `Accept ${ids.length} ${ids.length === 1 ? "applicant" : "applicants"} and send each an acceptance email?\n\nAcceptance emails cannot be unsent.`,
      ))
    )
      return;

    setBulkError(null);
    setEmailProgress(null);
    setEmailSending(true);
    let approved = 0;
    let emailed = 0;
    let failed = 0;
    let notEmailed = 0;
    let skipped = 0;
    let reached = 0;
    let limited = false;
    let unreachable = false;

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
        skipped += result.skipped;
        reached = i + chunk.length;
        // The mail account is out of quota: every batch after this one would
        // fail the same way, so stop here. The server left the people it did
        // not reach unmarked, so a run later mails exactly them.
        if (result.limited) {
          limited = true;
          break;
        }
        if (result.unreachable) {
          unreachable = true;
          break;
        }
      } catch (error) {
        // Stop rather than continue: whatever broke this batch — a timeout, a
        // provider limit — will break the next one too, and every extra
        // attempt costs the organiser minutes they do not have.
        setBulkError(errorText(error) || "Mass accept failed");
        break;
      }
    }

    setSendRun(null);
    if (limited) emailLimit.show();
    const notStarted = ids.length - reached;
    const summary =
      limited
        ? `Paused at the email limit. Accepted ${approved} and emailed ${emailed}. ${notEmailed} accepted but not emailed yet${notStarted > 0 ? `, and ${notStarted} not started` : ""}. In an hour, select the accepted applicants and use Accept and email again. Anyone already emailed is skipped.`
        : unreachable
          ? `Could not reach the mail server. Accepted ${approved} and emailed ${emailed}. ${notEmailed} accepted but not emailed yet${notStarted > 0 ? `, and ${notStarted} not started` : ""}. Later, select the accepted applicants and use Accept and email again. Anyone already emailed is skipped.`
          : `Accepted ${approved}. Emailed ${emailed}.${failed > 0 ? ` ${failed} could not be delivered.` : ""}${notEmailed > 0 ? ` ${notEmailed} not emailed yet. Select them and use Accept and email again.` : ""}`;
    setEmailProgress(skipped > 0 ? `${summary} ${skipped} skipped` : summary);
    setEmailSending(false);
    setSelectedIds(new Set());
    setSelectedAllMatching(false);
    refreshAfterAccept();
  };

  /**
   * Accept one applicant and mail them: the bulk call with a single id, so the
   * row button tells the hacker the same way "Accept and email" does. Safe to
   * repeat on somebody already accepted — the server skips anyone whose
   * acceptanceEmailSentAt is set, so it only sends the mail they have not had.
   */
  const handleAcceptAndEmail = async (
    participantId: string,
    email?: string,
  ) => {
    if (
      !(await confirmDialog(
        `Accept ${email ?? "this applicant"} and send an acceptance email?\n\nAcceptance emails cannot be unsent.`,
      ))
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
      setBulkError(errorText(error) || "Accept failed");
    }
    setEmailSending(false);
    refreshAfterAccept();
  };

  const toggleSelect = (id: string) => {
    const next = new Set(selectedIds);
    if (next.has(id)) next.delete(id);
    else next.add(id);
    editSelection(next);
  };

  /** A checkbox edit. An imported selection stays imported, so it still spans pages. */
  const editSelection = (next: Set<string>) => {
    setSelectedIds(next);
    if (activeImport) setImported({ ...activeImport, selection: next });
  };

  const pageFullySelected =
    filteredAttendees.length > 0 &&
    filteredAttendees.every((a) => selectedIds.has(a.id));

  const selectAllVisible = () => {
    const page = filteredAttendees.map((a) => a.id);
    if (pageFullySelected && activeImport) {
      // Only this page: the import also holds people on other pages.
      editSelection(
        new Set([...selectedIds].filter((id) => !page.includes(id))),
      );
    } else if (pageFullySelected) {
      setSelectedIds(new Set());
      setSelectedAllMatching(false);
    } else if (activeImport) {
      editSelection(new Set([...selectedIds, ...page]));
    } else {
      // Replaced, not added to: after "select all matching" with one row
      // unticked, adding would keep other pages under a banner that says all.
      setSelectedIds(new Set(page));
      setSelectedAllMatching(false);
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
      const ids = await queryClient.fetchQuery({
        ...createQueryOptions(
          HackathonAdminService.method.adminGetAttendeeIds,
          filter,
          { transport },
        ),
        // A bulk action acts on these ids, so never a cached answer.
        staleTime: 0,
      });
      setSelectedIds(new Set(ids.items));
      setSelectedAllMatching(true);
    } catch (error) {
      setBulkError(errorText(error) || "Could not select all");
    }
  };

  /**
   * Selects the applicants listed in a CSV: the export, cut down in a
   * spreadsheet to the people to act on. Only selects; the bar's buttons do the
   * rest, behind the same confirmation as any other selection. Ids are checked
   * against this edition's roster, so a file from another edition selects no one.
   */
  const importSelection = async (file: File) => {
    setBulkError(null);
    const [header = [], ...rows] = parseCsv(await file.text());
    const column = header.findIndex(
      (h) => h.trim().toLowerCase() === PARTICIPANT_ID.toLowerCase(),
    );
    if (column < 0) {
      setBulkError(
        `${file.name} has no ${PARTICIPANT_ID} column. Export the CSV here, delete the rows you do not want, and import that file.`,
      );
      return;
    }
    const listed = new Set(
      rows.map((r) => r[column]?.trim().toLowerCase() ?? "").filter(Boolean),
    );
    // Anything that is not an id cannot be anyone's, and would fail the request.
    const ids = [...listed].filter((id) => UUID.test(id));
    if (ids.length > BATCH_LIMIT) {
      setBulkError(
        `${file.name} lists ${ids.length} applicants. Import at most ${BATCH_LIMIT} at a time.`,
      );
      return;
    }
    if (ids.length === 0) {
      setBulkError(`${file.name} lists no ${PARTICIPANT_ID}s.`);
      return;
    }
    try {
      const found = await queryClient.fetchQuery({
        ...createQueryOptions(
          HackathonAdminService.method.adminGetAttendeeIds,
          { hackathonId, ids },
          { transport },
        ),
        // Never a cached answer: somebody may have registered since.
        staleTime: 0,
      });
      if (found.items.length === 0) {
        setBulkError(
          `None of the ${listed.size} applicants in ${file.name} are in this edition. Is it another edition's export?`,
        );
        return;
      }
      const selection = new Set(found.items);
      setSelectedIds(selection);
      setSelectedAllMatching(false);
      setImported({
        file: file.name,
        missing: listed.size - selection.size,
        selection,
      });
    } catch (error) {
      setBulkError(errorText(error) || "Import failed");
    }
  };

  // A new filter changes which rows match, so the current page number stops
  // meaning anything — landing on page 8 of a 2-page result shows nothing.
  const changeFilter = (next: ApplicationFilter) => {
    setView(next);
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
    // A row decided out of the filter has left the server's list, so the next
    // page would skip as many applicants. Refill this one first.
    const rowsLeft = filteredAttendees.some((a) =>
      unconfirmedOnly
        ? a.registrationStatus !== "approved"
        : statusFilter !== "all" && a.registrationStatus !== statusFilter,
    );
    if (next > page && rowsLeft) void refetch();
    else setPage(Math.max(0, Math.min(pageCount - 1, next)));
    // An imported selection is named in the bar, so it may span pages too.
    if (!selectedAllMatching && !activeImport) {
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
  const counted = schools?.items ?? [];
  const schoolRows =
    schoolFilter !== null && !counted.some((row) => isPickedSchool(row.school))
      ? [...counted, { school: schoolFilter, count: 0 }]
      : counted;
  // Options are addressed by position, since the labels are free text and
  // "" (no school) cannot also stand for "All colleges".
  const pickedSchool = schoolRows.findIndex((row) =>
    isPickedSchool(row.school),
  );

  const detailGroup =
    "border-t border-[var(--border-subtle)] pt-3 text-[13px] font-semibold text-[var(--text-primary)]";

  type Attendee = (typeof filteredAttendees)[number];

  const renderApplicant = (attendee: Attendee) => {
    const avatarSrc = safeAvatarSrc(attendee.user?.image);
    return (
      <div className="flex items-center gap-3">
        <Image
          unoptimized={!isTrustedRemoteAvatar(avatarSrc)}
          src={avatarSrc}
          alt="Avatar"
          width={32}
          height={32}
          className="shrink-0 rounded-full bg-[var(--bg-secondary)]"
        />
        <div className="min-w-0 break-words">
          <p className="text-[15px] font-semibold text-[var(--text-primary)]">
            {attendee.firstName && attendee.lastName
              ? `${attendee.firstName} ${attendee.lastName}`
              : attendee.user?.name || "Unknown user"}
          </p>
          <p className={meta}>{attendee.user?.email || "No email"}</p>
          {attendee.teamName && (
            <p className={meta}>Team: {attendee.teamName}</p>
          )}
        </div>
      </div>
    );
  };

  const renderStatus = (attendee: Attendee) => (
    <>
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
            <span className={statusPill("warning")}>Not confirmed</span>
          )}
        </p>
      )}
    </>
  );

  const renderEmailed = (attendee: Attendee) => (
    <>
      {/* Approved with no mail is the state worth seeing:
        silent approvals, waves and walk-ins all land here. */}
      {attendee.acceptanceEmailSentAt ? (
        <span
          className="text-[var(--text-muted)] tabular-nums"
          title={venueFormat(attendee.acceptanceEmailSentAt, DATE_TIME)}
        >
          {venueFormat(attendee.acceptanceEmailSentAt)}
        </span>
      ) : attendee.registrationStatus === "approved" ? (
        <span className={statusPill("warning")}>Not emailed</span>
      ) : (
        <span className="text-[var(--text-subtle)]">—</span>
      )}
    </>
  );

  const renderSchool = (attendee: Attendee) => (
    <>
      <p className="max-w-[200px] truncate text-[var(--text-primary)]">
        {attendee.school || "—"}
      </p>
      <p className={`max-w-[200px] truncate ${meta}`}>
        {attendee.major || "—"}
      </p>
    </>
  );

  const runAction = (attendee: Attendee, action: RowAction) => {
    if (action.id === "accept" || action.id === "email") {
      void handleAcceptAndEmail(attendee.id, attendee.user?.email ?? undefined);
      return;
    }
    const next = ACTION_STATUS[action.id];
    if (!next) return;
    if (next === "rejected" && attendee.teamName) {
      void confirmDialog(
        `Mark ${attendee.user?.email ?? "this applicant"} as not accepted? They also leave ${attendee.teamName}.`,
      ).then((ok) => {
        if (ok) handleStatusUpdate(attendee.id, next);
      });
      return;
    }
    handleStatusUpdate(attendee.id, next);
  };
  const actionsOf = (attendee: Attendee) =>
    rowActions(
      attendee.registrationStatus,
      !!attendee.acceptanceEmailSentAt,
      status === "in_progress",
    );
  const actionsBusy = readOnly || updateStatus.isPending || emailSending;
  const actionTitle = (action: RowAction) =>
    readOnly ? READ_ONLY_TITLE : action.hint;

  // One next step as a button, the rest in a menu: the same on the table row
  // and the phone card, and in the same place from row to row. Checking
  // somebody in by hand stays reachable: the door scan needs an event to scan
  // them into, and submitting a project requires the status, so there has to
  // be a path that does not depend on the schedule existing yet. `scope` keeps
  // the menu ids apart, since both views are in the page at once.
  const renderActions = (attendee: Attendee, scope: "row" | "card") => {
    const { primary, more } = actionsOf(attendee);
    const who = attendee.user?.name || attendee.user?.email || "applicant";
    return (
      <>
        {primary && (
          <button
            type="button"
            onClick={() => runAction(attendee, primary)}
            disabled={actionsBusy}
            title={actionTitle(primary)}
            className={rowButton}
          >
            {primary.label}
          </button>
        )}
        {more.length > 0 && (
          <RowMenu
            id={`${scope}-menu-${attendee.id}`}
            label={`More actions for ${who}`}
          >
            {more.map((action) => (
              <MenuItem
                key={action.id}
                onSelect={() => runAction(attendee, action)}
                disabled={actionsBusy}
                title={actionTitle(action)}
                danger={action.id === "decline" || action.id === "revoke"}
              >
                {action.label}
              </MenuItem>
            ))}
          </RowMenu>
        )}
      </>
    );
  };

  const renderDetails = (attendee: Attendee) => {
    const schoolLevel = [attendee.school, attendee.levelOfStudy]
      .filter(Boolean)
      .join(" · ");
    const year = attendee.graduationYear;
    const majorYear =
      attendee.major && year
        ? `${attendee.major} (class of ${year})`
        : attendee.major || (year ? `Class of ${year}` : "");
    return (
      <div className="px-4 py-6 whitespace-normal md:px-8">
        <div className="grid grid-cols-1 gap-8 md:grid-cols-2 lg:grid-cols-3">
          <div className="space-y-4">
            <h4 className={detailGroup}>Application details</h4>
            {(schoolLevel || majorYear) && (
              <div>
                <p className={detailLabel}>Education</p>
                {schoolLevel && (
                  <p className="text-sm text-[var(--text-primary)]">
                    {schoolLevel}
                  </p>
                )}
                {majorYear && (
                  <p className="text-sm text-[var(--text-muted)]">
                    {majorYear}
                  </p>
                )}
              </div>
            )}
            <div>
              <p className={detailLabel}>Personal</p>
              <p className="text-sm text-[var(--text-primary)]">
                {[
                  attendee.age ? `${attendee.age} years old` : null,
                  attendee.gender || "Not specified",
                ]
                  .filter(Boolean)
                  .join(" · ")}
              </p>
              {attendee.country && (
                <p className="text-sm text-[var(--text-primary)]">
                  {attendee.country}
                </p>
              )}
              {attendee.phone && (
                <p className="mt-1 text-sm text-[var(--text-muted)] tabular-nums">
                  {attendee.phone}
                </p>
              )}
            </div>
            {attendee.teamName && (
              <div>
                <p className={detailLabel}>Team</p>
                <p className="text-sm text-[var(--text-primary)]">
                  {attendee.teamName}
                </p>
              </div>
            )}
          </div>

          <div className="space-y-4">
            <h4 className={detailGroup}>Logistics and links</h4>
            <div className="flex flex-wrap gap-4">
              {/* A resume uploaded in the portal is stored
                  apart from the application, so the row's
                  own URL is empty for those people. The
                  route serves it to staff by user id. */}
              {(attendee.resumeUrl || attendee.hasStoredResume) && (
                <a
                  href={attendee.resumeUrl || `/api/resume/${attendee.userId}`}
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
              <Detail label="Shirt size">{attendee.shirtSize || "N/A"}</Detail>
              <Detail label="Dietary">
                {(attendee.dietaryRestrictions || []).join(", ") || "None"}
              </Detail>
            </div>
            {(attendee.emergencyContact || attendee.emergencyPhone) && (
              <div>
                <p className={detailLabel}>Emergency contact</p>
                {attendee.emergencyContact && (
                  <p className="text-sm text-[var(--text-primary)]">
                    {attendee.emergencyContact}
                  </p>
                )}
                {attendee.emergencyPhone && (
                  <p className="text-sm text-[var(--text-muted)] tabular-nums">
                    {attendee.emergencyPhone}
                  </p>
                )}
              </div>
            )}
          </div>

          <div className="space-y-4 md:col-span-2 lg:col-span-1">
            <h4 className={detailGroup}>Questionnaire</h4>
            <Detail
              label="Hackathons attended"
              className="text-sm text-[var(--text-primary)] tabular-nums"
            >
              {attendee.hackathonsAttended ?? 0}
            </Detail>
            <Detail
              label="What do they hope to learn or gain?"
              className={detailQuote}
            >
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
                {[
                  attendee.travelFromCity,
                  attendee.travelFromState,
                  attendee.travelFromCountry,
                ]
                  .filter(Boolean)
                  .join(", ") || "Not asked"}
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
                {foodGroupByKey(attendee.foodGroup)?.name ?? "Not assigned"}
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
              <Detail
                label="Excitement (1-10)"
                className="text-sm text-[var(--text-primary)] tabular-nums"
              >
                {attendee.excitement ?? "Not asked"}
              </Detail>
            </div>
          </div>
        </div>
      </div>
    );
  };

  const clearFilters = () => {
    changeFilter("all");
    changeSearch("");
    changeSchool(null);
  };
  const narrowed =
    view !== "all" || searchQuery.trim() !== "" || schoolFilter !== null;
  const firstShown = page * PAGE_SIZE + 1;
  const lastShown = page * PAGE_SIZE + filteredAttendees.length;
  const noMatch = narrowed ? (
    <EmptyState
      action={
        <button type="button" onClick={clearFilters} className={btnSecondary}>
          Show all applicants
        </button>
      }
    >
      No matching applications
    </EmptyState>
  ) : (
    <EmptyState>No applications yet</EmptyState>
  );
  const checkbox =
    "h-4 w-4 cursor-pointer rounded-sm accent-[var(--accent)] align-middle";

  return (
    <div className="space-y-8">
      {emailLimit.dialog}

      {announced ? (
        <>
          {/* Its deadline and inputs are in the organizer's own time zone,
              which the server does not know: drawn after hydration so both
              agree. */}
          {isClient && (
            <RegistrationControls hackathonId={hackathonId} status={status} />
          )}
          <section className={sectionRule}>
            <h2 className={sectionTitle}>Interest list</h2>
            <p className={`mt-1 mb-6 max-w-2xl ${body}`}>
              Waiting to hear when{" "}
              <span className="text-[var(--text-primary)]">
                {hackathonName}
              </span>{" "}
              opens. Not applications yet.
            </p>
            {interestLoading ? (
              <Skeleton className="h-24" />
            ) : interestError && !interestRows ? (
              <Alert>{errorText(interestError)}</Alert>
            ) : (interestRows?.items.length ?? 0) === 0 ? (
              <EmptyState>Nobody has joined yet</EmptyState>
            ) : (
              <div className={tableWrap}>
                <table className={`${table} min-w-[720px]`}>
                  <thead className="border-b border-[var(--border-subtle)]">
                    <tr>
                      <th scope="col" className={th}>
                        Name
                      </th>
                      <th scope="col" className={th}>
                        Email
                      </th>
                      <th scope="col" className={th}>
                        School
                      </th>
                      <th scope="col" className={th}>
                        Country
                      </th>
                      <th scope="col" className={`${th} text-right`}>
                        Grad year
                      </th>
                      <th scope="col" className={th}>
                        Experience
                      </th>
                    </tr>
                  </thead>
                  <tbody className="text-[var(--text-muted)]">
                    {interestRows?.items.map((row) => (
                      <tr key={row.userId} className={tableRow}>
                        <td className={`${td} text-[var(--text-primary)]`}>
                          {row.name || "—"}
                        </td>
                        <td className={td}>{row.email}</td>
                        <td className={td}>{row.school || "—"}</td>
                        <td className={td}>{row.country || "—"}</td>
                        <td className={`${td} text-right tabular-nums`}>
                          {row.graduationYear ?? "—"}
                        </td>
                        <td className={td}>
                          {experienceLabel(row.experience)}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </section>
        </>
      ) : (
        <>
          <div className="grid gap-x-12 gap-y-8 lg:grid-cols-2">
            {/* Its deadline and inputs are in the organizer's own time zone,
                which the server does not know: drawn after hydration so both
                agree. */}
            <div>
              {isClient && (
                <RegistrationControls
                  hackathonId={hackathonId}
                  status={status}
                />
              )}
            </div>
            <AcceptanceWaves hackathonId={hackathonId} />
          </div>

          <section className={sectionRule}>
            <div className="flex flex-col items-start justify-between gap-4 sm:flex-row sm:items-end">
              <div>
                <h2 className={sectionTitle}>Applications</h2>
                <p className={`mt-1 tabular-nums ${meta}`}>
                  {matching} {matching === 1 ? "applicant" : "applicants"} ·
                  sorted by most recently submitted
                  {schoolFilter !== null && ` · ${schoolFilter || NO_SCHOOL}`}
                  {isFetching && " · updating…"}
                </p>
              </div>
              <div className="flex flex-wrap gap-3">
                <button
                  type="button"
                  onClick={() => importInput.current?.click()}
                  title={`Selects applicants from a CSV with a ${PARTICIPANT_ID} column`}
                  className={btnSecondary}
                >
                  <Upload size={16} strokeWidth={1.75} aria-hidden="true" />
                  Import selection
                </button>
                <input
                  ref={importInput}
                  type="file"
                  accept=".csv,text/csv"
                  hidden
                  onChange={(e) => {
                    const file = e.target.files?.[0];
                    // Cleared so picking the same file again still fires.
                    e.target.value = "";
                    if (file) void importSelection(file);
                  }}
                />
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
            </div>

            <div className="mt-6">
              <AttendeeStats
                stats={stats}
                filter={view}
                onFilterChange={changeFilter}
              />
            </div>

            <div className="mt-6 flex flex-wrap items-center gap-3">
              <div className="max-w-xl min-w-[16rem] flex-1">
                <input
                  type="search"
                  aria-label="Search applicants"
                  placeholder="Name, email, school or major"
                  value={searchQuery}
                  onChange={(e) => changeSearch(e.target.value)}
                  className={`min-h-11 ${input}`}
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
                          : (schoolRows[Number(e.target.value)]?.school ??
                              null),
                      )
                    }
                    className={`min-h-11 cursor-pointer ${input}`}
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
            </div>

            {selectedIds.size > 0 && (
              <div className="mt-6 flex flex-wrap items-center gap-3 border-y border-[var(--border-subtle)] py-3">
                <span className="mr-1 text-[15px] font-semibold text-[var(--text-primary)] tabular-nums">
                  {selectedIds.size} selected
                  {activeImport && (
                    <span className="font-normal text-[var(--text-secondary)]">
                      {" "}
                      from {activeImport.file}
                      {activeImport.missing > 0 &&
                        `, ${activeImport.missing} not found in this edition`}
                    </span>
                  )}
                </span>
                <button
                  type="button"
                  onClick={handleMassAccept}
                  disabled={
                    readOnly || emailSending || batchUpdateStatus.isPending
                  }
                  title={readOnly ? READ_ONLY_TITLE : undefined}
                  className={btnPrimary}
                >
                  {emailSending ? "Sending…" : "Accept and email"}
                </button>
                <button
                  type="button"
                  onClick={() => void handleBulkAction("approved")}
                  disabled={readOnly || batchUpdateStatus.isPending}
                  title={
                    readOnly
                      ? READ_ONLY_TITLE
                      : "Sets the status only. No email is sent; use Accept and email to notify."
                  }
                  className={btnSecondary}
                >
                  Accept without email
                </button>
                <button
                  type="button"
                  onClick={() => void handleBulkAction("waitlisted")}
                  disabled={readOnly || batchUpdateStatus.isPending}
                  title={readOnly ? READ_ONLY_TITLE : undefined}
                  className={btnSecondary}
                >
                  Mark as waitlisted
                </button>
                <button
                  type="button"
                  onClick={() => void handleBulkAction("rejected")}
                  disabled={readOnly || batchUpdateStatus.isPending}
                  title={readOnly ? READ_ONLY_TITLE : undefined}
                  className={btnSecondary}
                >
                  Mark as not accepted
                </button>
              </div>
            )}

            {/* Without this, "select all" silently means "select this page" and
                a bulk accept covers 50 of 2000 while reporting success. */}
            {pageFullySelected &&
              !activeImport &&
              matching > filteredAttendees.length && (
                <div className="border-accent mt-4 flex flex-wrap items-center justify-between gap-3 border-l-2 pl-3 text-[15px] text-[var(--text-primary)]">
                  {selectedAllMatching ? (
                    <>
                      <span className="tabular-nums">
                        All {selectedIds.size} matching{" "}
                        {selectedIds.size === 1
                          ? "applicant is"
                          : "applicants are"}{" "}
                        selected.
                      </span>
                      <button
                        type="button"
                        onClick={() => {
                          setSelectedIds(new Set());
                          setSelectedAllMatching(false);
                        }}
                        className={`min-h-11 ${textLink}`}
                      >
                        Clear selection
                      </button>
                    </>
                  ) : (
                    <>
                      <span className="tabular-nums">
                        All {filteredAttendees.length} on this page are
                        selected.
                      </span>
                      <button
                        type="button"
                        onClick={selectAllMatching}
                        className={`min-h-11 ${textLink}`}
                      >
                        Select all {matching} matching
                      </button>
                    </>
                  )}
                </div>
              )}

            {bulkError && (
              <Alert rule className="mt-4">
                That action did not go through: {bulkError}
              </Alert>
            )}

            {sendRun && (
              <div className="mt-4">
                <SendProgress done={sendRun.done} total={sendRun.total} />
              </div>
            )}

            {emailProgress && (
              <p
                role="status"
                className="border-accent mt-4 border-l-2 pl-3 text-[15px] text-[var(--text-primary)] tabular-nums"
              >
                {emailProgress}
              </p>
            )}

            {/* placeholderData keeps the previous rows as `data`, so a failed
                refetch after a filter, page or search change would otherwise
                show them as if they were the new results. */}
            {isError && data && (
              <Alert rule className="mt-4">
                Couldn&apos;t load these results. The rows below are from
                before.{" "}
                <button
                  type="button"
                  onClick={() => refetch()}
                  className={textLink}
                >
                  Try again
                </button>
              </Alert>
            )}

            {/* Phones get a card per applicant: the table is wider than the
                screen and scrolls Status and Actions out of sight. */}
            <ul className="mt-6 border-t border-[var(--border-subtle)] md:hidden">
              {filteredAttendees.length === 0 ? (
                <li className="px-3 py-12">{noMatch}</li>
              ) : (
                <>
                  <li className="border-b border-[var(--border-subtle)] px-3 py-3">
                    <label className="flex min-h-11 items-center gap-3 text-[13px] font-medium text-[var(--text-subtle)]">
                      <input
                        type="checkbox"
                        aria-label="Select all on this page"
                        checked={pageFullySelected}
                        onChange={selectAllVisible}
                        className={checkbox}
                      />
                      Select all on this page
                    </label>
                  </li>
                  {filteredAttendees.map((attendee) => {
                    const open = expandedRow === attendee.id;
                    const who =
                      attendee.user?.name ||
                      attendee.user?.email ||
                      "applicant";
                    return (
                      <li
                        key={attendee.id}
                        className={`border-b border-[var(--border-subtle)] ${
                          selectedIds.has(attendee.id)
                            ? "bg-[var(--accent-dim)]"
                            : ""
                        }`}
                      >
                        <div className="flex items-start gap-3 px-3 py-3">
                          <label className="-m-3.5 p-3.5">
                            <input
                              type="checkbox"
                              checked={selectedIds.has(attendee.id)}
                              onChange={() => toggleSelect(attendee.id)}
                              aria-label={`Select ${who}`}
                              className={`block ${checkbox}`}
                            />
                          </label>
                          <div className="min-w-0 flex-1 space-y-3">
                            {renderApplicant(attendee)}
                            <div className="flex flex-wrap items-center gap-x-4 gap-y-1">
                              <div>{renderStatus(attendee)}</div>
                              {(attendee.acceptanceEmailSentAt ||
                                attendee.registrationStatus === "approved") && (
                                <div className="text-[13px]">
                                  {attendee.acceptanceEmailSentAt && (
                                    <span className={meta}>Emailed </span>
                                  )}
                                  {renderEmailed(attendee)}
                                </div>
                              )}
                            </div>
                            {(attendee.school || attendee.major) && (
                              <div className="min-w-0">
                                {attendee.school && (
                                  <p className="truncate text-[var(--text-primary)]">
                                    {attendee.school}
                                  </p>
                                )}
                                {attendee.major && (
                                  <p className={`truncate ${meta}`}>
                                    {attendee.major}
                                  </p>
                                )}
                              </div>
                            )}
                            <p className={`tabular-nums ${meta}`}>
                              Applied{" "}
                              {attendee.registeredAt &&
                                venueFormat(attendee.registeredAt)}
                            </p>
                            <div className="flex flex-wrap items-center gap-2">
                              {renderActions(attendee, "card")}
                            </div>
                          </div>
                          <button
                            type="button"
                            aria-expanded={open}
                            aria-label={`${open ? "Collapse" : "Expand"} details for ${who}`}
                            onClick={() => toggleExpanded(attendee.id)}
                            className="-m-3.5 p-3.5"
                          >
                            {open ? (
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
                        </div>
                        {open && (
                          <div className="border-t border-[var(--border-subtle)] bg-[var(--bg-secondary)]">
                            {renderDetails(attendee)}
                          </div>
                        )}
                      </li>
                    );
                  })}
                </>
              )}
            </ul>

            <div className={`mt-6 hidden md:block ${tableWrap}`}>
              {/* Tighter cells: the Action column holds a button and a menu, and
                  at 1440px the table must fit unscrolled. */}
              <table
                className={`${table} min-w-[900px] whitespace-nowrap [&_td]:px-3 [&_th]:px-3`}
              >
                <thead className="border-b border-[var(--border-subtle)]">
                  <tr>
                    <th scope="col" className={`${th} w-10`}>
                      <input
                        type="checkbox"
                        aria-label="Select all on this page"
                        // Page-level, not roster-level: size equality would
                        // read as unchecked whenever the selection is the whole
                        // roster.
                        checked={pageFullySelected}
                        onChange={selectAllVisible}
                        className={checkbox}
                      />
                    </th>
                    <th scope="col" className={`${th} w-8`}>
                      <span className="sr-only">Details</span>
                    </th>
                    <th scope="col" className={th}>
                      Applicant
                    </th>
                    <th scope="col" className={th}>
                      School and major
                    </th>
                    <th scope="col" className={th}>
                      Status
                    </th>
                    <th scope="col" className={th}>
                      Emailed
                    </th>
                    <th scope="col" className={`${th} text-right`}>
                      Applied
                    </th>
                    <th scope="col" className={`${th} text-right`}>
                      Action
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {filteredAttendees.length === 0 ? (
                    <tr>
                      <td colSpan={8} className="px-4 py-12">
                        {noMatch}
                      </td>
                    </tr>
                  ) : (
                    filteredAttendees.map((attendee) => (
                      <React.Fragment key={attendee.id}>
                        <tr
                          className={`cursor-pointer border-b border-[var(--border-subtle)] transition-colors ${
                            selectedIds.has(attendee.id)
                              ? "bg-[var(--accent-dim)]"
                              : "hover:bg-[var(--bg-secondary)]"
                          }`}
                        >
                          <td
                            className={td}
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
                              className={checkbox}
                            />
                          </td>
                          <td
                            className={td}
                            onClick={() => toggleExpanded(attendee.id)}
                          >
                            {/* The click lands on the cell's handler above; the
                                button is what a keyboard or screen reader can
                                reach. */}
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
                            className={td}
                            onClick={() => toggleExpanded(attendee.id)}
                          >
                            {renderApplicant(attendee)}
                          </td>
                          <td
                            className={td}
                            onClick={() => toggleExpanded(attendee.id)}
                          >
                            {renderSchool(attendee)}
                          </td>
                          <td
                            className={td}
                            onClick={() => toggleExpanded(attendee.id)}
                          >
                            {renderStatus(attendee)}
                          </td>
                          <td
                            className={td}
                            onClick={() => toggleExpanded(attendee.id)}
                          >
                            {renderEmailed(attendee)}
                          </td>
                          <td
                            className={`${td} text-right text-[var(--text-muted)] tabular-nums`}
                            onClick={() => toggleExpanded(attendee.id)}
                          >
                            {attendee.registeredAt &&
                              venueFormat(attendee.registeredAt)}
                          </td>
                          <td
                            className={`${td} text-right whitespace-normal`}
                            onClick={(e) => e.stopPropagation()}
                          >
                            <div className="flex items-center justify-end gap-2">
                              {renderActions(attendee, "row")}
                            </div>
                          </td>
                        </tr>
                        {expandedRow === attendee.id && (
                          <tr className="border-b border-[var(--border-subtle)] bg-[var(--bg-secondary)]">
                            <td colSpan={8} className="p-0">
                              {renderDetails(attendee)}
                            </td>
                          </tr>
                        )}
                      </React.Fragment>
                    ))
                  )}
                </tbody>
              </table>
            </div>

            {matching > 0 && (
              <div className="mt-4 flex flex-wrap items-center justify-between gap-4">
                <p className={`tabular-nums ${meta}`}>
                  Showing {firstShown}–{lastShown} of {matching}{" "}
                  {matching === 1 ? "applicant" : "applicants"}
                </p>
                {pageCount > 1 && (
                  <nav
                    aria-label="Application pages"
                    className="flex items-center gap-3"
                  >
                    <button
                      type="button"
                      onClick={() => goToPage(page - 1)}
                      disabled={page === 0 || isFetching}
                      className={`min-h-11 ${btnSecondary}`}
                    >
                      Previous
                    </button>
                    <button
                      type="button"
                      onClick={() => goToPage(page + 1)}
                      disabled={
                        page >= pageCount - 1 ||
                        isFetching ||
                        updateStatus.isPending
                      }
                      className={`min-h-11 ${btnSecondary}`}
                    >
                      Next
                    </button>
                  </nav>
                )}
              </div>
            )}
          </section>
        </>
      )}
    </div>
  );
}
