import type { UserServiceGetPortalContextResponse as PortalContext } from "@query/contract/gen/query/v1/user_pb";

import type { DateLike } from "./rpc/time";
import { isWithinEditionDates } from "./hackathon-next-step";
import { hackathonPathSegment } from "./hackathon-slug";
import { toDate } from "./rpc/time";

/** Lucide icon names; `portal-nav-sections.tsx` draws them. */
export type PortalNavIcon =
  | "BarChart3"
  | "BookOpen"
  | "Calendar"
  | "CalendarClock"
  | "ClipboardList"
  | "Code"
  | "FileText"
  | "Flag"
  | "Folder"
  | "FolderGit2"
  | "GraduationCap"
  | "Home"
  | "Layers"
  | "QrCode"
  | "Rocket"
  | "ScanLine"
  | "ShieldCheck"
  | "Trophy"
  | "Users"
  | "UsersRound";

type PortalNavItem = {
  name: string;
  href: string;
  icon: PortalNavIcon;
  /**
   * The label in the phone's tab bar. A viewer with a single section gets two
   * of its items as tabs, the ones with a label first.
   */
  tab?: string;
};

export type PortalNavSection = {
  id: "home" | "hackathon" | "club" | "admin";
  /** Empty for the unlabelled "home" section: it has no menu or heading. */
  label: string;
  items: PortalNavItem[];
};

/** The edition a hacker is in the middle of, as the nav needs it. */
type NavHackathon = { id: string; name: string };

/** How many days before it starts an edition pulls focus in the nav. */
const NAV_LEAD_DAYS = 2;

type NavFlags = {
  isAdmin: boolean;
  isBugTester: boolean;
  isScanner: boolean;
  isJudge: boolean;
  isProjectLeader: boolean;
};

function flags(ctx: PortalContext | undefined | null): NavFlags {
  return {
    isAdmin: !!ctx?.isAdmin,
    isBugTester: !!ctx?.isBugTester,
    isScanner: !!ctx?.isScanner,
    isJudge: !!ctx?.isJudge,
    isProjectLeader: !!ctx?.isProjectLeader,
  };
}

/**
 * The edition to put first in the nav: one the viewer is accepted to (or has
 * checked in at) that is running or starts within two days. Soonest first if
 * two qualify. Viewer's clock, day granularity.
 */
export function navHackathon(
  registrations:
    | readonly {
        registrationStatus: string;
        // Optional because a protobuf message field is; Go always sets them.
        hackathon?: {
          id: string;
          name: string;
          status: string;
          startDate?: DateLike;
          endDate?: DateLike;
        };
      }[]
    | null
    | undefined,
  now: Date,
): NavHackathon | null {
  const current = (registrations ?? [])
    .flatMap((r) => {
      const h = r.hackathon;
      return h?.startDate && h.endDate
        ? [
            {
              ...r,
              hackathon: { ...h, startDate: h.startDate, endDate: h.endDate },
            },
          ]
        : [];
    })
    .filter(
      (r) =>
        (r.registrationStatus === "approved" ||
          r.registrationStatus === "checked_in") &&
        r.hackathon.status !== "cancelled" &&
        isWithinEditionDates(r.hackathon, now, NAV_LEAD_DAYS),
    )
    .sort(
      (a, b) =>
        toDate(a.hackathon.startDate).getTime() -
        toDate(b.hackathon.startDate).getTime(),
    )[0];
  return current
    ? { id: current.hackathon.id, name: current.hackathon.name }
    : null;
}

const HOME: PortalNavSection = {
  id: "home",
  label: "",
  items: [{ name: "Home", href: "/dashboard", icon: "Home" }],
};

/**
 * The nav's sections for one viewer. Hackathon and Club are separate
 * domains that share an account: they never share a section, a label or a
 * scanner. Home leads everyone's nav with no heading, and Settings lives in
 * the account menu, not here.
 *
 * Staff (admins, bug testers) get the admin tools in the same Hackathon and
 * Club split, plus an Admin section. Club check-in is one link, "Club": the
 * old Club Check-In page lives inside it.
 *
 * While a hacker's edition is on (see `navHackathon`), "My <edition>" leads
 * the Hackathon section. Staff never get it.
 *
 * Everyone else gets a section once they are on that side, so a new person
 * sees only Home. Club: a member, a lapsed one (they renew there) or a project
 * leader. Hackathon: anyone with a registration (any status, any edition), a
 * judge or a scanner. This hides links only; no page is blocked. A missing
 * `ctx` or `registrations` is a read that failed or has not landed, not "none",
 * so it never takes a section away.
 */
