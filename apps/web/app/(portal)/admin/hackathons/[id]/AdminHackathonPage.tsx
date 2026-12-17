"use client";

import { useSession } from "next-auth/react";
import {
  READ_ONLY_TITLE,
  canViewAdmin,
  usePortalContext,
  useReadOnly,
} from "@/lib/use-portal-context";
import { useParams, useRouter } from "next/navigation";
import { useEffect, useState, useSyncExternalStore } from "react";
import dynamic from "next/dynamic";
import Link from "next/link";
import { adminHackathonPath, decodeHackathonParam } from "@/lib/hackathon-slug";
import { LoadingScreen } from "@/components/portal/LoadingScreen";
import { errorText } from "@/lib/rpc/errors";
import { toDate } from "@/lib/rpc/time";
import { AttendeesTab } from "@/components/admin/hackathons/AttendeesTab";
import {
  body,
  btnPrimary,
  btnSecondary,
  sectionTitle,
  tab as tabClass,
  tabList,
} from "@query/ui/classes";
import {
  BarChart3,
  Calendar,
  Coins,
  Gavel,
  HeartHandshake,
  Megaphone,
  ScanLine,
  Store,
  UserCheck,
  Users,
} from "lucide-react";
import {
  useQuery,
  createConnectQueryKey,
  createQueryOptions,
  useTransport,
} from "@connectrpc/connect-query";
import { HackathonService } from "@query/contract/gen/query/v1/hackathon_pb";
import { useQueryClient } from "@tanstack/react-query";

// Applications is the default tab, so it ships with the page. The rest load
// when opened, and the browser fetches them once idle so a click finds them
// ready.
const loadEditForm = () => import("@/components/admin/hackathons/EditHackathonForm").then((m) => m.EditHackathonForm);
const EditHackathonForm = dynamic(loadEditForm);
const loadScannerTab = () => import("@/components/admin/hackathons/ScannerTab").then((m) => m.ScannerTab);
const ScannerTab = dynamic(loadScannerTab);
const loadStaffCheckInTab = () => import("@/components/admin/hackathons/StaffCheckInTab").then((m) => m.StaffCheckInTab);
const StaffCheckInTab = dynamic(loadStaffCheckInTab);
const loadAnalyticsTab = () => import("@/components/admin/hackathons/AnalyticsTab").then((m) => m.AnalyticsTab);
const AnalyticsTab = dynamic(loadAnalyticsTab);
const loadEventsTab = () => import("@/components/admin/hackathons/EventsTab").then((m) => m.EventsTab);
const EventsTab = dynamic(loadEventsTab);
const loadJudgesTab = () => import("@/components/admin/hackathons/JudgesTab").then((m) => m.JudgesTab);
const JudgesTab = dynamic(loadJudgesTab);
const loadVolunteersTab = () => import("@/components/admin/hackathons/VolunteersTab").then((m) => m.VolunteersTab);
const VolunteersTab = dynamic(loadVolunteersTab);
const loadAnnouncementsTab = () => import("@/components/admin/hackathons/AnnouncementsTab").then((m) => m.AnnouncementsTab);
const AnnouncementsTab = dynamic(loadAnnouncementsTab);
const loadPointsTab = () => import("@/components/admin/hackathons/points/PointsAdminTab").then((m) => m.PointsAdminTab);
const PointsAdminTab = dynamic(loadPointsTab);
const loadStoreTab = () => import("@/components/admin/hackathons/points/StoreTab").then((m) => m.StoreTab);
const StoreTab = dynamic(loadStoreTab);
const preloadTabs = () => {
  for (const load of [loadEditForm, loadScannerTab, loadStaffCheckInTab, loadAnalyticsTab, loadEventsTab, loadJudgesTab, loadVolunteersTab, loadAnnouncementsTab, loadPointsTab, loadStoreTab]) void load();
};

const TABS = [
  "events",
  "scanner",
  "staff-check-in",
  "attendees",
  "analytics",
  "judges",
  "volunteers",
  "points",
  "store",
  "announcements",
] as const;

type Tab = (typeof TABS)[number];

