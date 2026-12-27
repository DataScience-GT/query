"use client";

import { usePathname } from "next/navigation";

import type { PortalShellSection } from "./portal-nav-sections";
import { PortalTabBar } from "./shell/PortalTabBar";
import { PortalTopBar, PortalTopBarLoading } from "./shell/PortalTopBar";

// The Hacklytics look: every hackathon page, and Home for someone who only has
// the hackathon side.
function isBloomRoute(pathname: string, sections?: PortalShellSection[]) {
  if (pathname === "/hackathons" || pathname.startsWith("/hackathons/")) {
    return true;
  }
  return (
    pathname === "/dashboard" &&
    sections?.map((s) => s.id).join() === "home,hackathon"
  );
}

export default function PortalWrapper({
  sections,
  children,
}: {
  /** Left out while the visitor's menu is still being read. */
  sections?: PortalShellSection[];
  children: React.ReactNode;
}) {
  const pathname = usePathname();
  // Pages inside (portal) that a signed-out stranger is meant to see. They need
  // the tRPC and session providers this group mounts, but a portal nav full of
  // links they cannot use is the wrong first impression. Guest judges come in
  // through a room's QR code with no account at all.
  const isAuthPage =
    pathname === "/hacklytics" ||
    pathname.startsWith("/judge/guest") ||
    pathname.startsWith("/judge/activate");

  const shell = isAuthPage
    ? ""
    : `portal-shell relative isolate overflow-x-clip ${isBloomRoute(pathname, sections) ? "portal-bloom" : ""}`;

  return (
    <div
      className={`flex min-h-screen flex-col bg-[var(--bg-primary)] text-[var(--text-primary)] ${shell}`}
    >
      {!isAuthPage &&
        (sections ? (
          <PortalTopBar sections={sections} />
        ) : (
          <PortalTopBarLoading />
        ))}
      <div
        className={`w-full flex-1 ${isAuthPage ? "" : "pb-[var(--portal-tabbar)]"}`}
      >
        {children}
      </div>
      {!isAuthPage && sections && <PortalTabBar sections={sections} />}
    </div>
  );
}
