"use client";

import Link from "next/link";
import {
  editionDates,
  editionStatus,
} from "@/components/admin/hackathons/constants";
import { PageHeader } from "@/components/portal/page/PageHeader";
import { useQuery } from "@connectrpc/connect-query";
import { ChevronRight } from "lucide-react";

import { AdminService } from "@query/contract/gen/query/v1/admin_pb";
import { HackathonService } from "@query/contract/gen/query/v1/hackathon_pb";
import { Alert } from "@query/ui/Alert";
import {
  adminPage,
  btnSecondary,
  itemTitle,
  meta,
  status,
  textLink,
} from "@query/ui/classes";
import { EmptyState } from "@query/ui/EmptyState";
import { Skeleton } from "@query/ui/Skeleton";

// Judging is run per edition. AdminLayout gates this page to staff.
export default function AdminJudgingPage() {
  const {
    data: hackathons,
    isLoading,
    isError,
    refetch,
  } = useQuery(HackathonService.method.list, { limit: 50 });
  // How far judging has got, for the editions that are running. Keyed by name;
  // an edition that is not open, closed or live has no row and shows none.
  const { data: live } = useQuery(AdminService.method.hackathonLive);
  const progress = new Map(live?.items.map((e) => [e.edition, e] as const));

  return (
    <main className={adminPage}>
      <PageHeader
        variant="admin"
        title="Judging"
        dek="Pick an edition to run its judging: projects, rooms, schedule, launch and results."
        actions={
          <Link href="/admin/judging/interest" className={btnSecondary}>
            Judge interest
          </Link>
        }
      />

      {isLoading ? (
        <div className="space-y-4" aria-busy="true">
          <Skeleton className="h-20 w-full rounded-[var(--radius-md)]" />
          <Skeleton className="h-20 w-full rounded-[var(--radius-md)]" />
        </div>
      ) : isError ? (
        <div className="flex flex-col items-start gap-4">
          <Alert rule>Couldn&apos;t load the editions.</Alert>
          <button
            type="button"
            onClick={() => refetch()}
            className={btnSecondary}
          >
            Try again
          </button>
        </div>
      ) : !hackathons || hackathons.items.length === 0 ? (
        <EmptyState
          action={
            <Link href="/admin/hackathons" className={textLink}>
              Create one in Hackathons
            </Link>
          }
        >
          No editions yet. Judging is set up per edition.
        </EmptyState>
      ) : (
        <ul className="border-t border-[var(--border-subtle)]">
          {hackathons.items.map((h) => {
            const conf = editionStatus(h.status);
            const running = progress.get(h.name);
            return (
              <li key={h.id} className="border-b border-[var(--border-subtle)]">
                <Link
                  href={`/admin/judging/${h.id}`}
                  className="flex min-h-11 items-center gap-4 py-4 transition-colors hover:bg-[var(--bg-secondary)]"
                >
                  <div className="min-w-0 flex-1">
                    <p className={`${itemTitle} truncate`}>{h.name}</p>
                    <p className={`mt-1 ${meta}`}>
                      <span className={status(conf.tone)}>{conf.label}</span>
                      {h.startDate && (
                        <>
                          {" · "}
                          {editionDates(h.startDate, h.endDate)}
                        </>
                      )}
                      {running && running.judgingProjects > 0 && (
                        <span className="tabular-nums">
                          {" · "}
                          {running.judgingProjects}{" "}
                          {running.judgingProjects === 1
                            ? "project"
                            : "projects"}{" "}
                          to judge, {running.votes}{" "}
                          {running.votes === 1 ? "score" : "scores"}
                        </span>
                      )}
                    </p>
                  </div>
                  <ChevronRight
                    className="h-4 w-4 shrink-0 text-[var(--text-subtle)]"
                    strokeWidth={1.75}
                    aria-hidden="true"
                  />
                </Link>
              </li>
            );
          })}
        </ul>
      )}
    </main>
  );
}