// The tab lives in the URL hash, like the judging console: a reload, a pasted
// link and the schedule links on the hackathons list (#events) land on the
// tab the organiser meant instead of Applications.
const subscribeHash = (onChange: () => void) => {
  window.addEventListener("hashchange", onChange);
  return () => window.removeEventListener("hashchange", onChange);
};

function useTab(): Tab {
  const hash = useSyncExternalStore(
    subscribeHash,
    () => window.location.hash.slice(1),
    () => "",
  );
  return TABS.find((t) => t === hash) ?? "attendees";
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
    Array.isArray(rawId) ? (rawId[0] ?? "") : ((rawId as string | undefined) ?? ""),
  );
  const activeTab = useTab();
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
    return <LoadingScreen message="Loading…" />;
  }

  // Not found rather than a permission error: telling a non-admin that this
  // edition exists behind a door they cannot open is the whole leak, and the
  // query is disabled for them anyway, so waiting on it spun forever.
  if (!canViewAdmin(portalContext)) {
    return <DashboardUnavailable message="Hackathon not found" />;
  }

  if (isLoading || !settled) {
    return <LoadingScreen message="Loading…" />;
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

  const icon = { className: "w-4 h-4", strokeWidth: 1.75, "aria-hidden": true } as const;
  const tabs: { id: Tab; label: string; icon: React.ReactNode }[] = [
    {
      id: "attendees",
      label: "Applications",
      icon: <Users {...icon} />,
    },
    {
      id: "events",
      label: "Events",
      icon: <Calendar {...icon} />,
    },
    { id: "scanner", label: "Scan", icon: <ScanLine {...icon} /> },
    {
      id: "staff-check-in",
      label: "Staff check-in",
      icon: <UserCheck {...icon} />,
    },
    {
      id: "analytics",
      label: "Stats",
      icon: <BarChart3 {...icon} />,
    },
    { id: "judges", label: "Judges", icon: <Gavel {...icon} /> },
    {
      id: "volunteers",
      label: "Volunteers",
      icon: <HeartHandshake {...icon} />,
    },
    { id: "points", label: "Points", icon: <Coins {...icon} /> },
    { id: "store", label: "Store", icon: <Store {...icon} /> },
    {
      id: "announcements",
      label: "Email",
      icon: <Megaphone {...icon} />,
    },
  ];

  return (
    <div className="relative min-h-screen bg-[var(--bg-primary)] text-[var(--text-muted)] flex flex-col pb-32 md:pb-12">
      <header className="relative sticky top-0 z-30 bg-[var(--bg-primary)] border-b border-[var(--border-subtle)] md:border-b-0">
        <div className="max-w-7xl mx-auto px-5 sm:px-8 md:px-12 pt-4 pb-4 md:pb-0">
          <div className="flex flex-col gap-3 sm:flex-row sm:items-end sm:justify-between sm:gap-4">
            <div className="flex-1 min-w-0">
              <Link
                href="/admin/hackathons"
                className="text-[13px] text-[var(--text-subtle)] hover:text-[var(--text-primary)] transition-colors"
                aria-label="Back to hackathons hub"
              >
                ← <span className="hidden md:inline">All hackathons</span>
              </Link>
              <h1 className="mt-2 truncate font-[family-name:var(--font-display)] text-[28px] md:text-[40px] font-semibold leading-tight tracking-[-0.02em] text-[var(--text-primary)]">
                {hackathon.name}
              </h1>
            </div>
            <div className="flex flex-wrap items-center gap-2">
              {activeTab === "attendees" && (
                // ScannerTab is rendered on this page; there is no
                // /admin/hackathons/[id]/scanner route to link to.
                <a href="#scanner" className={btnSecondary}>
                  <ScanLine
                    className="w-4 h-4 shrink-0"
                    strokeWidth={1.75}
                    aria-hidden="true"
                  />
                  Scan
                </a>
              )}
              <Link
                href={`/admin/judging/${hackathon.id}`}
                className={btnSecondary}
              >
                <Gavel
                  className="w-4 h-4 shrink-0"
                  strokeWidth={1.75}
                  aria-hidden="true"
                />
                Judging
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
            </div>
          </div>

          {/* DESKTOP TABS - Hidden on mobile */}
          <div className={`hidden md:flex mt-6 ${tabList}`}>
            {tabs.map((tab) => (
              <a
                key={tab.id}
                href={`#${tab.id}`}
                aria-current={activeTab === tab.id ? "page" : undefined}
                className={`focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent ${tabClass(activeTab === tab.id)}`}
              >
                {tab.label}
              </a>
            ))}
          </div>
        </div>
      </header>

      {/* MAIN CONTENT AREA */}
      <main className="flex-1 px-5 sm:px-8 md:px-12 py-6 md:py-8 min-h-[calc(100vh-200px)]">
        <div className="max-w-7xl mx-auto w-full">
          {activeTab === "events" && <EventsTab hackathonId={hackathon.id} />}
          {activeTab === "scanner" && <ScannerTab hackathonId={hackathon.id} />}
          {activeTab === "staff-check-in" && (
            <StaffCheckInTab hackathonId={hackathon.id} />
          )}
          {activeTab === "attendees" && (
            <AttendeesTab
              hackathonId={hackathon.id}
              hackathonName={hackathon.name}
              status={hackathon.status}
            />
          )}
          {activeTab === "analytics" && (
            <AnalyticsTab hackathonId={hackathon.id} />
          )}
          {activeTab === "judges" && (
            <JudgesTab hackathonId={hackathon.id} hackathonName={hackathon.name} />
          )}
          {activeTab === "volunteers" && hackathon.startDate && (
            <VolunteersTab
              hackathonId={hackathon.id}
              hackathonName={hackathon.name}
              startDate={toDate(hackathon.startDate)}
            />
          )}
          {activeTab === "points" && (
            <PointsAdminTab hackathonId={hackathon.id} />
          )}
          {activeTab === "store" && <StoreTab hackathonId={hackathon.id} />}
          {activeTab === "announcements" && (
            <AnnouncementsTab
              hackathonId={hackathon.id}
              status={hackathon.status}
            />
          )}
        </div>
      </main>

      {/* MOBILE BOTTOM NAVIGATION */}
      {/* Scrolls horizontally rather than a fixed 5-column grid: there are
          nine tabs, so the last ones would be laid out off the right edge of
          the phone an organizer actually carries — unreachable, with nothing
          to suggest they existed. */}
      <div className="md:hidden fixed bottom-0 left-0 right-0 bg-[var(--bg-primary)] border-t border-[var(--border-subtle)] z-40 flex overflow-x-auto pb-safe [scrollbar-width:none] [&::-webkit-scrollbar]:hidden">
        {tabs.map((tab) => (
          <a
            key={tab.id}
            href={`#${tab.id}`}
            aria-current={activeTab === tab.id ? "page" : undefined}
            className={`shrink-0 basis-1/5 flex flex-col items-center justify-center gap-1 border-t-2 -mt-px py-3 transition-colors ${
              activeTab === tab.id
                ? "border-accent text-[var(--text-primary)] font-semibold"
                : "border-transparent text-[var(--text-muted)]"
            }`}
          >
            {tab.icon}
            <span className="text-[12px]">{tab.label}</span>
          </a>
        ))}
      </div>

      {editing && (
        <EditHackathonForm
          hackathonId={hackathon.id}
          onClose={() => setEditing(false)}
          onSaved={finishEdit}
        />
      )}
    </div>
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
    <div className="min-h-screen bg-[var(--bg-primary)] flex items-center justify-center p-6">
      <div className="w-full max-w-md">
        <h1 className={sectionTitle}>Hackathon unavailable</h1>
        <p className={`mt-3 break-words ${body}`}>{message}</p>
        <div className="mt-8 flex flex-col sm:flex-row gap-3">
          {onRetry && (
            <button type="button" onClick={onRetry} className={btnPrimary}>
              Try again
            </button>
          )}
          <Link href="/admin/hackathons" className={btnSecondary}>
            Back to hackathons
          </Link>
        </div>
      </div>
    </div>
  );
}
