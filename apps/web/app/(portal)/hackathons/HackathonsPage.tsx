"use client";

import type { DateLike } from "@/lib/rpc/time";
import { useSyncExternalStore } from "react";
import Link from "next/link";
import { formatDateRange } from "@/components/hackathon/date-range";
import { editionChip } from "@/components/hackathon/edition-view";
import { StatusBadge } from "@/components/hackathon/StatusBadge";
import { FlowerBed } from "@/components/portal/page/FlowerBed";
import { Globe } from "@/components/portal/page/Globe";
import { PageHeader } from "@/components/portal/page/PageHeader";
import { PageLoading } from "@/components/portal/page/PageLoading";
import { RaisedCard } from "@/components/portal/page/RaisedCard";
import { SectionChips } from "@/components/portal/page/SectionChips";
import { registrationOpen } from "@/lib/hackathon-next-step";
import { hackathonSlug } from "@/lib/hackathon-slug";
import { useLoginRedirect } from "@/lib/use-login-redirect";
import { venueDayNumber } from "@/lib/venue-time";
import { useQuery } from "@connectrpc/connect-query";
import { useSession } from "next-auth/react";

import { HackathonService } from "@query/contract/gen/query/v1/hackathon_pb";
import { TeamService } from "@query/contract/gen/query/v1/team_pb";
import {
  body,
  itemTitle,
  page,
  pillPrimary,
  pillQuiet,
  status,
  textLink,
} from "@query/ui/classes";
import { EmptyState } from "@query/ui/EmptyState";

/** What a card shows. An edition read off a registration has no venue or spots. */
type Edition = {
  id: string;
  name: string;
  status: string;
  startDate?: DateLike;
  endDate?: DateLike;
  registrationDeadline?: DateLike;
  location?: string;
  maxParticipants?: number;
  currentParticipants?: number;
};

// The view lives in the URL hash, so `#projects` links from before keep working
// and Back steps through the views. Read as an external store: the hash is the
// browser's state, not React's.
function subscribeHash(onChange: () => void) {
  window.addEventListener("hashchange", onChange);
  return () => window.removeEventListener("hashchange", onChange);
}
const readHash = () => window.location.hash.replace("#", "");
const show = (view: string) => () => {
  window.location.hash = view;
};

const sectionHead =
  "font-[family-name:var(--font-display)] text-[30px] leading-none font-bold tracking-[-0.045em] text-[var(--text-primary)] md:text-[40px]";

