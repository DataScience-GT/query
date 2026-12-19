"use client";

import type {
  JudgingState,
  SectionId,
} from "@/components/admin/judging/shared";
import { useEffect, useRef, useSyncExternalStore } from "react";
import dynamic from "next/dynamic";
import Link from "next/link";
import { useParams } from "next/navigation";
import {
  centerInRow,
  scrollCue,
} from "@/components/admin/hackathons/scroll-cue";
import { ChecklistSection } from "@/components/admin/judging/ChecklistSection";
import {
  isOverview,
  OFFICER_POLL_MS,
  plural,
  SECTIONS,
  stationCount,
} from "@/components/admin/judging/shared";
import { PageHeader } from "@/components/portal/page/PageHeader";
import { adminHackathonPath } from "@/lib/hackathon-slug";
import { errorText } from "@/lib/rpc/errors";
import { useQuery } from "@connectrpc/connect-query";

import type { Tone } from "@query/ui/classes";
import { JudgingAdminService } from "@query/contract/gen/query/v1/judging_admin_pb";
import {
  adminPage,
  body,
  btnSecondary,
  status,
  tab,
  tabList,
} from "@query/ui/classes";
import { Skeleton } from "@query/ui/Skeleton";

// One edition's judging console. The section lives in the URL hash so the
// checklist can link straight to the part that needs work and a reload keeps
// the organizer where they were. AdminLayout gates this page to staff.

// The checklist is the default section, so it ships with the page. The rest
// load when opened: pointing at or focusing a section's link fetches its chunk,
// and a page opened on a section's hash starts fetching it straight away.
const loadProjects = () =>
  import("@/components/admin/judging/ProjectsSection").then(
    (m) => m.ProjectsSection,
  );
const loadChallenges = () =>
  import("@/components/admin/judging/ChallengesSection").then(
    (m) => m.ChallengesSection,
  );
const loadRooms = () =>
  import("@/components/admin/judging/RoomsSection").then((m) => m.RoomsSection);
const loadRubric = () =>
  import("@/components/admin/judging/RubricSection").then(
    (m) => m.RubricSection,
  );
const loadLaunch = () =>
  import("@/components/admin/judging/LaunchSection").then(
    (m) => m.LaunchSection,
  );
const loadSchedule = () =>
  import("@/components/admin/judging/schedule/ScheduleTab").then(
    (m) => m.ScheduleTab,
  );
const loadClaims = () =>
  import("@/components/admin/judging/claims/ClaimsPanel").then(
    (m) => m.ClaimsPanel,
  );
const loadResults = () =>
  import("@/components/admin/judging/results/ResultsTab").then(
    (m) => m.ResultsTab,
  );
const loadRepoCheck = () =>
  import("@/components/admin/judging/RepoCheckSection").then(
    (m) => m.RepoCheckSection,
  );
const loadAnnouncements = () =>
  import("@/components/admin/judging/AnnouncementsSection").then(
    (m) => m.AnnouncementsSection,
  );
const loadDanger = () =>
  import("@/components/admin/judging/DangerZone").then((m) => m.DangerZone);

const SectionLoading = () => (
  <div className="space-y-4" aria-busy="true">
    <Skeleton className="h-8 w-56" />
    <Skeleton className="h-32 w-full" />
  </div>
);
const ProjectsSection = dynamic(loadProjects, { loading: SectionLoading });
const ChallengesSection = dynamic(loadChallenges, { loading: SectionLoading });
const RoomsSection = dynamic(loadRooms, { loading: SectionLoading });
const RubricSection = dynamic(loadRubric, { loading: SectionLoading });
const LaunchSection = dynamic(loadLaunch, { loading: SectionLoading });
const JudgingSchedule = dynamic(loadSchedule, { loading: SectionLoading });
const JudgingClaims = dynamic(loadClaims, { loading: SectionLoading });
const JudgingResults = dynamic(loadResults, { loading: SectionLoading });
const RepoCheckSection = dynamic(loadRepoCheck, { loading: SectionLoading });
const AnnouncementsSection = dynamic(loadAnnouncements, {
  loading: SectionLoading,
});
const DangerZone = dynamic(loadDanger, { loading: SectionLoading });

