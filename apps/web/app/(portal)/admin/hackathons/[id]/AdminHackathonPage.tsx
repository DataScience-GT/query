"use client";

import { useEffect, useState, useSyncExternalStore } from "react";
import dynamic from "next/dynamic";
import Link from "next/link";
import { useParams, useRouter } from "next/navigation";
import { AttendeesTab } from "@/components/admin/hackathons/AttendeesTab";
import {
  editionDates,
  editionStatus,
} from "@/components/admin/hackathons/constants";
import {
  resolveView,
  TABS,
  VIEWS,
} from "@/components/admin/hackathons/edition-tabs";
import { EditionSubNav } from "@/components/admin/hackathons/EditionSubNav";
import {
  centerInRow,
  scrollCue,
} from "@/components/admin/hackathons/scroll-cue";
import { PageHeader } from "@/components/portal/page/PageHeader";
import { PageLoading } from "@/components/portal/page/PageLoading";
import { adminHackathonPath, decodeHackathonParam } from "@/lib/hackathon-slug";
import { errorText } from "@/lib/rpc/errors";
import { toDate } from "@/lib/rpc/time";
import {
  canViewAdmin,
  READ_ONLY_TITLE,
  usePortalContext,
  useReadOnly,
} from "@/lib/use-portal-context";
import {
  createConnectQueryKey,
  createQueryOptions,
  useQuery,
  useTransport,
} from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { useSession } from "next-auth/react";

import { HackathonService } from "@query/contract/gen/query/v1/hackathon_pb";
import {
  adminPage,
  btnPrimary,
  btnSecondary,
  meta,
  status as statusClass,
  tab as tabClass,
  tabList,
  textLink,
} from "@query/ui/classes";

// Applications is the default tab, so it ships with the page. The rest load
// when opened, and the browser fetches them once idle so a click finds them
// ready.
const loadEditForm = () =>
  import("@/components/admin/hackathons/EditHackathonForm").then(
    (m) => m.EditHackathonForm,
  );
const EditHackathonForm = dynamic(loadEditForm);
const loadScannerTab = () =>
  import("@/components/admin/hackathons/ScannerTab").then((m) => m.ScannerTab);
const ScannerTab = dynamic(loadScannerTab);
const loadStaffCheckInTab = () =>
  import("@/components/admin/hackathons/StaffCheckInTab").then(
    (m) => m.StaffCheckInTab,
  );
const StaffCheckInTab = dynamic(loadStaffCheckInTab);
const loadAnalyticsTab = () =>
  import("@/components/admin/hackathons/AnalyticsTab").then(
    (m) => m.AnalyticsTab,
  );
const AnalyticsTab = dynamic(loadAnalyticsTab);
const loadEventsTab = () =>
  import("@/components/admin/hackathons/EventsTab").then((m) => m.EventsTab);
const EventsTab = dynamic(loadEventsTab);
const loadJudgesTab = () =>
  import("@/components/admin/hackathons/JudgesTab").then((m) => m.JudgesTab);
const JudgesTab = dynamic(loadJudgesTab);
const loadVolunteersTab = () =>
  import("@/components/admin/hackathons/VolunteersTab").then(
    (m) => m.VolunteersTab,
  );
const VolunteersTab = dynamic(loadVolunteersTab);
const loadAnnouncementsTab = () =>
  import("@/components/admin/hackathons/AnnouncementsTab").then(
    (m) => m.AnnouncementsTab,
  );
const AnnouncementsTab = dynamic(loadAnnouncementsTab);
const loadPointsTab = () =>
  import("@/components/admin/hackathons/points/PointsAdminTab").then(
    (m) => m.PointsAdminTab,
  );
const PointsAdminTab = dynamic(loadPointsTab);
const loadStoreTab = () =>
  import("@/components/admin/hackathons/points/StoreTab").then(
    (m) => m.StoreTab,
  );
const StoreTab = dynamic(loadStoreTab);
const preloadTabs = () => {
  for (const load of [
    loadEditForm,
    loadScannerTab,
    loadStaffCheckInTab,
    loadAnalyticsTab,
    loadEventsTab,
    loadJudgesTab,
    loadVolunteersTab,
    loadAnnouncementsTab,
    loadPointsTab,
    loadStoreTab,
  ])
    void load();
};