export default function HackathonsPage() {
  const { data: session, status: authStatus } = useSession();

  const hash = useSyncExternalStore(subscribeHash, readHash, () => "");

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

  const listed = hackathons?.items ?? [];
  // An edition somebody registered for stays theirs to open once unlisted.
  const listedIds = new Set(listed.map((h) => h.id));
  const editions: Edition[] = [
    ...listed,
    ...(myRegs?.items ?? []).flatMap((r) =>
      r.hackathon && !listedIds.has(r.hackathonId) ? [r.hackathon] : [],
    ),
  ];
  // Every edition still taking judges has enough of them.
  const judged = listed.filter((h) =>
    ["announced", "open", "closed", "in_progress"].includes(h.status),
  );
  const judgesFull =
    judged.length > 0 && judged.every((h) => h.judgeApplicationsClosed);

  // oxlint-disable-next-line react/purity
  const now = new Date();
  const isPast = (h: Edition) =>
    h.status === "completed" ||
    h.status === "cancelled" ||
    (!!h.endDate && venueDayNumber(h.endDate) < venueDayNumber(now));
  const current = editions.filter((h) => !isPast(h));
  const past = editions.filter(isPast);
  // The page has one primary action: the first edition somebody can still
  // apply to, else the first on the calendar.
  const primaryId = (
    current.find((h) => !regStatusById.has(h.id) && registrationOpen(h, now)) ??
    current[0]
  )?.id;
  const mine = current.find((h) => {
    const own = regStatusById.get(h.id);
    return own !== undefined && own !== "rejected";
  });

  const onProjects = hash === "projects" && projects.length > 0;
  const chips = [
    ...(mine
      ? [
          {
            label: `My ${mine.name}`,
            href: `/hackathons/${hackathonSlug(mine.name)}`,
          },
        ]
      : []),
    { label: "Hackathons", current: !onProjects, onClick: show("browse") },
    ...(projects.length > 0
      ? [
          {
            label: "My projects",
            current: onProjects,
            onClick: show("projects"),
          },
        ]
      : []),
  ];

  // Their own status where they have one; else what the edition says, unless
  // the Register button already says it.
  const standing = (h: Edition) => {
    const own = regStatusById.get(h.id);
    if (own) return <StatusBadge status={own} />;
    if (registrationOpen(h, now)) return null;
    const chip = editionChip(h, false, now);
    return <span className={status(chip.tone)}>{chip.label}</span>;
  };

  return (
    <main>
      <div className={`${page} !pb-0`}>
        <PageHeader title="Hackathons" />
        {chips.length > 1 && (
          <SectionChips
            label="Hackathon views"
            items={chips}
            className="!mb-0"
          />
        )}
      </div>
      <FlowerBed variant="full" className="mt-8" />

      <div className={`${page} !pt-10 md:!pt-14`}>
        {onProjects ? (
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
                <h2 className={`mt-1 ${itemTitle}`}>{project.name}</h2>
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
        ) : (
          <>
            {editions.length === 0 && <EmptyState title="No hackathons yet" />}

            <div className="space-y-5">
              {current.map((h, i) => {
                const open =
                  !regStatusById.has(h.id) && registrationOpen(h, now);
                return (
                  <RaisedCard
                    key={h.id}
                    className={`relative isolate overflow-hidden md:!p-9 ${i === 0 ? "!pb-6 lg:min-h-[460px]" : ""}`}
                  >
                    <div
                      className={`relative z-10 flex flex-col items-start ${i === 0 ? "lg:max-w-[62%]" : ""}`}
                    >
                      <h2 className="portal-pixel text-[40px] [overflow-wrap:anywhere] text-[var(--text-primary)] md:text-[64px] xl:text-[96px]">
                        {h.name}
                      </h2>
                      <p className="mt-4 text-[var(--text-primary)] md:text-lg">
                        {[
                          h.startDate && h.endDate
                            ? formatDateRange(h.startDate, h.endDate)
                            : null,
                          h.location,
                        ]
                          .filter(Boolean)
                          .join(" · ")}
                      </p>
                      {registrationOpen(h, now) && h.maxParticipants && (
                        <p className="text-[var(--text-subtle)]">
                          {h.currentParticipants} of {h.maxParticipants} spots
                          taken
                        </p>
                      )}
                      <div className="mt-5 flex w-full flex-col-reverse items-start gap-3 md:flex-row md:items-center md:gap-5">
                        <Link
                          href={`/hackathons/${hackathonSlug(h.name)}`}
                          aria-label={`${open ? "Register for" : "Open"} ${h.name}`}
                          className={`w-full md:w-auto ${h.id === primaryId ? pillPrimary : pillQuiet}`}
                        >
                          {open ? "Register" : "Open"}
                        </Link>
                        {standing(h)}
                      </div>
                    </div>
                    {i === 0 && (
                      <Globe
                        sizes="(min-width: 64rem) 460px, 280px"
                        className="relative mx-auto mt-6 block w-[280px] max-w-full lg:absolute lg:top-6 lg:right-8 lg:mt-0 lg:w-[420px] xl:w-[460px]"
                      />
                    )}
                    {i === 0 && (
                      <FlowerBed
                        variant="card"
                        className="absolute inset-x-0 bottom-0 lg:hidden"
                      />
                    )}
                  </RaisedCard>
                );
              })}
            </div>

            {past.length > 0 && (
              <section aria-labelledby="past-title" className="mt-12">
                <h2 id="past-title" className={sectionHead}>
                  Past
                </h2>
                <ul className="mt-4">
                  {past.map((h) => (
                    <li
                      key={h.id}
                      className="flex min-h-[72px] items-center justify-between gap-4 border-t border-[var(--border-subtle)] py-3 first:border-t-0"
                    >
                      <div className="flex min-w-0 flex-col gap-1 md:flex-1 md:flex-row md:items-center md:justify-between md:gap-5">
                        <h3 className="text-xl font-bold tracking-[-0.03em] break-words text-[var(--text-primary)] md:text-[26px]">
                          {h.name}
                        </h3>
                        {standing(h)}
                      </div>
                      <Link
                        href={`/hackathons/${hackathonSlug(h.name)}`}
                        aria-label={`Open ${h.name}`}
                        className={`shrink-0 ${pillQuiet}`}
                      >
                        Open
                      </Link>
                    </li>
                  ))}
                </ul>
              </section>
            )}

            <p className={`mt-10 ${body}`}>
              {judgesFull ? (
                "Judge applications closed"
              ) : (
                <Link href="/judge/register" className={textLink}>
                  Apply to judge
                </Link>
              )}
            </p>
          </>
        )}
      </div>
    </main>
  );
}
