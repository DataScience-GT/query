"use client";

import { venueFormat } from "@/lib/venue-time";
import Link from "next/link";
import { ChevronRight } from "lucide-react";
import { hackathonStatus } from "@/lib/hackathon-status";
import {
  adminPage,
  adminTitle,
  body,
  itemTitle,
  meta,
  pageDek,
  sectionRule,
  status,
  textLink,
} from "@query/ui/classes";
import { EmptyState } from "@query/ui/EmptyState";
import { useQuery } from "@connectrpc/connect-query";
import { HackathonService } from "@query/contract/gen/query/v1/hackathon_pb";

// Judging is run per edition. AdminLayout gates this page to staff.
export default function AdminJudgingPage() {
  const {
    data: hackathons,
    isLoading,
    isError,
    refetch,
  } = useQuery(HackathonService.method.list, { limit: 50 });

  return (
    <div className={adminPage}>
      <header className="mb-8">
        <h1 className={adminTitle}>Judging</h1>
        <p className={pageDek}>
          Pick an edition to open its judging console: projects, challenges,
          rooms, the schedule, launch and results. Each edition&apos;s judge
          roster is on its hackathon page, under Judges. People who only left
          their details on the Hacklytics site are under{" "}
          <Link href="/admin/judging/interest" className={textLink}>
            Judge interest
          </Link>
          .
        </p>
      </header>

      <section className={sectionRule}>
        {isLoading ? (
          <p className={body}>Loading editions…</p>
        ) : isError ? (
          <p className={body}>
            Could not load the editions.{" "}
            <button
              type="button"
              onClick={() => refetch()}
              className={textLink}
            >
              Try again
            </button>
          </p>
        ) : !hackathons || hackathons.items.length === 0 ? (
          <EmptyState>
            No editions yet. Create one from{" "}
            <Link href="/admin/hackathons" className={textLink}>
              Hackathons
            </Link>{" "}
            first.
          </EmptyState>
        ) : (
          <ul className="border-t border-[var(--border-subtle)]">
            {hackathons.items.map((h) => {
              const conf = hackathonStatus(h.status);
              return (
                <li
                  key={h.id}
                  className="border-b border-[var(--border-subtle)]"
                >
                  <Link
                    href={`/admin/judging/${h.id}`}
                    className="flex items-center gap-4 py-4 min-h-11 hover:bg-[var(--bg-secondary)] transition-colors"
                  >
                    <div className="flex-1 min-w-0">
                      <p className={`${itemTitle} truncate`}>{h.name}</p>
                      <p className={`mt-1 ${meta}`}>
                        <span className={status(conf.tone)}>{conf.label}</span>
                        {" · "}
                        {h.startDate &&
                          venueFormat(h.startDate, {
                            month: "short",
                            day: "numeric",
                            year: "numeric",
                          })}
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
      </section>
    </div>
  );
}
