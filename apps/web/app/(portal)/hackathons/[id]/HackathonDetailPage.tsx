"use client";

import type { TabType } from "@/components/hackathon/edition-view";
import React, {
  startTransition,
  useEffect,
  useOptimistic,
  useState,
} from "react";
import dynamic from "next/dynamic";
import { useParams, useSearchParams } from "next/navigation";
import { formatDateRange } from "@/components/hackathon/date-range";
import {
  defaultTab,
  editionChip,
  isEventLive,
  TABS,
  visibleTabs,
} from "@/components/hackathon/edition-view";
// Extracted Tab Components
import { FoodGroupBloom } from "@/components/hackathon/FoodGroupBloom";
import { HackathonUnavailable } from "@/components/hackathon/HackathonUnavailable";
import { InfoTab } from "@/components/hackathon/InfoTab";
import { NextStepPanel } from "@/components/hackathon/NextStepPanel";
import { PassCard } from "@/components/hackathon/PassCard";
import {
  checkInQrValue,
  PassPreview,
} from "@/components/hackathon/PassPreview";
import { StatusBadge } from "@/components/hackathon/StatusBadge";
import { BackLink } from "@/components/portal/page/BackLink";
import { FlowerBed } from "@/components/portal/page/FlowerBed";
import { PageLoading } from "@/components/portal/page/PageLoading";
import { chipClass } from "@/components/portal/page/SectionChips";
import { foodGroupByKey } from "@/lib/discord-config";
import {
  isAdmitted,
  isWithinEditionDates,
  registrationOpen,
} from "@/lib/hackathon-next-step";
import { decodeHackathonParam, isHacklyticsName } from "@/lib/hackathon-slug";
import { errorText } from "@/lib/rpc/errors";
import { useLoginRedirect } from "@/lib/use-login-redirect";
import { useNextStep } from "@/lib/use-next-step";
import { venueDayNumber } from "@/lib/venue-time";
import { useQuery } from "@connectrpc/connect-query";
import { useSession } from "next-auth/react";

import { HackathonContentService } from "@query/contract/gen/query/v1/hackathon_content_pb";
import { HackathonService } from "@query/contract/gen/query/v1/hackathon_pb";
import { Alert } from "@query/ui/Alert";
import { btnSecondary, page, status } from "@query/ui/classes";

// Only the open tab is needed to draw, so the others stay out of the first
// load. They are fetched once the browser is idle, so a click finds them ready.
const loadScheduleTab = () =>
  import("@/components/hackathon/ScheduleTab").then((m) => m.ScheduleTab);
const ScheduleTab = dynamic(loadScheduleTab);
const loadProjectsTab = () =>
  import("@/components/hackathon/ProjectsTab").then((m) => m.ProjectsTab);
const ProjectsTab = dynamic(loadProjectsTab);
const loadResultsTab = () =>
  import("@/components/hackathon/ResultsTab").then((m) => m.ResultsTab);
const ResultsTab = dynamic(loadResultsTab);
const loadTeamsTab = () =>
  import("@/components/hackathon/TeamsTab").then((m) => m.TeamsTab);
const TeamsTab = dynamic(loadTeamsTab);
const loadHackerJudgingTab = () =>
  import("@/components/hackathon/judging/HackerJudgingTab").then(
    (m) => m.HackerJudgingTab,
  );
const HackerJudgingTab = dynamic(loadHackerJudgingTab);
const loadPointsTab = () =>
  import("@/components/hackathon/points/PointsTab").then((m) => m.PointsTab);
const PointsTab = dynamic(loadPointsTab);
const preloadTabs = () => {
  for (const load of [
    loadScheduleTab,
    loadProjectsTab,
    loadResultsTab,
    loadTeamsTab,
    loadHackerJudgingTab,
    loadPointsTab,
  ])
    void load();
};

// Day granularity, on the venue's calendar: the last day counts all day.
const startOfDay = venueDayNumber;

