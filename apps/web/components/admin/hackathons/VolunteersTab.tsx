"use client";

import { useState } from "react";
import Image from "next/image";
import Link from "next/link";
import { keepPreviousData, useQueryClient } from "@tanstack/react-query";
import { ChevronDown, Download } from "lucide-react";
import { useReadOnly } from "@/lib/use-portal-context";
import {
  volunteerBlockLabel,
  volunteerOnlineBlockLabel,
} from "@/lib/volunteer-blocks";
import { volunteerAnswers } from "@/lib/volunteer-answers";
import { volunteerCsv } from "@/lib/volunteer-csv";
import { downloadBlob } from "@/components/admin/download-blob";
import { VolunteerSummary } from "@/components/volunteer/VolunteerSummary";
import {
  VOLUNTEER_BLOCKS,
  VOLUNTEER_MODES,
  VOLUNTEER_ONLINE_BLOCKS,
  VOLUNTEER_ROLES,
  VOLUNTEER_STATUSES,
  VOLUNTEER_TOPICS,
  isInPerson,
  isOnline,
  volunteerModeLabel,
} from "@/lib/db-constants";
import type {
  VolunteerBlock,
  VolunteerMode,
  VolunteerOnlineBlock,
  VolunteerRole,
  VolunteerStatus,
  VolunteerTopic,
} from "@/lib/db-constants";
import { Alert } from "@query/ui/Alert";
import { EmptyState } from "@query/ui/EmptyState";
import { Skeleton } from "@query/ui/Skeleton";
import {
  body,
  btnInk,
  btnSecondary,
  itemTitle,
  meta,
  sectionRule,
  sectionTitle,
  status as statusClass,
  textLink,
} from "@query/ui/classes";
import type { Tone } from "@query/ui/classes";
import {
  useQuery,
  useMutation,
  createConnectQueryKey,
  createQueryOptions,
  useTransport,
} from "@connectrpc/connect-query";
import { VolunteerService } from "@query/contract/gen/query/v1/volunteer_pb";
import { errorText } from "@/lib/rpc/errors";
import { toDate } from "@/lib/rpc/time";

const STATUS_LABEL: Record<VolunteerStatus, string> = {
  pending: "Pending",
  approved: "Approved",
  declined: "Declined",
  withdrawn: "Withdrawn",
};
const STATUS_TONE: Record<VolunteerStatus, Tone> = {
  pending: "warning",
  approved: "success",
  declined: "neutral",
  withdrawn: "neutral",
};

type Count = { approved: number; pending: number };

/** One coverage row: a block, role or topic, with who could cover it. Pressing it filters the list. */
function CoverageRow({
  label,
  count,
  pressed,
  onPress,
}: {
  label: string;
  count: Count | undefined;
  pressed: boolean;
  onPress: () => void;
}) {
  const approved = count?.approved ?? 0;
  const pending = count?.pending ?? 0;
  return (
    <li className="border-b border-[var(--border-subtle)]">
      <button
        type="button"
        aria-pressed={pressed}
        onClick={onPress}
        className={`flex min-h-11 w-full items-center justify-between gap-4 py-2 text-left text-[15px] transition-colors ${
          pressed
            ? "font-semibold text-[var(--text-primary)]"
            : "text-[var(--text-muted)] hover:text-[var(--text-primary)]"
        }`}
      >
        <span className="min-w-0">{label}</span>
        <span
          className={`shrink-0 tabular-nums ${approved === 0 ? "text-[var(--warning)]" : ""}`}
        >
          {approved} approved
          {pending > 0 ? `, ${pending} pending` : ""}
        </span>
      </button>
    </li>
  );
}

/** A titled list of coverage rows. */
function CoverageList({
  title,
  note,
  children,
}: {
  title: string;
  note: string;
  children: React.ReactNode;
}) {
  return (
    <div>
      <h4 className={itemTitle}>{title}</h4>
      <p className={`mt-1 ${meta}`}>{note}</p>
      <ul className="mt-3 border-t border-[var(--border-subtle)]">{children}</ul>
    </div>
  );
}

