"use client";

import Link from "next/link";
import {
  editionDates,
  editionStatus,
} from "@/components/admin/hackathons/constants";
import { adminHackathonPath } from "@/lib/hackathon-slug";
import { errorText } from "@/lib/rpc/errors";
import { READ_ONLY_TITLE, useReadOnly } from "@/lib/use-portal-context";
import {
  createConnectQueryKey,
  useMutation,
  useQuery,
} from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { Eye, EyeOff } from "lucide-react";

import type { HackathonServiceHackathon } from "@query/contract/gen/query/v1/hackathon_pb";
import { HackathonCheckInService } from "@query/contract/gen/query/v1/hackathon_checkin_pb";
import { HackathonService } from "@query/contract/gen/query/v1/hackathon_pb";
import { Alert } from "@query/ui/Alert";
import {
  body,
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
  const dashboardPath = adminHackathonPath(hackathon.name, hackathon.id);
  const pill = editionStatus(hackathon.status);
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
              <dd className="mt-1 text-[15px] text-[var(--text-primary)] tabular-nums">
                {editionDates(hackathon.startDate, hackathon.endDate) ||
                  "No dates"}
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
                  <span className="font-[family-name:var(--font-display)] text-xl leading-tight font-semibold text-[var(--text-primary)] tabular-nums">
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

          {/* A sliver at 2% reads as a rendering fault, so the bar waits until
              there is something to show; the count above says the rest. */}
          {seatsFilled !== null && seatsFilled >= 10 && (
            <div className="mt-5 h-1 w-full overflow-hidden rounded-full bg-[var(--bg-secondary)]">
              <div
                className="bg-accent h-full transition-[width] duration-500"
                style={{ width: `${Math.min(100, seatsFilled)}%` }}
              />
            </div>
          )}

          <div className="mt-8 border-t border-[var(--border-subtle)] pt-6">
            <div className="flex flex-wrap items-baseline justify-between gap-2">
              <h4 className={itemTitle}>Schedule</h4>
              {events && events.items.length > 0 && (
                <Link href={`${dashboardPath}#schedule`} className={textLink}>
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
                  <Link href={`${dashboardPath}#schedule`} className={textLink}>
                    Add the first event
                  </Link>
                }
              >
                No schedule yet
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
                    <p className="mt-1 text-[13px] text-[var(--text-muted)] tabular-nums">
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
                      href={`${dashboardPath}#schedule`}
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
          {/* Delete lives in Edit, at the bottom, where a stray tap does not reach it. */}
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
                    ? "Hides it from the public, /judge/register and /scan. Staff judging tools still show it."
                    : "Hidden from the public, /judge/register and /scan."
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
            <button
              type="button"
              onClick={() => {
                updateMutation.mutate({
                  id: hackathon.id,
                  judgeApplicationsClosed: !hackathon.judgeApplicationsClosed,
                });
              }}
              disabled={readOnly}
              className={btnSecondary}
              title={readOnly ? READ_ONLY_TITLE : undefined}
            >
              {hackathon.judgeApplicationsClosed
                ? "Judge applications closed"
                : "Judge applications open"}
            </button>
            {updateMutation.error && (
              <Alert size={13} className="basis-full">
                {errorText(updateMutation.error)}
              </Alert>
            )}
            {!hackathon.isPublic && (
              <p className="basis-full text-[13px] text-[var(--warning)]">
                Hidden from judge sign-up and /scan.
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
              Open judging
            </Link>
            <Link
              href={dashboardPath}
              className={`order-first col-span-2 sm:order-none ${btnSecondary}`}
            >
              Open edition
            </Link>
          </div>
        </div>
      </div>
    </article>
  );
}
