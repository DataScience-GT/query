"use client";

import { lazy, Suspense, useEffect, useRef, useState } from "react";
import dynamic from "next/dynamic";
import Link from "next/link";
import { usePathname, useRouter, useSearchParams } from "next/navigation";
import { LoadingScreen } from "@/components/portal/LoadingScreen";
import { PageHeader } from "@/components/portal/page/PageHeader";
import { errorText } from "@/lib/rpc/errors";
import { loginHref } from "@/lib/safe-callback";
import { useIsClient } from "@/lib/use-is-client";
import { Code } from "@connectrpc/connect";
import { useQuery } from "@connectrpc/connect-query";
import { useSession } from "next-auth/react";

import { JudgingDeskService } from "@query/contract/gen/query/v1/judging_desk_pb";
import {
  body,
  btnSecondary,
  itemTitle,
  tab,
  tabList,
  textLink,
} from "@query/ui/classes";
import { EmptyState } from "@query/ui/EmptyState";

import type { DeskContext } from "./desk";
import type { QueueFilters, SkipState } from "./ProjectQueue";
import { BackButton } from "./BackButton";
import {
  countdownTone,
  deskLabel,
  deskMeta,
  deskPage,
  deskStatus,
  judgingDeadline,
  judgingState,
  startableAssignment,
  timeLeft,
  toneText,
} from "./desk";
import { DeskAnnouncements } from "./DeskAnnouncements";
import { GuestNameGate } from "./GuestNameGate";
import { GuestWaiting } from "./GuestWaiting";
import { Itinerary } from "./Itinerary";
import { JudgeCheckIn, JudgePassRow } from "./JudgeCheckIn";
import { DEFAULT_FILTERS, NO_SKIPS, ProjectQueue } from "./ProjectQueue";
import { RoomSwitcher } from "./RoomSwitcher";
import { useHeartbeat } from "./use-heartbeat";
import { useItinerary } from "./use-itinerary";
import { useServerNow } from "./use-server-now";

type Opened = "member" | "guest";
type View = "projects" | "submitted" | "shortlist";

// The project list is what a judge lands on, so it ships with the desk. The
// project sheet and the other two views load when opened. The sheet is where a
// judge spends the session, on venue wifi, so its chunk is fetched once the
// desk is idle; the views are fetched when their tab is pointed at or focused.
const loadEvaluationSheet = () =>
  import("./EvaluationSheet").then((m) => m.EvaluationSheet);
const loadMySubmissions = () =>
  import("./MySubmissions").then((m) => m.MySubmissions);
const loadShortlist = () => import("./Shortlist").then((m) => m.Shortlist);

// React.lazy rather than next/dynamic: the fallback needs onClose, so a judge
// waiting on the chunk (a refresh on ?project=, or a click before the idle
// preload lands) can still get back to the list. The sheet mounts only after
// hydration: rendered on the server, its markup could not respond until the
// chunk arrived, the back control inside it included.
const EvaluationSheet = lazy(() =>
  loadEvaluationSheet().then((Sheet) => ({ default: Sheet })),
);

function SheetPending({ onClose }: { onClose: () => void }) {
  return (
    <>
      <BackButton onClose={onClose} />
      <p role="status" className={`mt-8 ${deskMeta}`}>
        Opening the project…
      </p>
    </>
  );
}
const MySubmissions = dynamic(loadMySubmissions, {
  loading: () => (
    <p role="status" className={`mt-8 ${deskMeta}`}>
      Loading your evaluations…
    </p>
  ),
});
const Shortlist = dynamic(loadShortlist, {
  loading: () => (
    <p role="status" className={`mt-8 ${deskMeta}`}>
      Loading your shortlist…
    </p>
  ),
});

const VIEW_LOADERS: Partial<Record<View, () => Promise<unknown>>> = {
  submitted: loadMySubmissions,
  shortlist: loadShortlist,
};

// A failed warm-up is not the judge's failure: opening the view retries the
// import, and the error boundary takes it from there.
const preloadView = (view: View) => {
  VIEW_LOADERS[view]?.().catch(() => {});
};

// Safari has no requestIdleCallback.
function whenIdle(run: () => void): () => void {
  if (typeof window.requestIdleCallback === "function") {
    const id = window.requestIdleCallback(run, { timeout: 2000 });
    return () => window.cancelIdleCallback(id);
  }
  const id = window.setTimeout(run, 1000);
  return () => window.clearTimeout(id);
}

