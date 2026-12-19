"use client";

import { useState } from "react";
import { usePathname } from "next/navigation";

import type { PortalSidebarSection } from "./PortalSidebar";
import PortalSidebar from "./PortalSidebar";

export default function PortalWrapper({
  sections,
  children,
}: {
  sections: PortalSidebarSection[];
  children: React.ReactNode;
}) {
  const pathname = usePathname();
  // Pages inside (portal) that a signed-out stranger is meant to see. They need
  // the tRPC and session providers this group mounts, but a portal sidebar full
  // of links they cannot use is the wrong first impression. Guest judges come
  // in through a room's QR code with no account at all.
  const isAuthPage =
    pathname === "/hacklytics" ||
    pathname.startsWith("/judge/guest") ||
    pathname.startsWith("/judge/activate");

  // Open by default: collapsed, the rail is a column of unlabeled icons.
  const [isSidebarOpen, setIsSidebarOpen] = useState(true);

  return (
    <div className="flex min-h-screen flex-col bg-[var(--bg-primary)] text-[var(--text-primary)] md:flex-row">
      {!isAuthPage && (
        <PortalSidebar
          isOpen={isSidebarOpen}
          setIsOpen={setIsSidebarOpen}
          sections={sections}
        />
      )}
      <div
        className={`w-full flex-1 transition-[padding] duration-200 ${isAuthPage ? "" : isSidebarOpen ? "pt-16 md:pt-0 md:pl-60" : "pt-16 md:pt-0 md:pl-[72px]"}`}
      >
        {children}
      </div>
    </div>
  );
}