export default function HackathonDetailPage() {
  const { data: session, status: authStatus } = useSession();
  const params = useParams();
  const searchParams = useSearchParams();
  const rawId = params.id;
  const hackathonId = decodeHackathonParam(
    Array.isArray(rawId)
      ? (rawId[0] ?? "")
      : ((rawId as string | undefined) ?? ""),
  );

  // The URL is the only source of the tab, so a same-page ?tab= link works.
  // The optimistic copy shows a clicked tab at once instead of after the
  // navigation lands, then hands back to whatever the URL says. No ?tab= means
  // the default for this viewer, worked out below once the data is in.
  const tabParam = searchParams.get("tab");
  const urlTab = TABS.find((t) => t.id === tabParam)?.id ?? null;
  const [shownTab, setShownTab] = useOptimistic<TabType | null>(urlTab);
  const [formOpen, setFormOpen] = useState(false);

  useEffect(() => {
    const id = window.setTimeout(preloadTabs, 1000);
    return () => window.clearTimeout(id);
  }, []);

  // Keep the tab in the URL so refreshing, sharing and Back all work. Next's
  // history.replaceState keeps useSearchParams in step without asking the
  // server to render the page again, which router.replace did on every click.
  const selectTab = (next: TabType) => {
    startTransition(() => {
      setShownTab(next);
      const qs = new URLSearchParams(searchParams.toString());
      qs.set("tab", next);
      window.history.replaceState(null, "", `?${qs.toString()}`);
    });
  };

  const {
    data: loaded,
    isLoading,
    error,
  } = useQuery(HackathonService.method.getById, {
    id: hackathonId,
  });
  // Message fields are optional in TypeScript; an edition always has both dates.
  const hackathon =
    loaded?.startDate && loaded.endDate
      ? { ...loaded, startDate: loaded.startDate, endDate: loaded.endDate }
      : undefined;
  const {
    data: myRegs,
    isLoading: regsLoading,
    isError: regsFailed,
    refetch: refetchRegs,
  } = useQuery(HackathonService.method.myRegistrations, undefined, {
    enabled: !!session,
    // Someone at the door is waiting to be accepted or scanned in. While the
    // event runs, re-read so the page follows without a reload.
    refetchInterval: (query) => {
      const today = startOfDay(new Date());
      return query.state.data?.items.some(
        (r) =>
          r.hackathonId === hackathon?.id &&
          ["pending", "waitlisted", "approved"].includes(
            r.registrationStatus,
          ) &&
          r.hackathon?.startDate &&
          r.hackathon.endDate &&
          startOfDay(r.hackathon.startDate) <= today &&
          today <= startOfDay(r.hackathon.endDate),
      )
        ? 30_000
        : false;
    },
  });

  const myReg = myRegs?.items.find((r) => r.hackathonId === hackathon?.id);

  // Only a flip seen while the page is open counts; the status it first
  // loaded with never announces itself.
  const regStatus = myReg?.registrationStatus;
  const [seenStatus, setSeenStatus] = useState(regStatus);
  const [justCheckedIn, setJustCheckedIn] = useState(false);
  if (regStatus !== seenStatus) {
    setSeenStatus(regStatus);
    if (regStatus === "checked_in" && seenStatus) setJustCheckedIn(true);
  }
  useEffect(() => {
    if (!justCheckedIn) return;
    const timer = setTimeout(() => setJustCheckedIn(false), 10_000);
    return () => clearTimeout(timer);
  }, [justCheckedIn]);

  // oxlint-disable-next-line react/purity
  const now = new Date();
  const { step: nextStep, discord } = useNextStep({
    now,
    hackathon,
    registration: myReg,
  });

  // Projects come from Devpost, so most editions have none to show.
  const { data: projects } = useQuery(
    HackathonContentService.method.getPublicProjects,
    { hackathonId: hackathon?.id ?? "" },
    { enabled: !!hackathon && isEventLive(hackathon, now) },
  );
  // Only a list read as empty hides the tab, so ?tab=PROJECTS survives the wait.
  const hasProjects = projects?.items.length !== 0;

  useLoginRedirect(authStatus);

  // Until the registrations are in, somebody registered looks like a visitor.
  if (authStatus === "loading" || isLoading || regsLoading)
    return <PageLoading />;
  if (!session) return null;
  // A hackathon can be missing (bad link, deleted event) or hidden. Without
  // this branch the loading guard below never clears and the page spins
  // forever with nothing to click.
  // A failed refetch keeps the page, and any open form, up.
  if (!hackathon)
    return (
      <HackathonUnavailable message={error ? errorText(error) : undefined} />
    );
  // Without this a failed read offers registration to somebody registered.
  if (regsFailed && !myRegs)
    return (
      <div className={`${page} flex flex-col items-start gap-4`}>
        <Alert rule>Couldn&apos;t load your registration</Alert>
        <button
          type="button"
          onClick={() => refetchRegs()}
          className={btnSecondary}
        >
          Try again
        </button>
      </div>
    );

  const isRegistered = !!myReg;
  const tabs = visibleTabs({
    eventLive: isEventLive(hackathon, now),
    isRegistered,
    hasPass: isAdmitted(regStatus),
  }).filter((t) => t.id !== "PROJECTS" || hasProjects);
  const opensOn = defaultTab({
    admitted: isAdmitted(regStatus),
    onEditionDays:
      hackathon.status !== "cancelled" && isWithinEditionDates(hackathon, now),
  });
  // A ?tab= for a tab that is not shown falls back to the default.
  const tab: TabType =
    shownTab && tabs.some((t) => t.id === shownTab) ? shownTab : opensOn;
  const chip = editionChip(hackathon, isRegistered, now);

  // A Hacklytics hacker's own flower is a chip on the status row and the
  // theme of their pass.
  const bloom = isHacklyticsName(hackathon.name);
  const foodGroup = foodGroupByKey(discord?.foodGroup?.key);

  const showPass = tab === "SCHEDULE" && isRegistered;

  // The pass is the first thing on its tab, so a panel pointing at it would
  // only repeat what is already on screen; and the small pass beside the
  // next step is only for the tabs that do not show the full one.
  // A cancelled event already has its chip on the status row.
  const showNext =
    !!nextStep &&
    hackathon.status !== "cancelled" &&
    !(nextStep.step === "pass" && tab === "SCHEDULE");
  const pass =
    myReg && isAdmitted(regStatus) && tab !== "SCHEDULE" ? (
      <PassPreview
        value={checkInQrValue(hackathon.id, myReg.id)}
        name={session.user?.name}
        href="?tab=SCHEDULE"
      />
    ) : undefined;

  const facts = [
    // "Hacklytics: Digital Bloom" already says its theme.
    hackathon.theme &&
    !hackathon.name.toLowerCase().includes(hackathon.theme.toLowerCase())
      ? hackathon.theme
      : null,
    formatDateRange(hackathon.startDate, hackathon.endDate),
    hackathon.location,
    // Once registration is shut the count only says what you missed.
    hackathon.maxParticipants && registrationOpen(hackathon, now)
      ? `${hackathon.currentParticipants} of ${hackathon.maxParticipants} spots taken`
      : null,
  ].filter(Boolean);

  return (
    <main>
      <div
        className={`${page} !pb-0 ${showPass ? "grid gap-y-6 lg:grid-cols-[minmax(0,1fr)_404px] lg:grid-rows-[auto_1fr] lg:gap-x-12" : ""}`}
      >
        <header className="min-w-0">
          {/* Somebody registered has Hackathons in the menu. */}
          {!myReg && (
            <div className="-mt-2 mb-2">
              <BackLink href="/hackathons" label="Hackathons" />
            </div>
          )}
          <h1 className="portal-pixel portal-pixel-name [overflow-wrap:anywhere] text-[var(--text-primary)]">
            {hackathon.name}
          </h1>
        </header>

        {showPass && (
          <PassCard
            hackathonId={hackathon.id}
            startDate={hackathon.startDate}
            endDate={hackathon.endDate}
            bloom={
              bloom && foodGroup
                ? {
                    key: foodGroup.key,
                    name: foodGroup.name,
                    holder: session.user?.name,
                  }
                : null
            }
            className="justify-self-center lg:col-start-2 lg:row-span-2 lg:row-start-1 lg:justify-self-end"
          />
        )}

        <div className="min-w-0">
          <div
            className={`flex flex-wrap items-center gap-x-5 gap-y-2 text-base text-[var(--text-primary)] md:text-lg ${showPass ? "" : "mt-3"}`}
          >
            {/* Their own status says it, unless the event is off. */}
            {(!myReg || hackathon.status === "cancelled") && (
              <span className={status(chip.tone)}>{chip.label}</span>
            )}
            {myReg && <StatusBadge status={myReg.registrationStatus} />}
            {facts.map((fact) => (
              <span key={fact}>{fact}</span>
            ))}
            {/* The pass names the flower itself. */}
            {bloom && !(showPass && isAdmitted(regStatus)) && (
              <FoodGroupBloom group={foodGroup} />
            )}
          </div>
          {showPass && isAdmitted(regStatus) && (
            <p className="mt-6 text-lg text-[var(--text-primary)]">
              Check-in, meals, workshops
            </p>
          )}

          {showNext && nextStep && (
            <NextStepPanel step={nextStep} pass={pass} className="mt-6" />
          )}

          {/* Mounted empty so screen readers announce the line when it lands. */}
          <div role="status">
            {justCheckedIn && (
              <p className="border-accent mt-6 border-l-2 pl-3 text-[15px] text-[var(--text-primary)]">
                You&apos;re checked in.
              </p>
            )}
          </div>

          {/* Tabs. They wrap to a second row on a phone instead of scrolling
              sideways, so none of them hides past the edge. */}
          <div
            role="tablist"
            aria-label="Hackathon sections"
            className="mt-6 flex flex-wrap gap-2"
          >
            {tabs.map((t) => (
              <button
                key={t.id}
                type="button"
                role="tab"
                id={`tab-${t.id}`}
                aria-selected={tab === t.id}
                aria-controls={`panel-${t.id}`}
                onClick={() => selectTab(t.id)}
                className={`focus-visible:outline-accent justify-center focus-visible:outline-2 focus-visible:outline-offset-2 ${chipClass(tab === t.id)}`}
              >
                {t.label}
              </button>
            ))}
          </div>
        </div>
      </div>

      <FlowerBed variant="full" className="mt-8" />

      {/* Content */}
      {/* The overview stays mounted while its form is open, so another tab
          does not lose what was typed. */}
      {(tab === "INFO" || formOpen) && (
        <div
          role="tabpanel"
          id="panel-INFO"
          aria-labelledby="tab-INFO"
          hidden={tab !== "INFO"}
          className={`${page} !pt-10`}
        >
          <InfoTab
            hackathon={hackathon}
            isRegistered={isRegistered}
            myReg={myReg}
            onFormOpenChange={setFormOpen}
          />
        </div>
      )}
      {tab !== "INFO" && (
        <div
          role="tabpanel"
          id={`panel-${tab}`}
          aria-labelledby={`tab-${tab}`}
          className={`${page} !pt-10`}
        >
          {tab === "SCHEDULE" ? (
            <ScheduleTab
              hackathonId={hackathon.id}
              team={myReg ? (myReg.team ?? null) : undefined}
            />
          ) : tab === "JUDGING" ? (
            <HackerJudgingTab hackathonId={hackathon.id} />
          ) : tab === "POINTS" ? (
            <PointsTab hackathonId={hackathon.id} />
          ) : tab === "RESULTS" ? (
            <ResultsTab hackathonId={hackathon.id} />
          ) : tab === "PROJECTS" ? (
            <ProjectsTab hackathonId={hackathon.id} />
          ) : (
            <TeamsTab
              hackathonId={hackathon.id}
              isRegistered={isRegistered}
              registrationStatus={myReg?.registrationStatus ?? null}
              myTeamId={myReg?.teamId ?? null}
            />
          )}
        </div>
      )}
    </main>
  );
}