// Codes that another try will not change.
const FINAL = new Set([
  Code.Unauthenticated,
  Code.PermissionDenied,
  Code.NotFound,
  Code.InvalidArgument,
]);

/**
 * The judge desk for one edition. `opened` is the address it was opened at:
 * the member desk or the guest desk. Whoever the API says is at the desk
 * decides which one they belong on.
 */
export function JudgeDesk({
  hackathonId,
  opened,
}: {
  hackathonId: string;
  opened: Opened;
}) {
  const router = useRouter();
  const { status: authStatus } = useSession();
  const context = useQuery(
    JudgingDeskService.method.context,
    { hackathonId },
    {
      refetchInterval: 15_000,
      retry: (failures, error) => !FINAL.has(error.code) && failures < 1,
    },
  );

  const code = context.error?.code;
  const kind = context.data?.kind;
  const misplaced = !!kind && kind !== opened;
  const signedOut =
    opened === "member" &&
    code === Code.Unauthenticated &&
    authStatus === "unauthenticated";

  useEffect(() => {
    if (signedOut) router.replace(loginHref());
  }, [signedOut, router]);

  // A signed-in judge can open the guest desk's address (a bookmark, the back
  // button), and a guest can follow a link to the member desk. Each belongs on
  // their own.
  useEffect(() => {
    if (!misplaced) return;
    router.replace(
      opened === "member"
        ? `/judge/guest/${hackathonId}`
        : `/judge/${hackathonId}`,
    );
  }, [misplaced, opened, hackathonId, router]);

  if (signedOut || (opened === "member" && authStatus === "loading")) {
    return <LoadingScreen message="Opening the judge desk…" />;
  }

  if (code === Code.Unauthenticated) {
    return opened === "guest" ? (
      <DeskStop
        title="This guest session has ended"
        message={context.error ? errorText(context.error) : ""}
      />
    ) : (
      <DeskStop
        title="You are not judging this hackathon"
        message={context.error ? errorText(context.error) : ""}
        action={
          <Link
            href={`/judge/register?hackathonId=${hackathonId}`}
            className={`${textLink} min-h-11`}
          >
            Apply to judge
          </Link>
        }
        back
      />
    );
  }

  if (context.isPending || misplaced) {
    return <LoadingScreen message="Opening the judge desk…" />;
  }

  if (!context.data) {
    const missing = code === Code.NotFound || code === Code.InvalidArgument;
    return (
      <DeskStop
        title={
          missing ? "There is no judge desk here" : "The desk did not load"
        }
        message={
          missing
            ? "Check the link, or open your desk from the judging page."
            : `${(context.error ? errorText(context.error) : "") || "Something went wrong."} Check your connection, then try again.`
        }
        action={
          missing ? undefined : (
            <button
              type="button"
              className={`${btnSecondary} min-h-11`}
              onClick={() => void context.refetch()}
            >
              Try again
            </button>
          )
        }
        back={opened === "member"}
      />
    );
  }

  if (context.data.needsName) {
    return <GuestNameGate hackathonId={hackathonId} context={context.data} />;
  }

  if (!context.data.admitted) {
    return <GuestWaiting hackathonId={hackathonId} context={context.data} />;
  }

  return <Desk hackathonId={hackathonId} context={context.data} />;
}

/** A desk that cannot open: what happened, and what to do. */
function DeskStop({
  title,
  message,
  action,
  back = false,
}: {
  title: string;
  message: string;
  action?: React.ReactNode;
  back?: boolean;
}) {
  return (
    <main className={deskPage}>
      <PageHeader
        back={back ? { href: "/judge", label: "Judging" } : undefined}
        title={title}
        dek={message || undefined}
      />
      {action}
    </main>
  );
}

const STATE_LINE = {
  open: { tone: "success", text: "Judging is open" },
  draft: { tone: "warning", text: "Judging has not opened yet" },
  closed: { tone: "neutral", text: "Judging is closed" },
} as const;

