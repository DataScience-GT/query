"use client";

import { useState, useSyncExternalStore } from "react";
import Link from "next/link";
import { formatDateRange } from "@/components/hackathon/date-range";
import { StatusBadge } from "@/components/hackathon/StatusBadge";
import { PageHeader } from "@/components/portal/page/PageHeader";
import { PageLoading } from "@/components/portal/page/PageLoading";
import { registrationOpen } from "@/lib/hackathon-next-step";
import { hackathonSlug } from "@/lib/hackathon-slug";
import { hackathonStatus } from "@/lib/hackathon-status";
import { useLoginRedirect } from "@/lib/use-login-redirect";
import { venueFormat } from "@/lib/venue-time";
import { useQuery } from "@connectrpc/connect-query";
import { useSession } from "next-auth/react";

import { HackathonService } from "@query/contract/gen/query/v1/hackathon_pb";
import { TeamService } from "@query/contract/gen/query/v1/team_pb";
import {
  body,
  btnPrimary,
  btnSecondary,
  chip,
  itemTitle,
  kicker,
  meta,
  object,
  page,
  status,
  tab,
  tabList,
  textLink,
} from "@query/ui/classes";
import { EmptyState } from "@query/ui/EmptyState";

type View = "browse" | "registrations" | "projects";

const VIEWS: { id: View; label: string }[] = [
  { id: "browse", label: "Browse" },
  { id: "registrations", label: "My registrations" },
  { id: "projects", label: "My projects" },
];

// The view lives in the URL hash, so `#registrations` and `#projects` links
// from before keep working and Back steps through the views. Read as an
// external store: the hash is the browser's state, not React's.
function subscribeHash(onChange: () => void) {
  window.addEventListener("hashchange", onChange);
  return () => window.removeEventListener("hashchange", onChange);
}
const readHash = () => window.location.hash.replace("#", "");

// Chips filter a list; under this many editions the list is short enough to read.
const FILTER_FROM = 4;