/**
 * The volunteer roster for one edition: who offered, whether in person, as an
 * online mentor or both, what they can cover, and the decision. Coverage
 * counts everyone who could still come, in person and online apart, so
 * organizers see which blocks, roles, hours and topics are thin. Approving
 * does not grant the check-in scanner tier; that is the Staff page.
 */
export function VolunteersTab({
  hackathonId,
  hackathonName,
  startDate,
}: {
  hackathonId: string;
  hackathonName: string;
  startDate: Date | string;
}) {
  const queryClient = useQueryClient();
  const transport = useTransport();
  const readOnly = useReadOnly();

  const [statusFilter, setStatusFilter] = useState<VolunteerStatus | null>(null);
  const [modeFilter, setModeFilter] = useState<VolunteerMode | null>(null);
  const [role, setRole] = useState<VolunteerRole | null>(null);
  const [block, setBlock] = useState<VolunteerBlock | null>(null);
  const [topic, setTopic] = useState<VolunteerTopic | null>(null);
  const [onlineBlock, setOnlineBlock] = useState<VolunteerOnlineBlock | null>(
    null,
  );
  const [openId, setOpenId] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [exporting, setExporting] = useState(false);

  const filter = {
    hackathonId,
    status: statusFilter ?? undefined,
    mode: modeFilter ?? undefined,
    role: role ?? undefined,
    block: block ?? undefined,
    topic: topic ?? undefined,
    onlineBlock: onlineBlock ?? undefined,
  };
  const roster = useQuery(VolunteerService.method.list, filter, {
    // The phone numbers are why a bug tester is turned away; do not ask.
    enabled: !readOnly,
    placeholderData: keepPreviousData,
  });

  const decide = useMutation(VolunteerService.method.decide, {
    onSuccess: () => {
      setError(null);
      void queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: VolunteerService.method.list,
          cardinality: undefined,
        }),
      });
    },
    onError: (e) => setError(errorText(e) || "That didn't go through."),
  });

  // The registration desk by hand, for a volunteer with no phone to show a pass.
  const setCheckedIn = useMutation(VolunteerService.method.setCheckedIn, {
    onSuccess: () => {
      setError(null);
      void queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: VolunteerService.method.list,
          cardinality: undefined,
        }),
      });
    },
    onError: (e) => setError(errorText(e) || "That didn't go through."),
  });

  if (readOnly) {
    return (
      <p className={`py-16 ${body}`}>
        Volunteer applications include phone numbers, so bug testers can&apos;t
        open this tab.
      </p>
    );
  }
  if (roster.isLoading) {
    return <Skeleton className="my-16 h-40" />;
  }
  if (roster.isError || !roster.data?.coverage?.byStatus) {
    return (
      <Alert className="my-16">
        {(roster.error ? errorText(roster.error) : "") ||
          "Could not load the volunteers."}{" "}
        <button
          type="button"
          onClick={() => roster.refetch()}
          className={textLink}
        >
          Try again
        </button>
      </Alert>
    );
  }

  const { applications } = roster.data;
  const coverage = roster.data.coverage;
  const counts = roster.data.coverage.byStatus;
  const everyone =
    counts.pending + counts.approved + counts.declined + counts.withdrawn;
  const filtered = !!(
    statusFilter ||
    modeFilter ||
    role ||
    block ||
    topic ||
    onlineBlock
  );
  const showing = [
    modeFilter && volunteerModeLabel(modeFilter),
    role && VOLUNTEER_ROLES.find((r) => r.id === role)?.label,
    block && volunteerBlockLabel(block, startDate),
    topic && VOLUNTEER_TOPICS.find((t) => t.id === topic)?.label,
    onlineBlock && volunteerOnlineBlockLabel(onlineBlock, startDate),
  ].filter(Boolean);

  async function exportCsv() {
    setExporting(true);
    try {
      const rows = await queryClient.fetchQuery({
        ...createQueryOptions(
          VolunteerService.method.exportApplications,
          filter,
          { transport },
        ),
        ...{
          // Every export reaches the server, so every one is audited.
          staleTime: 0,
        },
      });
      const csvRows = rows.items.flatMap((app) => {
        const answers = app.answers && volunteerAnswers(app.answers);
        const status = VOLUNTEER_STATUSES.find((s) => s === app.status);
        const mode = VOLUNTEER_MODES.find((m) => m.id === app.mode)?.id;
        return answers && status && mode && app.createdAt
          ? [
              {
                status,
                mode,
                createdAt: toDate(app.createdAt),
                answers,
                user: app.user
                  ? { name: app.user.name ?? null, email: app.user.email }
                  : null,
              },
            ]
          : [];
      });
      if (csvRows.length === 0) {
        setError("Nothing to export with these filters.");
        return;
      }
      downloadBlob(
        new Blob([volunteerCsv(csvRows, startDate)], {
          type: "text/csv;charset=utf-8;",
        }),
        `${hackathonName.replace(/[^a-z0-9]/gi, "_").toLowerCase()}_volunteers.csv`,
      );
      setError(null);
    } catch (e) {
      setError(errorText(e) || "The export didn't go through.");
    } finally {
      setExporting(false);
    }
  }

  return (
    <div className="space-y-10">
      <section className="flex flex-col sm:flex-row justify-between items-start sm:items-end gap-4">
        <div>
          <h2 className={sectionTitle}>Volunteers</h2>
          <p className={`mt-2 ${meta}`}>
            {counts.approved} approved · {counts.pending} pending ·{" "}
            {counts.declined} declined · {counts.withdrawn} withdrawn
          </p>
          <p className={`mt-1 max-w-xl ${meta}`}>
            Volunteers with the volunteer role can&apos;t use the check-in tools
            until you check them in: scan their pass at the registration desk,
            or use Check in on their row.
          </p>
          <p className={`mt-1 max-w-xl ${meta}`}>
            Approving doesn&apos;t give check-in scanner access. Grant that on
            the{" "}
            <Link href="/admin/staff" className={textLink}>
              Staff page
            </Link>
            .
          </p>
        </div>
        <button
          type="button"
          onClick={exportCsv}
          disabled={exporting || everyone === 0}
          className={btnSecondary}
        >
          <Download size={16} strokeWidth={1.75} aria-hidden="true" />
          {exporting ? "Exporting…" : "Export CSV"}
        </button>
      </section>

      {error && <Alert rule>{error}</Alert>}

      {everyone === 0 ? (
        <EmptyState>
          No volunteer applications yet. The apply link on hacklytics.io goes to
          the volunteer page for this edition.
        </EmptyState>
      ) : (
        <>
          <section className="space-y-10">
            <div
              role="group"
              aria-label="Filter volunteers by type"
              className="flex flex-wrap items-center gap-2"
            >
              <span className={`mr-1 ${meta}`}>Type</span>
              {([null, ...VOLUNTEER_MODES.map((m) => m.id)] as const).map((m) => {
                const count = m ? coverage.byMode[m] : undefined;
                return (
                  <button
                    key={m ?? "all"}
                    type="button"
                    aria-pressed={modeFilter === m}
                    onClick={() => setModeFilter(m)}
                    className={modeFilter === m ? btnInk : btnSecondary}
                  >
                    {m ? volunteerModeLabel(m) : "All types"}
                    {count ? ` (${count.approved + count.pending})` : ""}
                  </button>
                );
              })}
            </div>

            <div>
              <h3 className={sectionTitle}>In person</h3>
              <p className={`mt-1 ${meta}`}>
                Volunteers who chose in person or both. Press a row to filter
                the list.
              </p>
              <div className="mt-4 grid gap-x-12 gap-y-8 md:grid-cols-2">
                <CoverageList
                  title="Time blocks"
                  note="Who could cover each one."
                >
                  {VOLUNTEER_BLOCKS.map((b) => (
                    <CoverageRow
                      key={b.id}
                      label={volunteerBlockLabel(b.id, startDate)}
                      count={coverage.blocks[b.id]}
                      pressed={block === b.id}
                      onPress={() => setBlock(block === b.id ? null : b.id)}
                    />
                  ))}
                </CoverageList>
                <CoverageList
                  title="Roles"
                  note="Volunteers who left roles blank are happy anywhere, and are not counted here."
                >
                  {VOLUNTEER_ROLES.map((r) => (
                    <CoverageRow
                      key={r.id}
                      label={r.label}
                      count={coverage.roles[r.id]}
                      pressed={role === r.id}
                      onPress={() => setRole(role === r.id ? null : r.id)}
                    />
                  ))}
                </CoverageList>
              </div>
            </div>

            <div>
              <h3 className={sectionTitle}>Online mentors</h3>
              <p className={`mt-1 ${meta}`}>
                Volunteers who chose online mentor or both. Hours are Eastern
                time.
              </p>
              <div className="mt-4 grid gap-x-12 gap-y-8 md:grid-cols-2">
                <CoverageList
                  title="Hours online"
                  note="Who could be reachable in each window."
                >
                  {VOLUNTEER_ONLINE_BLOCKS.map((b) => (
                    <CoverageRow
                      key={b.id}
                      label={volunteerOnlineBlockLabel(b.id, startDate)}
                      count={coverage.onlineBlocks[b.id]}
                      pressed={onlineBlock === b.id}
                      onPress={() =>
                        setOnlineBlock(onlineBlock === b.id ? null : b.id)
                      }
                    />
                  ))}
                </CoverageList>
                <CoverageList
                  title="Topics"
                  note="What hackers could ask about, and who could answer."
                >
                  {VOLUNTEER_TOPICS.map((t) => (
                    <CoverageRow
                      key={t.id}
                      label={t.label}
                      count={coverage.topics[t.id]}
                      pressed={topic === t.id}
                      onPress={() => setTopic(topic === t.id ? null : t.id)}
                    />
                  ))}
                </CoverageList>
              </div>
            </div>
          </section>

          <section className={sectionRule}>
            <div
              role="group"
              aria-label="Filter volunteers by status"
              className="mb-4 flex flex-wrap items-center gap-2"
            >
              {([null, ...VOLUNTEER_STATUSES] as const).map((s) => (
                <button
                  key={s ?? "all"}
                  type="button"
                  aria-pressed={statusFilter === s}
                  onClick={() => setStatusFilter(s)}
                  className={statusFilter === s ? btnInk : btnSecondary}
                >
                  {s ? STATUS_LABEL[s] : "All"}
                </button>
              ))}
              {filtered && (
                <button
                  type="button"
                  onClick={() => {
                    setStatusFilter(null);
                    setModeFilter(null);
                    setRole(null);
                    setBlock(null);
                    setTopic(null);
                    setOnlineBlock(null);
                  }}
                  className={textLink}
                >
                  Clear filters
                </button>
              )}
            </div>
            {showing.length > 0 && (
              <p className={`mb-4 ${meta}`}>Showing {showing.join(", ")}.</p>
            )}

            {applications.length === 0 ? (
              <EmptyState>No volunteers match these filters.</EmptyState>
            ) : (
              <ul className="border-t border-[var(--border-subtle)]">
                {applications.map((app) => {
                  const isOpen = openId === app.id;
                  const name =
                    app.user?.name || app.user?.email || "Unnamed volunteer";
                  const answers = app.answers && volunteerAnswers(app.answers);
                  const status = VOLUNTEER_STATUSES.find(
                    (s) => s === app.status,
                  );
                  const offered = [
                    volunteerModeLabel(app.mode),
                    answers && isInPerson(answers)
                      ? `${answers.availability.length} of ${VOLUNTEER_BLOCKS.length} blocks`
                      : null,
                    answers && isOnline(answers)
                      ? `${answers.topics.length} ${answers.topics.length === 1 ? "topic" : "topics"}`
                      : null,
                    answers && isInPerson(answers)
                      ? answers.roles.length
                        ? `${answers.roles.length} ${answers.roles.length === 1 ? "role" : "roles"}`
                        : "any role"
                      : null,
                  ];
                  return (
                    <li
                      key={app.id}
                      className="border-b border-[var(--border-subtle)]"
                    >
                      <div className="flex flex-col gap-4 py-4 sm:flex-row sm:items-center">
                        <div className="flex min-w-0 flex-1 items-center gap-3">
                          <Image
                            unoptimized
                            src={app.user?.image || "/avatars/default.svg"}
                            alt=""
                            width={36}
                            height={36}
                            className="shrink-0 rounded-full bg-[var(--bg-secondary)]"
                          />
                          <div className="min-w-0">
                            <p className={`${itemTitle} truncate text-[17px]`}>
                              {name}
                            </p>
                            <p className={`truncate ${meta}`}>
                              {[app.user?.email, ...offered]
                                .filter(Boolean)
                                .join(" · ")}
                            </p>
                          </div>
                        </div>
                        <div className="flex flex-wrap items-center gap-x-4 gap-y-2 sm:shrink-0">
                          <span className="flex items-center gap-4 sm:min-w-56">
                            <span
                              className={`${statusClass(status ? STATUS_TONE[status] : "neutral")} whitespace-nowrap`}
                            >
                              {status ? STATUS_LABEL[status] : app.status}
                            </span>
                            {app.status === "approved" && (
                              <span
                                className={`${statusClass(
                                  app.checkedInAt ? "success" : "neutral",
                                )} whitespace-nowrap`}
                              >
                                {app.checkedInAt
                                  ? "Checked in"
                                  : "Not checked in"}
                              </span>
                            )}
                          </span>
                          <button
                            type="button"
                            aria-expanded={isOpen}
                            onClick={() => setOpenId(isOpen ? null : app.id)}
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
                          {app.status === "approved" && (
                            <button
                              type="button"
                              disabled={setCheckedIn.isPending}
                              onClick={() =>
                                setCheckedIn.mutate({
                                  hackathonId,
                                  applicationId: app.id,
                                  checkedIn: !app.checkedInAt,
                                })
                              }
                              className={btnSecondary}
                            >
                              {app.checkedInAt ? "Undo check-in" : "Check in"}
                            </button>
                          )}
                          {app.status !== "approved" &&
                            app.status !== "withdrawn" && (
                              <button
                                type="button"
                                disabled={decide.isPending}
                                onClick={() =>
                                  decide.mutate({
                                    applicationId: app.id,
                                    decision: "approved",
                                  })
                                }
                                className={btnInk}
                              >
                                Approve
                              </button>
                            )}
                          {app.status !== "declined" &&
                            app.status !== "withdrawn" && (
                              <button
                                type="button"
                                disabled={decide.isPending}
                                onClick={() =>
                                  decide.mutate({
                                    applicationId: app.id,
                                    decision: "declined",
                                  })
                                }
                                className={btnSecondary}
                              >
                                Decline
                              </button>
                            )}
                        </div>
                      </div>
                      {isOpen && (
                        <div className="pb-4">
                          {answers && (
                            <VolunteerSummary
                              answers={answers}
                              startDate={startDate}
                            />
                          )}
                          <p className={`mt-3 ${meta}`}>
                            Applied{" "}
                            {app.createdAt &&
                              toDate(app.createdAt).toLocaleString()}
                          </p>
                        </div>
                      )}
                    </li>
                  );
                })}
              </ul>
            )}
          </section>
        </>
      )}
    </div>
  );
}