function Desk({
  hackathonId,
  context,
}: {
  hackathonId: string;
  context: DeskContext;
}) {
  const router = useRouter();
  const hydrated = useIsClient();
  const pathname = usePathname();
  const searchParams = useSearchParams();
  const [view, setView] = useState<View>("projects");
  const [filters, setFilters] = useState<QueueFilters>(DEFAULT_FILTERS);
  // Kept here, with the filters, because the project sheet replaces the list.
  const [skips, setSkips] = useState<SkipState>(NO_SKIPS);
  const [pickingRoom, setPickingRoom] = useState(false);
  // Whether the open project was opened from this page, so closing it can
  // step back in history instead of stacking another entry.
  const openedHere = useRef(false);
  // A judge who is not checked in has no seat to keep alive; the server would
  // only close it.
  const checkedIn = !context.checkIn || context.checkIn.checkedIn;
  useHeartbeat(hackathonId, checkedIn);

  const isMember = context.kind === "member";
  const hasProjects = context.challenges.length > 0;
  const projectId = searchParams.get("project");
  const projectChallenge = searchParams.get("challenge") ?? undefined;
  const judgingOpen = judgingState(context.state) === "open";
  // The itinerary holds the desk's one primary button while it has a project
  // to start; the project list then offers its buttons as secondary ones.
  const itinerary = useItinerary(hackathonId, checkedIn && !projectId);
  const startingEntryId =
    startableAssignment(itinerary.data?.presentations ?? [], judgingOpen)
      ?.entryId ?? null;

  const open = (entryId: string, challengeId: string) => {
    openedHere.current = true;
    const next = new URLSearchParams(searchParams.toString());
    next.set("project", entryId);
    next.set("challenge", challengeId);
    router.push(`${pathname}?${next.toString()}`);
  };
  const close = () => {
    if (openedHere.current) {
      openedHere.current = false;
      router.back();
    } else {
      router.replace(pathname);
    }
  };

  useEffect(() => {
    if (!hasProjects) return;
    return whenIdle(() => {
      loadEvaluationSheet().catch(() => {});
    });
  }, [hasProjects]);

  // The picker sits under the header; a judge sent here from a project may
  // come back to the list scrolled down.
  useEffect(() => {
    if (pickingRoom && !projectId) window.scrollTo(0, 0);
  }, [pickingRoom, projectId]);

  // Staff have not checked this judge in, and the server refuses their grades
  // until they do. The context is polled, so this gives way by itself.
  if (!checkedIn) {
    return (
      <main className={deskPage}>
        <JudgeCheckIn context={context} />
        <DeskAnnouncements hackathonId={hackathonId} />
      </main>
    );
  }

  if (projectId) {
    return (
      <main className={deskPage}>
        <DeskAnnouncements hackathonId={hackathonId} urgentOnly />
        {hydrated ? (
          <Suspense fallback={<SheetPending onClose={close} />}>
            <EvaluationSheet
              key={projectId}
              hackathonId={hackathonId}
              judgeId={context.judge?.id ?? null}
              entryId={projectId}
              challengeId={projectChallenge}
              onClose={close}
              onGraded={() => setSkips(NO_SKIPS)}
              canShortlist={isMember && judgingOpen}
              onPickRoom={
                isMember
                  ? () => {
                      setPickingRoom(true);
                      close();
                    }
                  : undefined
              }
            />
          </Suspense>
        ) : (
          <SheetPending onClose={close} />
        )}
      </main>
    );
  }

  const room = context.room;
  const state = STATE_LINE[judgingState(context.state)];
  const views: { id: View; text: string }[] = [
    { id: "projects", text: "Projects" },
    { id: "submitted", text: "Submitted" },
    ...(isMember ? [{ id: "shortlist" as const, text: "Shortlist" }] : []),
  ];

  return (
    <main className={deskPage}>
      {/* While picking, only urgent ones show, on top as on the sheet. */}
      {pickingRoom && (
        <DeskAnnouncements hackathonId={hackathonId} urgentOnly />
      )}

      <PageHeader
        back={isMember ? { href: "/judge", label: "Judging" } : undefined}
        kicker={
          isMember
            ? context.judge && `Judging as ${context.judge.displayName}`
            : [context.hackathon?.name, context.judge?.displayName]
                .filter(Boolean)
                .join(" · ")
        }
        title={
          isMember ? (context.hackathon?.name ?? "Judging") : "Guest judging"
        }
      />

      <section aria-label="Your station" className="-mt-2">
        <p className={deskLabel}>
          {room ? `Your ${room.kind}` : "Your room or table"}
        </p>
        <h2 className={`mt-1 ${itemTitle}`}>
          {room ? room.name : "None picked yet"}
        </h2>
        <p className={`mt-1 max-w-2xl ${body}`}>
          {room
            ? `${room.buildingName ? `${room.buildingName}. ` : ""}This ${room.kind} judges ${room.challengeLabel}.`
            : "Pick the room or table you are at, and its presentations come first."}
        </p>
        <div className="mt-3 flex flex-wrap items-center gap-x-5 gap-y-1">
          <p className={deskStatus(state.tone)}>{state.text}</p>
          {judgingOpen && (
            <TimeLeft
              assignments={itinerary.data?.presentations ?? []}
              serverNow={itinerary.data?.serverNow}
              receivedAt={itinerary.dataUpdatedAt}
            />
          )}
          {isMember && !pickingRoom && (
            <button
              type="button"
              className={`${textLink} min-h-11`}
              onClick={() => setPickingRoom(true)}
            >
              {room ? `Change ${room.kind}` : "Pick your room or table"}
            </button>
          )}
        </div>
      </section>

      {isMember &&
        !pickingRoom &&
        context.checkIn?.passId &&
        context.hackathon && (
          <div className="mt-5">
            <JudgePassRow
              hackathonId={context.hackathon.id}
              passId={context.checkIn.passId}
            />
          </div>
        )}

      {isMember && pickingRoom && (
        <RoomSwitcher
          hackathonId={hackathonId}
          onDone={(moved) => {
            setPickingRoom(false);
            // A new room means a new default challenge.
            if (moved) setFilters((f) => ({ ...f, challengeId: null }));
          }}
        />
      )}

      {!pickingRoom && <DeskAnnouncements hackathonId={hackathonId} />}

      {/* Assignments arrive with the page, but they are not in the server HTML: read at render time they would not match it. */}
      {!pickingRoom && hydrated && (
        <Itinerary
          hackathonId={hackathonId}
          judgingOpen={judgingOpen}
          onOpen={open}
          onPickRoom={isMember ? () => setPickingRoom(true) : undefined}
        />
      )}

      {/* Picking a room is a mode: the list waits until the judge is done. */}
      {!pickingRoom &&
        (!hasProjects ? (
          <EmptyState className="mt-10" title="No projects to judge yet">
            Organizers are still setting them up. This page refreshes on its
            own, so you can leave it open.
          </EmptyState>
        ) : (
          <DeskViews
            views={views}
            view={view}
            onView={setView}
            panel={
              view === "projects" ? (
                <ProjectQueue
                  hackathonId={hackathonId}
                  context={context}
                  filters={filters}
                  onFilters={setFilters}
                  onOpen={open}
                  skips={skips}
                  onSkips={setSkips}
                  onShowSubmitted={() => setView("submitted")}
                  startingEntryId={startingEntryId}
                  onPickRoom={isMember ? () => setPickingRoom(true) : undefined}
                />
              ) : view === "submitted" ? (
                <MySubmissions hackathonId={hackathonId} onOpen={open} />
              ) : (
                <Shortlist
                  hackathonId={hackathonId}
                  judgingState={judgingState(context.state)}
                />
              )
            }
          />
        ))}
    </main>
  );
}

