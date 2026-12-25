import type { PortalNavIcon, PortalNavSection } from "@/lib/portal-nav";
import type { LucideIcon } from "lucide-react";
import type { ReactNode } from "react";
import { navHackathon, portalNavSections } from "@/lib/portal-nav";
import {
  BarChart3,
  BookOpen,
  Calendar,
  CalendarClock,
  ClipboardList,
  Code,
  FileText,
  Flag,
  Folder,
  FolderGit2,
  GraduationCap,
  Home,
  Layers,
  QrCode,
  Rocket,
  ScanLine,
  ShieldCheck,
  Trophy,
  Users,
  UsersRound,
} from "lucide-react";

import type { UserServiceGetPortalContextResponse as PortalContext } from "@query/contract/gen/query/v1/user_pb";

/** The nav as the server drew it: icons arrive as elements, not library code. */
export type PortalShellSection = {
  id: PortalNavSection["id"];
  /** Empty for Home, which has no menu or heading. */
  label: string;
  items: { name: string; href: string; icon: ReactNode; tab?: string }[];
};

const ICONS = {
  BarChart3,
  BookOpen,
  Calendar,
  CalendarClock,
  ClipboardList,
  Code,
  FileText,
  Flag,
  Folder,
  FolderGit2,
  GraduationCap,
  Home,
  Layers,
  QrCode,
  Rocket,
  ScanLine,
  ShieldCheck,
  Trophy,
  Users,
  UsersRound,
} satisfies Record<PortalNavIcon, LucideIcon>;

/**
 * The nav for one viewer, drawn on the server. The icon library stays out of
 * the browser's bundle: each icon arrives as an element that takes the colour
 * of the link around it.
 */
export function portalShellSections(
  portal: PortalContext | undefined,
  registrations: Parameters<typeof navHackathon>[0],
): PortalShellSection[] {
  return portalNavSections(
    portal,
    navHackathon(registrations, new Date()),
    registrations,
  ).map((section) => ({
    ...section,
    items: section.items.map(({ icon, ...item }) => {
      const Icon = ICONS[icon];
      return {
        ...item,
        icon: <Icon strokeWidth={1.8} className="h-[22px] w-[22px] shrink-0" />,
      };
    }),
  }));
}