// The tab, and the view inside it, live in the URL hash like the judging
// console: a reload, a pasted link and the schedule links on the hackathons
// list land where the organizer meant instead of on Applications. Hashes from
// the ten-tab page still resolve (see edition-tabs).
const subscribeHash = (onChange: () => void) => {
  window.addEventListener("hashchange", onChange);
  return () => window.removeEventListener("hashchange", onChange);
};

function useEditionView() {
  const hash = useSyncExternalStore(
    subscribeHash,
    () => window.location.hash.slice(1),
    () => "",
  );
  return resolveView(hash);
}

export default function AdminHackathonDashboard() {
  const { status } = useSession();
  const params = useParams();
  const router = useRouter();
  const queryClient = useQueryClient();
  const transport = useTransport();
  const readOnly = useReadOnly();
  const rawId = params?.id;
  const hackathonId = decodeHackathonParam(
    Array.isArray(rawId)
      ? (rawId[0] ?? "")
      : ((rawId as string | undefined) ?? ""),
  );
  const { tab: activeTab, view: activeView } = useEditionView();
  const [editing, setEditing] = useState(false);

  useEffect(() => {
    const id = window.setTimeout(preloadTabs, 1000);
    return () => window.clearTimeout(id);
  }, []);

  const { data: portalContext, isLoading: portalLoading } = usePortalContext();
  const {
    data: hackathon,
    isLoading,
    error,
    refetch,
  } = useQuery(
    HackathonService.method.getById,
    { id: hackathonId },
    { enabled: !!hackathonId && canViewAdmin(portalContext) },
  );

  // isLoading is false on the render where the query flips enabled but has not
  // started fetching, and it is false again once the query has errored. Both
  // used to fall through to a bare `return null`, which paints the dashboard as
  // an unexplained black screen instead of a spinner or the actual failure.
  const settled = !!hackathon || !!error;

  if (status === "loading" || portalLoading) {
    return <PageLoading variant="admin" />;
  }

  // Not found rather than a permission error: telling a non-admin that this
  // edition exists behind a door they cannot open is the whole leak, and the
  // query is disabled for them anyway, so waiting on it spun forever.
  if (!canViewAdmin(portalContext)) {
    return <DashboardUnavailable message="Hackathon not found" />;
  }

  if (isLoading || !settled) {
    return <PageLoading variant="admin" />;
  }

  if (!hackathon) {
    return (
      <DashboardUnavailable
        message={(error ? errorText(error) : "") || "Hackathon not found"}
        onRetry={() => refetch()}
      />
    );
  }

  // A rename moves the dashboard to a new slug and the old one stops
  // resolving, so follow the row to its new path instead of landing on
  // "Hackathon not found" the moment the save succeeds.
  const finishEdit = async () => {
    setEditing(false);
    queryClient.invalidateQueries({
      queryKey: createConnectQueryKey({
        schema: HackathonService.method.listAll,
        cardinality: undefined,
      }),
    });
    try {
      const fresh = await queryClient.fetchQuery({
        ...createQueryOptions(
          HackathonService.method.getById,
          { id: hackathon.id },
          { transport },
        ),
        ...{ staleTime: 0 },
      });
      const next = adminHackathonPath(fresh.name, fresh.id);
      if (next !== window.location.pathname) {
        router.replace(`${next}${window.location.hash}`);
        return;
      }
    } catch {
      // Fall through: the invalidation below surfaces the failure on the page.
    }
    queryClient.invalidateQueries({
      queryKey: createConnectQueryKey({
        schema: HackathonService.method.getById,
        cardinality: undefined,
      }),
    });
  };

  const edition = editionStatus(hackathon.status);
  const when = [
    editionDates(
      hackathon.startDate ? toDate(hackathon.startDate) : undefined,
      hackathon.endDate ? toDate(hackathon.endDate) : undefined,
    ),
    hackathon.location,
  ]
    .filter(Boolean)
    .join(" · ");

  return (
    <main className={adminPage}>
      <PageHeader
        variant="admin"
        back={{ href: "/admin/hackathons", label: "Hackathons" }}
        title={hackathon.name}
        dek={when || undefined}
        actions={
          <>
            <span className={statusClass(edition.tone)}>{edition.label}</span>
            <Link
              href={`/admin/judging/${hackathon.id}`}
              className={btnSecondary}
            >
              Open judging
            </Link>
            <button
              type="button"
              onClick={() => setEditing(true)}
              disabled={readOnly}
              title={readOnly ? READ_ONLY_TITLE : undefined}
              className={btnSecondary}
            >
              Edit
            </button>
          </>
        }
      />

      {/* Scrolls sideways on a phone and bleeds to the screen edge, so a tab
          cut off at the edge says there are more. */}
      <nav aria-label="Edition sections">
        <div
          style={scrollCue}
          className={`-mx-5 gap-5 px-5 sm:mx-0 sm:gap-6 sm:px-0 ${tabList}`}
        >
          {TABS.map((tab) => (
            <a
              key={tab.id}
              ref={activeTab === tab.id ? centerInRow : undefined}
              href={`#${tab.id}`}
              aria-current={activeTab === tab.id ? "page" : undefined}
              className={`focus-visible:outline-accent inline-flex min-h-11 items-center focus-visible:outline-2 focus-visible:outline-offset-2 ${tabClass(activeTab === tab.id)}`}
            >
              {tab.label}
            </a>
          ))}
        </div>
      </nav>

      <div className="mt-8">
        {activeTab === "applications" && (
          <AttendeesTab
            hackathonId={hackathon.id}
            hackathonName={hackathon.name}
            status={hackathon.status}
          />
        )}

        {activeTab === "check-in" && (
          <>
            <EditionSubNav
              label="Check-in views"
              views={VIEWS["check-in"]}
              current={activeView}
            />
            {activeView === "staff-check-in" ? (
              <StaffCheckInTab hackathonId={hackathon.id} />
            ) : (
              <ScannerTab hackathonId={hackathon.id} />
            )}
            <p className={`mt-10 ${meta}`}>
              Working the door from a phone?{" "}
              <Link href="/scan" className={textLink}>
                Open the check-in desk
              </Link>
              .
            </p>
          </>
        )}

        {activeTab === "schedule" && <EventsTab hackathonId={hackathon.id} />}

        {activeTab === "announcements" && (
          <AnnouncementsTab
            hackathonId={hackathon.id}
            hackathonName={hackathon.name}
            status={hackathon.status}
          />
        )}

        {activeTab === "people" && (
          <>
            <EditionSubNav
              label="People views"
              views={VIEWS.people}
              current={activeView}
            />
            {activeView === "volunteers" ? (
              hackathon.startDate && (
                <VolunteersTab
                  hackathonId={hackathon.id}
                  hackathonName={hackathon.name}
                  startDate={toDate(hackathon.startDate)}
                />
              )
            ) : (
              <JudgesTab
                hackathonId={hackathon.id}
                hackathonName={hackathon.name}
              />
            )}
          </>
        )}

        {activeTab === "points" && (
          <>
            <EditionSubNav
              label="Points and store views"
              views={VIEWS.points}
              current={activeView}
            />
            {activeView === "store" ? (
              <StoreTab hackathonId={hackathon.id} />
            ) : (
              <PointsAdminTab hackathonId={hackathon.id} />
            )}
          </>
        )}

        {activeTab === "stats" && <AnalyticsTab hackathonId={hackathon.id} />}
      </div>

      {editing && (
        <EditHackathonForm
          hackathonId={hackathon.id}
          onClose={() => setEditing(false)}
          onSaved={finishEdit}
        />
      )}
    </main>
  );
}

function DashboardUnavailable({
  message,
  onRetry,
}: {
  message: string;
  onRetry?: () => void;
}) {
  return (
    <main className={adminPage}>
      <PageHeader
        variant="admin"
        back={{ href: "/admin/hackathons", label: "Hackathons" }}
        title="Hackathon unavailable"
        dek={<span className="break-words">{message}</span>}
        actions={
          onRetry ? (
            <button type="button" onClick={onRetry} className={btnPrimary}>
              Try again
            </button>
          ) : undefined
        }
      />
    </main>
  );
}