export function portalNavSections(
  ctx: PortalContext | undefined | null,
  hackathon?: NavHackathon | null,
  registrations?: readonly unknown[] | null,
): PortalNavSection[] {
  const f = flags(ctx);

  // Bug testers browse the same admin tools read-only. The links that only
  // staff can load at all (project ownership, the resume book, the
  // super-admin staff page) are left out rather than shown as dead ends.
  if (f.isAdmin || f.isBugTester) {
    const staffOnly = new Set(["/lead", "/admin/resumes", "/admin/staff"]);
    const sections: PortalNavSection[] = [
      HOME,
      {
        id: "hackathon",
        label: "Hackathon",
        items: [
          { name: "Hackathons", href: "/admin/hackathons", icon: "Code" },
          // Go sets isScanner for every active staff row (admins and bug
          // testers included), and ScanPage gates on it, so staff get in.
          { name: "Check-in desk", href: "/scan", icon: "ScanLine" },
          { name: "Judging", href: "/admin/judging", icon: "ClipboardList" },
          { name: "Submissions", href: "/admin/projects", icon: "FolderGit2" },
        ],
      },
      {
        id: "club",
        label: "Club",
        items: [
          { name: "Club events", href: "/admin", icon: "Calendar" },
          { name: "Members", href: "/admin/members", icon: "Users" },
          { name: "Bootcamp", href: "/admin/bootcamp", icon: "GraduationCap" },
          { name: "Club projects", href: "/admin/initiatives", icon: "Rocket" },
          { name: "Projects you lead", href: "/lead", icon: "Flag" },
          { name: "Subteams", href: "/admin/subteams", icon: "UsersRound" },
          { name: "Resume book", href: "/admin/resumes", icon: "BookOpen" },
          { name: "Club growth", href: "/admin/analytics", icon: "BarChart3" },
          { name: "Club door scanner", href: "/scan/club", icon: "QrCode" },
        ],
      },
      {
        id: "admin",
        label: "Admin",
        items: [
          { name: "Semester", href: "/admin/semester", icon: "CalendarClock" },
          {
            name: "Staff and roles",
            href: "/admin/staff",
            icon: "ShieldCheck",
          },
          { name: "Docs", href: "/docs", icon: "FileText" },
        ],
      },
    ];
    return f.isAdmin
      ? sections
      : sections.map((section) => ({
          ...section,
          items: section.items.filter((item) => !staffOnly.has(item.href)),
        }));
  }

  const hackathonItems: PortalNavItem[] = [
    ...(hackathon
      ? [
          {
            name: `My ${hackathon.name}`,
            href: `/hackathons/${hackathonPathSegment(hackathon.name, hackathon.id)}`,
            icon: "Trophy" as const,
            tab: hackathon.name.split(/[\s:]+/)[0],
          },
        ]
      : []),
    {
      name: "Hackathons",
      href: "/hackathons",
      icon: "Calendar",
      tab: "Hackathons",
    },
    ...(f.isJudge
      ? [{ name: "Judging", href: "/judge", icon: "ClipboardList" as const }]
      : []),
    ...(f.isScanner
      ? [
          {
            name: "Check-in desk",
            href: "/scan",
            icon: "ScanLine" as const,
            tab: "Check-in",
          },
        ]
      : []),
  ];

  const clubItems: PortalNavItem[] = [
    // Check-in, the pass and membership all live on /club, member or not.
    { name: "Club", href: "/club", icon: "Users", tab: "Club" },
    { name: "Bootcamp", href: "/club/bootcamp", icon: "BookOpen" },
    {
      name: "Club projects",
      href: "/initiatives",
      icon: "Folder",
      tab: "Projects",
    },
    { name: "Subteams", href: "/subteams", icon: "Layers" },
    ...(f.isProjectLeader
      ? [{ name: "Projects you lead", href: "/lead", icon: "Flag" as const }]
      : []),
    // No club door scanner here: the club door is for club admins, whose nav is
    // the branch above. A volunteer is hackathon staff and has the Check-in desk.
  ];

  const onHackathon =
    !ctx || f.isJudge || f.isScanner || registrations?.length !== 0;
  const onClub =
    !ctx ||
    !!ctx.member?.isMember ||
    !!ctx.member?.hasLapsed ||
    f.isProjectLeader;

  const sections: PortalNavSection[] = [HOME];
  if (onHackathon) {
    sections.push({
      id: "hackathon",
      label: "Hackathon",
      items: hackathonItems,
    });
  }
  if (onClub) sections.push({ id: "club", label: "Club", items: clubItems });
  return sections;
}

/**
 * On the hackathon side alone, so shown no club content. Unlike the nav, a
 * read that has not landed answers no.
 */
export function isHackathonOnly(
  ctx: PortalContext | undefined | null,
  registrations: readonly unknown[] | null | undefined,
): boolean {
  if (!ctx || !registrations) return false;
  const sides = portalNavSections(ctx, null, registrations).map((s) => s.id);
  return sides.includes("hackathon") && !sides.includes("club");
}

/** Nav items that own child routes with items of their own, or with none. */
const PARENT_HREFS = new Set(["/admin", "/club", "/scan"]);

/**
 * Whether the nav item `href` is "you are here" on `pathname`. Nested routes
 * count: /lead/abc lights "Projects you lead". Pass every href in the nav as
 * `allHrefs`: a deeper item then wins (My <edition> inside /hackathons,
 * Bootcamp inside /club), and a child route no item claims still lights its
 * parent (/admin/events/abc lights "Club events"). Without `allHrefs`,
 * /dashboard, /admin, /club and /scan match their own path only.
 */
export function isPortalNavActive(
  pathname: string,
  href: string,
  allHrefs: readonly string[] = [],
): boolean {
  if (pathname === href) return true;
  if (href === "/dashboard") return false;
  if (PARENT_HREFS.has(href) && allHrefs.length === 0) return false;
  if (!pathname.startsWith(`${href}/`)) return false;
  // A deeper item that matches too (My <edition> inside /hackathons) wins.
  return !allHrefs.some(
    (other) =>
      other.startsWith(`${href}/`) &&
      (pathname === other || pathname.startsWith(`${other}/`)),
  );
}