const LOADERS: Record<
  Exclude<SectionId, "checklist">,
  () => Promise<unknown>
> = {
  projects: loadProjects,
  challenges: loadChallenges,
  rooms: loadRooms,
  rubric: loadRubric,
  launch: loadLaunch,
  schedule: loadSchedule,
  claims: loadClaims,
  results: loadResults,
  "repo-check": loadRepoCheck,
  announcements: loadAnnouncements,
  danger: loadDanger,
};

// A failed warm-up is not the click's failure: opening the section retries the
// import, and the error boundary takes it from there.
function preloadSection(id: SectionId) {
  if (id !== "checklist") LOADERS[id]().catch(() => {});
}

const sectionOf = (hash: string): SectionId =>
  SECTIONS.find((s) => s.id === hash)?.id ?? "checklist";

if (typeof window !== "undefined") {
  preloadSection(sectionOf(window.location.hash.slice(1)));
}

const subscribeHash = (onChange: () => void) => {
  window.addEventListener("hashchange", onChange);
  return () => window.removeEventListener("hashchange", onChange);
};

function useSection(): SectionId {
  const hash = useSyncExternalStore(
    subscribeHash,
    () => window.location.hash.slice(1),
    () => "",
  );
  return sectionOf(hash);
}

const STATE: Record<JudgingState, { label: string; tone: Tone }> = {
  draft: { label: "Draft", tone: "neutral" },
  open: { label: "Open", tone: "success" },
  closed: { label: "Closed", tone: "warning" },
};

