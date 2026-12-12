"use client";

import { venueFormat } from "@/lib/venue-time";
import Link from "next/link";
import {
  READ_ONLY_TITLE,
  usePortalContext,
  useReadOnly,
} from "@/lib/use-portal-context";
import { Eye, EyeOff } from "lucide-react";
import {
  body,
  btnDanger,
  btnPrimary,
  btnSecondary,
  itemTitle,
  label,
  meta,
  object,
  sectionTitle,
  status as statusPill,
  textLink,
} from "@query/ui/classes";
import { EmptyState } from "@query/ui/EmptyState";
import { Skeleton } from "@query/ui/Skeleton";
import { adminHackathonPath } from "@/lib/hackathon-slug";
import { STATUS_PILL } from "@/components/admin/hackathons/constants";
import {
  useQuery,
  useMutation,
  createConnectQueryKey,
} from "@connectrpc/connect-query";
import { HackathonCheckInService } from "@query/contract/gen/query/v1/hackathon_checkin_pb";
import { HackathonService } from "@query/contract/gen/query/v1/hackathon_pb";
import type { HackathonServiceHackathon } from "@query/contract/gen/query/v1/hackathon_pb";
import { errorText } from "@/lib/rpc/errors";
import { useQueryClient } from "@tanstack/react-query";