/**
 * "Time left to judge" for the presentation the judge can grade now. It owns
 * its clock, so the rest of the desk does not redraw every second.
 */
function TimeLeft({
  assignments,
  serverNow,
  receivedAt,
}: {
  assignments: Parameters<typeof judgingDeadline>[0];
  serverNow: Parameters<typeof useServerNow>[0];
  receivedAt: number;
}) {
  const now = useServerNow(serverNow, receivedAt);
  const deadline = now === null ? null : judgingDeadline(assignments, now);
  if (now === null || deadline === null) return null;
  const seconds = Math.max(0, Math.ceil((deadline - now) / 1000));
  return (
    <p role="timer" className={deskMeta}>
      Time left to judge{" "}
      <span
        className={`font-semibold tabular-nums ${toneText[countdownTone(seconds)]}`}
      >
        {timeLeft(seconds)}
      </span>
    </p>
  );
}

function DeskViews({
  views,
  view,
  onView,
  panel,
}: {
  views: { id: View; text: string }[];
  view: View;
  onView: (view: View) => void;
  panel: React.ReactNode;
}) {
  return (
    <>
      <div role="tablist" aria-label="Desk" className={`mt-8 ${tabList}`}>
        {views.map((v) => (
          <button
            key={v.id}
            type="button"
            role="tab"
            id={`desk-tab-${v.id}`}
            aria-selected={view === v.id}
            aria-controls="desk-panel"
            className={`${tab(view === v.id)} min-h-11`}
            onClick={() => onView(v.id)}
            onPointerEnter={() => preloadView(v.id)}
            onFocus={() => preloadView(v.id)}
          >
            {v.text}
          </button>
        ))}
      </div>
      <div role="tabpanel" id="desk-panel" aria-labelledby={`desk-tab-${view}`}>
        {panel}
      </div>
    </>
  );
}