export default function HackathonsPage() {
  const { data: session, status: authStatus } = useSession();

  const hash = useSyncExternalStore(subscribeHash, readHash, () => "");
  const activeView: View = VIEWS.some((v) => v.id === hash)
    ? (hash as View)
    : "browse";
  const [statusFilter, setStatusFilter] = useState<
    "all" | "open" | "live" | "completed"
  >("all");

  const { data: hackathons, isLoading } = useQuery(
    HackathonService.method.list,
    {},
  );
  const { data: myRegs } = useQuery(
    HackathonService.method.myRegistrations,
    undefined,
    {
      enabled: !!session,
    },
  );

  // Covers solo submissions too, which have no team to read them off.
  const { data: myProjects } = useQuery(
    TeamService.method.myProjects,
    undefined,
    {
      enabled: !!session,
    },
  );
  const projects = myProjects?.items ?? [];

  useLoginRedirect(authStatus);

  if (authStatus === "loading" || isLoading) return <PageLoading />;
  if (!session) return null;

  const regStatusById = new Map(
    myRegs?.items.map((r) => [r.hackathonId, r.registrationStatus]) ?? [],
  );

  const editions = hackathons?.items ?? [];
  // Every edition still taking judges has enough of them.
  const judged = editions.filter((h) =>
    ["announced", "open", "closed", "in_progress"].includes(h.status),
  );
  const judgesFull =
    judged.length > 0 && judged.every((h) => h.judgeApplicationsClosed);
  // Views only earn a tab strip once there is something in them; a first-time
  // visitor sees the editions and nothing else.
  const hasHistory = (myRegs?.items.length ?? 0) > 0 || projects.length > 0;

  const filters = [
    { key: "all", label: "All" },
    { key: "open", label: "Open" },
    { key: "live", label: "Live" },
    { key: "completed", label: "Past" },
  ] as const;

  const filtered = editions.filter((h) => {
    if (statusFilter === "all") return true;
    if (statusFilter === "open") return h.status === "open";
    if (statusFilter === "live") return h.status === "in_progress";
    return h.status === "completed";
  });
  const filterLabel =
    filters.find((f) => f.key === statusFilter)?.label.toLowerCase() ?? "";
  // oxlint-disable-next-line react/purity
  const now = new Date();
  // Only the first edition someone can still apply to gets the filled button;
  // the rest are secondary, so the page has one primary action.
  const firstToRegister = filtered.find(
    (h) => !regStatusById.has(h.id) && registrationOpen(h, now),
  )?.id;

  return (
    <main className={page}>
      <PageHeader
        title="Hackathons"
        dek="Events you can register for, your registrations, and the projects you've submitted."
      />

      {hasHistory && (
        <nav aria-label="Hackathon views" className={tabList}>
          {VIEWS.map((v) => (
            <a
              key={v.id}
              href={`#${v.id}`}
              aria-current={activeView === v.id ? "page" : undefined}
              className={`inline-flex min-h-11 items-center ${tab(activeView === v.id)}`}
            >
              {v.label}
            </a>
          ))}
        </nav>
      )}

      {/* Browse */}
      {activeView === "browse" && (
        <div className={hasHistory ? "mt-6" : ""}>
          {editions.length >= FILTER_FROM && (
            <div className="flex flex-wrap gap-2">
              {filters.map(({ key, label }) => (
                <button
                  key={key}
                  type="button"
                  onClick={() => setStatusFilter(key)}
                  aria-pressed={statusFilter === key}
                  className={`min-h-11 sm:min-h-0 ${chip(statusFilter === key)}`}
                >
                  {label}
                </button>
              ))}
            </div>
          )}

          {editions.length === 0 ? (
            <EmptyState title="No hackathons are listed yet">
              New events show up here when they&apos;re announced.
            </EmptyState>
          ) : filtered.length === 0 ? (
            <EmptyState
              className="mt-8"
              title={`No ${filterLabel} hackathons right now`}
              action={
                <button
                  type="button"
                  onClick={() => setStatusFilter("all")}
                  className={`min-h-11 ${textLink}`}
                >
                  Show all hackathons
                </button>
              }
            >
              Try another filter to see the rest.
            </EmptyState>
          ) : (
            <div
              className={`grid grid-cols-1 gap-4 md:grid-cols-2 lg:grid-cols-3 ${editions.length >= FILTER_FROM ? "mt-6" : ""}`}
            >
              {filtered.map((h) => {
                const conf = hackathonStatus(h.status);
                const regStatus = regStatusById.get(h.id);
                const open = registrationOpen(h, now);
                const action = regStatus
                  ? "View my registration"
                  : open
                    ? "Register"
                    : "View";
                return (
                  <Link
                    href={`/hackathons/${hackathonSlug(h.name)}`}
                    key={h.id}
                    className={`focus-visible:outline-accent flex h-full flex-col gap-3 p-5 transition-colors hover:border-[var(--border-hover)] focus-visible:outline-2 focus-visible:outline-offset-2 ${object}`}
                  >
                    <div className="flex flex-wrap items-center gap-x-4 gap-y-1">
                      <span className={status(conf.tone)}>{conf.label}</span>
                      {regStatus && <StatusBadge status={regStatus} />}
                    </div>

                    <div className="flex-1">
                      {h.theme && <p className={kicker}>{h.theme}</p>}
                      <h2 className={`mt-1 ${itemTitle}`}>{h.name}</h2>
                      {h.description && (
                        <p className={`mt-2 line-clamp-3 ${body}`}>
                          {h.description}
                        </p>
                      )}
                    </div>

                    <div className={`space-y-0.5 ${meta}`}>
                      <p>
                        {h.startDate && h.endDate
                          ? formatDateRange(h.startDate, h.endDate)
                          : "TBA"}
                      </p>
                      {h.location && <p>{h.location}</p>}
                      {open && h.maxParticipants && (
                        <p>
                          {h.currentParticipants} of {h.maxParticipants} spots
                          taken
                        </p>
                      )}
                    </div>

                    {/* The card is the link; this only says what it does. */}
                    <span
                      className={`mt-1 w-full sm:w-auto sm:self-start ${
                        h.id === firstToRegister ? btnPrimary : btnSecondary
                      }`}
                    >
                      {action}
                    </span>
                  </Link>
                );
              })}
            </div>
          )}

          <p
            className={`mt-12 border-t border-[var(--border-subtle)] pt-6 ${body}`}
          >
            Industry professionals and experienced students score projects at
            the expo.{" "}
            {judgesFull ? (
              "Judge applications are closed. We already have the maximum number of judges."
            ) : (
              <Link href="/judge/register" className={textLink}>
                Apply to judge a hackathon
              </Link>
            )}
          </p>
        </div>
      )}

      {/* My registrations */}
      {activeView === "registrations" && (
        <div className="mt-6">
          {myRegs && myRegs.items.length > 0 ? (
            <ul className="border-b border-[var(--border-subtle)]">
              {myRegs.items.map(
                (reg) =>
                  reg.hackathon && (
                    <li
                      key={reg.id}
                      className="border-t border-[var(--border-subtle)] first:border-t-0"
                    >
                      <Link
                        href={`/hackathons/${hackathonSlug(reg.hackathon.name)}`}
                        className="flex flex-col gap-3 py-5 sm:flex-row sm:items-start sm:justify-between sm:gap-8"
                      >
                        <div className="min-w-0">
                          <StatusBadge status={reg.registrationStatus} />
                          <h3 className={`mt-1 ${itemTitle}`}>
                            {reg.hackathon.name}
                          </h3>
                          {reg.hackathon.theme && (
                            <p className={`mt-0.5 ${meta}`}>
                              Theme: {reg.hackathon.theme}
                            </p>
                          )}
                          <p className={`mt-2 line-clamp-3 max-w-2xl ${body}`}>
                            {reg.hackathon.description}
                          </p>
                        </div>
                        <div className="flex shrink-0 items-center gap-6 sm:flex-col sm:items-end sm:gap-2">
                          <span className={meta}>
                            {reg.hackathon.startDate
                              ? venueFormat(reg.hackathon.startDate)
                              : "TBA"}
                          </span>
                          <span className={textLink}>View</span>
                        </div>
                      </Link>
                    </li>
                  ),
              )}
            </ul>
          ) : (
            <EmptyState
              title="You haven't registered for a hackathon yet"
              action={
                <a href="#browse" className={btnPrimary}>
                  Browse hackathons
                </a>
              }
            >
              Registrations you make show up here with their status.
            </EmptyState>
          )}
        </div>
      )}

      {/* My projects */}
      {activeView === "projects" && (
        <div className="mt-6">
          {projects.length === 0 ? (
            <EmptyState
              title="No projects yet"
              action={
                <a href="#browse" className={btnPrimary}>
                  Browse hackathons
                </a>
              }
            >
              Projects you submit to a hackathon show up here.
            </EmptyState>
          ) : (
            <ul className="border-b border-[var(--border-subtle)]">
              {projects.map((project) => (
                <li
                  key={project.id}
                  className="border-t border-[var(--border-subtle)] py-5 first:border-t-0"
                >
                  <span
                    className={status(
                      project.status === "winner"
                        ? "success"
                        : project.status === "judging"
                          ? "accent"
                          : "neutral",
                    )}
                  >
                    {project.status === "winner"
                      ? "Winner"
                      : project.status === "judging"
                        ? "In judging"
                        : "Submitted"}
                  </span>
                  <h3 className={`mt-1 ${itemTitle}`}>{project.name}</h3>
                  <p className={`mt-2 line-clamp-3 max-w-2xl ${body}`}>
                    {project.description}
                  </p>

                  {(project.githubUrl || project.demoUrl) && (
                    <div className="mt-3 flex flex-wrap gap-6">
                      {project.githubUrl && (
                        <Link
                          href={project.githubUrl}
                          target="_blank"
                          rel="noopener noreferrer"
                          className={`min-h-11 ${textLink}`}
                        >
                          Code
                        </Link>
                      )}
                      {project.demoUrl && (
                        <Link
                          href={project.demoUrl}
                          target="_blank"
                          rel="noopener noreferrer"
                          className={`min-h-11 ${textLink}`}
                        >
                          Demo
                        </Link>
                      )}
                    </div>
                  )}
                </li>
              ))}
            </ul>
          )}
        </div>
      )}
    </main>
  );
}