export function HackathonCard({
  hackathon,
  onEdit,
  onStatusChange,
}: {
  hackathon: HackathonServiceHackathon;
  onEdit: () => void;
  onStatusChange: (s: string) => void;
}) {
  const queryClient = useQueryClient();
  const readOnly = useReadOnly();
  const { data: portalContext } = usePortalContext();
  // hackathon.delete is super-admin only; other staff would only meet the refusal.
  const canDelete = portalContext?.role === "super_admin";
  const dashboardPath = adminHackathonPath(hackathon.name, hackathon.id);
  const pill = STATUS_PILL[hackathon.status] ?? STATUS_PILL.draft;
  const announced = hackathon.status === "announced";
  const seatsFilled =
    !announced && hackathon.maxParticipants
      ? (hackathon.currentParticipants / hackathon.maxParticipants) * 100
      : null;

  const { data: events, isLoading: eventsLoading } = useQuery(
    HackathonCheckInService.method.getEvents,
    { hackathonId: hackathon.id },
  );
  const { data: interestCount } = useQuery(
    HackathonService.method.interestCount,
    { hackathonId: hackathon.id },
    { enabled: hackathon.status === "announced" },
  );

  const updateMutation = useMutation(HackathonService.method.update, {
    onSuccess: () => {
      queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: HackathonService.method.listAll,
          cardinality: undefined,
        }),
      });
      onStatusChange(hackathon.status);
    },
  });

  const deleteMutation = useMutation(HackathonService.method.delete, {
    onSuccess: () => {
      queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: HackathonService.method.listAll,
          cardinality: undefined,
        }),
      });
    },
    // A mistyped name and a blocking paid-membership reference both come back
    // here. Silently doing nothing would read as "deleted".
    onError: (error) => window.alert(errorText(error)),
  });

  return (
    <article className={`${object} p-5 md:p-8`}>
      <div className="flex flex-col gap-8">
        <div className="min-w-0">
          <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
            <Link
              href={dashboardPath}
              className="decoration-accent decoration-2 underline-offset-[5px] hover:underline"
            >
              <h3 className={sectionTitle}>{hackathon.name}</h3>
            </Link>
            <span className={statusPill(pill.tone)}>{pill.label}</span>
          </div>
          {hackathon.description && (
            <p className={`mt-2 line-clamp-4 max-w-3xl ${body}`}>
              {hackathon.description}
            </p>
          )}

          <dl className="mt-6 grid grid-cols-1 gap-y-4 sm:grid-cols-3 sm:gap-x-8">
            <div className="min-w-0">
              <dt className={label}>Location</dt>
              <dd className="mt-1 truncate text-[15px] text-[var(--text-primary)]">
                {hackathon.location || "No location"}
              </dd>
            </div>
            <div className="min-w-0 sm:border-l sm:border-[var(--border-subtle)] sm:pl-8">
              <dt className={label}>Dates</dt>
              <dd className="mt-1 text-[15px] tabular-nums text-[var(--text-primary)]">
                {hackathon.startDate && venueFormat(hackathon.startDate)} –{" "}
                {hackathon.endDate && venueFormat(hackathon.endDate)}
              </dd>
            </div>
            <div className="min-w-0 sm:border-l sm:border-[var(--border-subtle)] sm:pl-8">
              <dt className={label}>
                {announced ? "Interest list" : "Participants"}
              </dt>
              <dd className="mt-1 flex flex-wrap items-baseline gap-x-3">
                {announced && interestCount === undefined ? (
                  <Skeleton className="h-7 w-36" />
                ) : (
                  <span className="font-[family-name:var(--font-display)] text-[22px] font-semibold leading-tight tabular-nums text-[var(--text-primary)]">
                    {announced
                      ? `${interestCount?.value} interested`
                      : `${hackathon.currentParticipants}${
                          hackathon.maxParticipants
                            ? ` of ${hackathon.maxParticipants}`
                            : " registered"
                        }`}
                  </span>
                )}
                {seatsFilled !== null && (
                  <span className={`tabular-nums ${meta}`}>
                    {Math.round(seatsFilled)}% full
                  </span>
                )}
              </dd>
            </div>
          </dl>

          {seatsFilled !== null && (
            <div className="mt-5 h-1 w-full overflow-hidden rounded-full bg-[var(--bg-secondary)]">
              <div
                className="h-full bg-accent transition-[width] duration-500"
                style={{
                  width: `${seatsFilled === 0 ? 0 : Math.min(100, Math.max(4, seatsFilled))}%`,
                }}
              />
            </div>
          )}

          <div className="mt-8 border-t border-[var(--border-subtle)] pt-6">
            <div className="flex flex-wrap items-baseline justify-between gap-2">
              <h4 className={itemTitle}>Schedule</h4>
              {events && events.items.length > 0 && (
                <Link href={`${dashboardPath}#events`} className={textLink}>
                  Manage schedule ({events.items.length})
                </Link>
              )}
            </div>

            {eventsLoading ? (
              <Skeleton className="mt-3 h-16" />
            ) : !events || events.items.length === 0 ? (
              <EmptyState
                className="mt-2"
                action={
                  <Link href={`${dashboardPath}#events`} className={textLink}>
                    Add the first event
                  </Link>
                }
              >
                No schedule yet. Workshops and meals for this edition go here.
                Club meetings stay on Club hub.
              </EmptyState>
            ) : (
              <ul className="mt-2 grid grid-cols-1 md:grid-cols-2 md:gap-x-8">
                {events.items.slice(0, 4).map((event) => (
                  <li
                    key={event.id}
                    className="min-w-0 border-b border-[var(--border-subtle)] py-3"
                  >
                    <p className="truncate text-[15px] font-semibold text-[var(--text-primary)]">
                      {event.name}
                    </p>
                    <p className={`mt-0.5 truncate ${meta}`}>
                      <span className="capitalize">
                        {event.type.replace("_", " ")}
                      </span>
                      {event.location ? ` · ${event.location}` : ""}
                    </p>
                    <p className="mt-1 text-[13px] tabular-nums text-[var(--text-muted)]">
                      {event.attendeeCount || 0} checked in ·{" "}
                      {hackathon.currentParticipants > 0
                        ? Math.round(
                            ((event.attendeeCount || 0) /
                              hackathon.currentParticipants) *
                              100,
                          )
                        : 0}
                      % of registrants
                    </p>
                  </li>
                ))}
                {events.items.length > 4 && (
                  <li className="pt-3 md:col-span-2">
                    <Link
                      href={`${dashboardPath}#events`}
                      className="text-[13px] text-[var(--text-subtle)] transition-colors hover:text-[var(--text-primary)]"
                    >
                      {events.items.length - 4} more{" "}
                      {events.items.length - 4 === 1 ? "event" : "events"}. View
                      the full schedule
                    </Link>
                  </li>
                )}
              </ul>
            )}
          </div>
        </div>

        <div className="flex flex-col-reverse gap-6 border-t border-[var(--border-subtle)] pt-6 sm:flex-row sm:flex-wrap sm:items-center sm:justify-between">
          {/* Left group: Visibility, with Delete kept away from the primary action */}
          <div className="flex flex-wrap items-center gap-3">
            <button
              type="button"
              onClick={() => {
                updateMutation.mutate({
                  id: hackathon.id,
                  isPublic: !hackathon.isPublic,
                });
              }}
              disabled={readOnly}
              className={btnSecondary}
              title={
                readOnly
                  ? READ_ONLY_TITLE
                  : hackathon.isPublic
                    ? "Hiding removes this edition from the public funnel and from /judge/register and /scan. Staff judging tools keep showing it."
                    : "Hidden: invisible on the public funnel, /judge/register and /scan. Staff judging tools still show it."
              }
            >
              {hackathon.isPublic ? (
                <Eye
                  className="h-4 w-4"
                  strokeWidth={1.75}
                  aria-hidden="true"
                />
              ) : (
                <EyeOff
                  className="h-4 w-4"
                  strokeWidth={1.75}
                  aria-hidden="true"
                />
              )}
              {hackathon.isPublic ? "Public" : "Hidden"}
            </button>
            {canDelete && (
              <button
                type="button"
                onClick={() => {
                  // Typing the name, not clicking OK. Deleting an edition takes
                  // every participant, team, project and judge vote with it, and
                  // a confirm() dialog is one stray Enter key away from doing it.
                  const typed = window.prompt(
                    `This deletes "${hackathon.name}" and every participant, team, project and vote attached to it. This cannot be undone.\n\nType the hackathon's name to confirm:`,
                  );
                  if (typed === null) return;
                  deleteMutation.mutate({
                    hackathonId: hackathon.id,
                    confirmName: typed,
                  });
                }}
                disabled={readOnly || deleteMutation.isPending}
                title={readOnly ? READ_ONLY_TITLE : undefined}
                className={btnDanger}
              >
                {deleteMutation.isPending ? "Deleting…" : "Delete"}
              </button>
            )}
            {!hackathon.isPublic && (
              <p className="basis-full text-[13px] text-[var(--warning)]">
                Hidden. Judges can&apos;t find it at /judge/register, and it
                isn&apos;t listed on /scan.
              </p>
            )}
          </div>

          <div className="grid grid-cols-2 gap-3 sm:flex sm:flex-wrap sm:items-center">
            <button
              type="button"
              onClick={onEdit}
              disabled={readOnly}
              title={readOnly ? READ_ONLY_TITLE : undefined}
              className={btnSecondary}
            >
              Edit
            </button>
            <Link
              href={`/admin/judging/${hackathon.id}`}
              className={btnSecondary}
            >
              Judging
            </Link>
            <Link
              href={dashboardPath}
              className={`col-span-2 order-first sm:order-none ${btnPrimary}`}
            >
              Open dashboard
            </Link>
          </div>
        </div>
      </div>
    </article>
  );
}
