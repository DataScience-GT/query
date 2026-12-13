"use client";

import {
  itemTitle,
  label,
  sectionRule,
  sectionTitle,
} from "@query/ui/classes";
import { EmptyState } from "@query/ui/EmptyState";
import { Skeleton } from "@query/ui/Skeleton";
import { useQuery } from "@connectrpc/connect-query";
import { HackathonAdminService } from "@query/contract/gen/query/v1/hackathon_admin_pb";

const statValue =
  "mt-1 font-[family-name:var(--font-display)] text-[32px] md:text-[40px] font-semibold leading-tight tabular-nums text-[var(--text-primary)]";

export function AnalyticsTab({ hackathonId }: { hackathonId: string }) {
  const { data: analytics, isLoading } = useQuery(
    HackathonAdminService.method.analytics,
    {
      hackathonId,
    },
  );

  if (isLoading)
    return (
      <div className="space-y-6" aria-busy="true">
        <Skeleton className="h-8 w-64" />
        <Skeleton className="h-24" />
      </div>
    );
  if (!analytics)
    return (
      <EmptyState className="py-20">
        No analytics for this edition yet.
      </EmptyState>
    );

  const breakdown = analytics.statusBreakdown;
  const statusCounts = [
    ["approved", breakdown?.approved ?? 0],
    ["pending", breakdown?.pending ?? 0],
    ["rejected", breakdown?.rejected ?? 0],
    ["waitlisted", breakdown?.waitlisted ?? 0],
    ["checked_in", breakdown?.checkedIn ?? 0],
  ] as const;

  const row =
    "flex items-baseline justify-between gap-6 border-b border-[var(--border-subtle)] py-2.5 text-[15px]";

  return (
    <div className="space-y-10">
      <section>
        <h2 className={sectionTitle}>Registration overview</h2>
        <dl className="mt-5 grid grid-cols-2 gap-x-6 gap-y-6 sm:flex sm:flex-wrap sm:gap-x-0">
          <div className="sm:pr-8">
            <dt className={label}>Total registrations</dt>
            <dd className={statValue}>{analytics.totalRegistrations}</dd>
          </div>
          {statusCounts.map(([status, count]) => (
            <div
              key={status}
              className="sm:border-l sm:border-[var(--border-subtle)] sm:px-8"
            >
              <dt className={`truncate first-letter:uppercase ${label}`}>
                {status.replace(/_/g, " ")}
              </dt>
              <dd className={statValue}>{count}</dd>
            </div>
          ))}
        </dl>
      </section>

      <div className={`grid grid-cols-1 md:grid-cols-2 gap-10 ${sectionRule}`}>
        <section>
          <h3 className={itemTitle}>Shirt sizes</h3>
          {Object.keys(analytics.shirtSizes).length === 0 ? (
            <EmptyState className="mt-3">
              No shirt sizes yet. They appear as people register.
            </EmptyState>
          ) : (
            <ul className="mt-3">
              {Object.entries(analytics.shirtSizes)
                .sort((a, b) => b[1] - a[1])
                .map(([size, count]) => (
                  <li key={size} className={row}>
                    <span className="text-[var(--text-muted)]">{size}</span>
                    <span className="tabular-nums text-[var(--text-primary)]">
                      {count}
                    </span>
                  </li>
                ))}
            </ul>
          )}
        </section>

        <section>
          <h3 className={itemTitle}>Dietary restrictions</h3>
          {Object.keys(analytics.dietaryRestrictions).length === 0 ? (
            <EmptyState className="mt-3">
              No dietary restrictions reported.
            </EmptyState>
          ) : (
            <ul className="mt-3">
              {Object.entries(analytics.dietaryRestrictions)
                .sort((a, b) => b[1] - a[1])
                .map(([res, count]) => (
                  <li key={res} className={row}>
                    <span className="inline-block text-[var(--text-muted)] first-letter:uppercase">
                      {res.replace(/_/g, " ")}
                    </span>
                    <span className="tabular-nums text-[var(--text-primary)]">
                      {count}
                    </span>
                  </li>
                ))}
            </ul>
          )}
        </section>
      </div>
    </div>
  );
}