export default function AdminEditionJudgingPage() {
  const params = useParams<{ hackathonId: string }>();
  const hackathonId = params?.hackathonId ?? "";
  const section = useSection();

  const overview = useQuery(
    JudgingAdminService.method.overview,
    { hackathonId },
    { enabled: !!hackathonId, refetchInterval: OFFICER_POLL_MS },
  );

  // Switching from far down a long section leaves the new one scrolled out of
  // sight on a phone; bring its top back into view.
  const contentRef = useRef<HTMLDivElement>(null);
  const shown = useRef(section);
  useEffect(() => {
    if (shown.current === section) return;
    shown.current = section;
    const top = contentRef.current?.getBoundingClientRect().top ?? 0;
    if (top < 0) contentRef.current?.scrollIntoView({ block: "start" });
  }, [section]);

  const loaded = overview.data;
  const data = loaded && isOverview(loaded) ? loaded : undefined;

  return (
    <main className={adminPage}>
      {/* Named for the edition, so it is not the fourth page called "Judging".
          The live state is the dek. */}
      <PageHeader
        variant="admin"
        back={{ href: "/admin/judging", label: "Judging" }}
        title={data ? `${data.hackathon.name} judging` : "Edition judging"}
        dek={
          data ? (
            <span className="flex flex-wrap items-center gap-x-3 gap-y-1 text-[15px]">
              <span
                className={status(STATE[data.config.state]?.tone ?? "neutral")}
              >
                Judging{" "}
                {(
                  STATE[data.config.state]?.label ?? data.config.state
                ).toLowerCase()}
              </span>
              <span>
                {plural(
                  data.counts.entries.devpost + data.counts.entries.portal,
                  "project",
                )}
              </span>
              <span>
                {stationCount(
                  data.counts.rooms.active,
                  data.counts.rooms.tables,
                )}
              </span>
              <span>{plural(data.counts.judgesSeated, "judge")} seated</span>
              {data.counts.checkInFlags.open > 0 && (
                <span className={status("warning")}>
                  {plural(data.counts.checkInFlags.open, "open check-in flag")}
                </span>
              )}
              {data.config.emergencyMode && (
                <span className={status("danger")}>Emergency mode on</span>
              )}
            </span>
          ) : undefined
        }
        actions={
          data ? (
            <Link
              href={adminHackathonPath(data.hackathon.name, hackathonId)}
              className={btnSecondary}
            >
              Open hackathon
            </Link>
          ) : undefined
        }
      />

      {overview.isLoading ? (
        <div className="space-y-4" aria-busy="true">
          <Skeleton className="h-9 w-72" />
          <Skeleton className="h-40 w-full" />
        </div>
      ) : overview.isError || !data ? (
        <div className="space-y-4">
          <p className={body}>
            {(overview.error ? errorText(overview.error) : "") ||
              "Could not load this edition."}
          </p>
          <div className="flex flex-wrap gap-3">
            <button
              type="button"
              onClick={() => overview.refetch()}
              className={btnSecondary}
            >
              Try again
            </button>
            <Link href="/admin/judging" className={btnSecondary}>
              Pick another edition
            </Link>
          </div>
        </div>
      ) : (
        <div className="lg:grid lg:grid-cols-[200px_minmax(0,1fr)] lg:gap-12">
          <nav aria-label="Judging console">
            <div
              style={scrollCue}
              className={`-mx-5 mb-8 gap-5 px-5 sm:mx-0 sm:px-0 lg:hidden ${tabList}`}
            >
              {SECTIONS.map((s) => (
                <a
                  key={s.id}
                  ref={section === s.id ? centerInRow : undefined}
                  href={`#${s.id}`}
                  aria-current={section === s.id ? "page" : undefined}
                  className={tab(section === s.id)}
                  onPointerEnter={() => preloadSection(s.id)}
                  onFocus={() => preloadSection(s.id)}
                >
                  {s.label}
                </a>
              ))}
            </div>
            <ul className="sticky top-6 hidden border-l border-[var(--border-subtle)] lg:block">
              {SECTIONS.map((s) => (
                <li key={s.id}>
                  <a
                    href={`#${s.id}`}
                    aria-current={section === s.id ? "page" : undefined}
                    onPointerEnter={() => preloadSection(s.id)}
                    onFocus={() => preloadSection(s.id)}
                    className={`-ml-px flex min-h-9 items-center border-l-2 pl-4 text-sm transition-colors ${
                      section === s.id
                        ? "border-accent font-semibold text-[var(--text-primary)]"
                        : "border-transparent text-[var(--text-muted)] hover:text-[var(--text-primary)]"
                    }`}
                  >
                    {s.label}
                  </a>
                </li>
              ))}
            </ul>
          </nav>

          <div ref={contentRef} className="min-w-0 scroll-mt-6">
            {section === "checklist" && (
              <ChecklistSection hackathonId={hackathonId} overview={data} />
            )}
            {section === "projects" && (
              <ProjectsSection hackathonId={hackathonId} overview={data} />
            )}
            {section === "challenges" && (
              <ChallengesSection hackathonId={hackathonId} overview={data} />
            )}
            {section === "rooms" && (
              <RoomsSection hackathonId={hackathonId} overview={data} />
            )}
            {section === "rubric" && (
              <RubricSection hackathonId={hackathonId} />
            )}
            {section === "launch" && (
              <LaunchSection hackathonId={hackathonId} overview={data} />
            )}
            {section === "schedule" && (
              <JudgingSchedule hackathonId={hackathonId} />
            )}
            {section === "claims" && (
              <JudgingClaims hackathonId={hackathonId} />
            )}
            {section === "results" && (
              <JudgingResults hackathonId={hackathonId} />
            )}
            {section === "repo-check" && (
              <RepoCheckSection hackathonId={hackathonId} />
            )}
            {section === "announcements" && (
              <AnnouncementsSection hackathonId={hackathonId} />
            )}
            {section === "danger" && (
              <DangerZone hackathonId={hackathonId} overview={data} />
            )}
          </div>
        </div>
      )}
    </main>
  );
}
