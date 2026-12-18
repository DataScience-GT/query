"use client";

import { useQuery } from "@connectrpc/connect-query";

import { AdminService } from "@query/contract/gen/query/v1/admin_pb";
import { HackathonAdminService } from "@query/contract/gen/query/v1/hackathon_admin_pb";
import { HackathonService } from "@query/contract/gen/query/v1/hackathon_pb";
import { itemTitle, meta, sectionRule, sectionTitle } from "@query/ui/classes";
import { EmptyState } from "@query/ui/EmptyState";
import { Skeleton } from "@query/ui/Skeleton";
import { StatTile, StatTileSkeleton } from "@query/ui/StatTile";

const row =
  "flex items-baseline justify-between gap-6 border-b border-[var(--border-subtle)] py-2.5 text-[15px]";

const PHASES: Record<string, string> = {
  open: "Registration open",
  closed: "Registration closed",
  in_progress: "Live",
};

/**
 * The numbers for one edition: who applied and where they stand, what is
 * happening now (scans, projects, judging), and the logistics counts. The live
 * block is the one the club analytics page used to carry for every edition;
 * here it belongs to the edition it counts.
 */
export function AnalyticsTab({ hackathonId }: { hackathonId: string }) {
  const { data: analytics, isLoading } = useQuery(
    HackathonAdminService.method.analytics,
    {
      hackathonId,
    },
  );
  const { data: hackathon } = useQuery(HackathonService.method.getById, {
    id: hackathonId,
  });
  // The live counts are keyed by edition name and cover open, closed and
  // in-progress editions; an edition outside those has no live block.
  const live = useQuery(AdminService.method.hackathonLive, undefined, {
    refetchInterval: 15000,
  });
  const edition = live.data?.items.find((e) => e.edition === hackathon?.name);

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
        No numbers for this edition yet. They appear once people register.
      </EmptyState>
    );

  const breakdown = analytics.statusBreakdown;
  const judgingIdle =
    !!edition &&
    edition.judgingActive &&
    edition.judgingProjects > 0 &&
    edition.votes === 0;

  return (
    <div className="space-y-10">
      <section>
        <h2 className={sectionTitle}>Registrations</h2>
        <dl className="mt-6 grid grid-cols-2 gap-x-6 gap-y-8 sm:grid-cols-3 lg:grid-cols-6">
          <StatTile dense title="Total" value={analytics.totalRegistrations} />
          <StatTile
            dense
            title="Under review"
            value={breakdown?.pending ?? 0}
          />
          <StatTile dense title="Accepted" value={breakdown?.approved ?? 0} />
          <StatTile
            dense
            title="Not accepted"
            value={breakdown?.rejected ?? 0}
          />
          <StatTile
            dense
            title="Waitlisted"
            value={breakdown?.waitlisted ?? 0}
          />
          <StatTile
            dense
            title="Checked in"
            value={breakdown?.checkedIn ?? 0}
          />
        </dl>
      </section>

      <section className={sectionRule}>
        <h2 className={sectionTitle}>Right now</h2>
        {live.isPending ? (
          <dl className="mt-6 grid grid-cols-2 gap-x-6 gap-y-8 sm:grid-cols-4">
            {[1, 2, 3, 4].map((i) => (
              <StatTileSkeleton key={i} />
            ))}
          </dl>
        ) : !edition ? (
          <EmptyState className="mt-3">
            Live counts show while registration is open and during the event.
          </EmptyState>
        ) : (
          <>
            <p className={`mt-2 ${meta}`}>
              {PHASES[edition.phase] ?? edition.phase}. Updates every 15
              seconds.
            </p>
            {judgingIdle && (
              <p className="mt-3 max-w-2xl text-[15px] text-[var(--text-primary)]">
                Judging is on and no scores have landed.
              </p>
            )}
            <dl className="mt-6 grid grid-cols-2 gap-x-6 gap-y-8 sm:grid-cols-4">
              <StatTile
                title="Badge scans today"
                value={edition.checkinsToday}
                subtitle="Since midnight Eastern"
              />
              <StatTile title="Projects submitted" value={edition.projects} />
              <StatTile
                title="Judging tables"
                value={edition.judgingProjects}
              />
              <StatTile title="Judge scores" value={edition.votes} />
            </dl>
          </>
        )}
      </section>

      <div className={`grid grid-cols-1 gap-10 md:grid-cols-2 ${sectionRule}`}>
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
                    <span className="text-[var(--text-primary)] tabular-nums">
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
                    <span className="text-[var(--text-primary)] tabular-nums">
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
