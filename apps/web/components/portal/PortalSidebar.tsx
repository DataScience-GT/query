"use client";

import type { ReactNode } from "react";
import { useEffect, useState } from "react";
import Image from "next/image";
import Link from "next/link";
import { usePathname } from "next/navigation";
import { isPortalNavActive } from "@/lib/portal-nav";
import { useIsClient } from "@/lib/use-is-client";
import {
  LogOut,
  Menu,
  Moon,
  PanelLeftClose,
  Settings,
  Sun,
  X,
} from "lucide-react";
import { signOut, useSession } from "next-auth/react";
import { useTheme } from "next-themes";

import logo from "../../assets/images/dsgt/apple-touch-icon.png";

/** The nav as the server drew it: icons arrive as elements, not library code. */
export type PortalSidebarSection = {
  id: string;
  /** Empty draws the section without a heading. */
  label: string;
  items: { name: string; href: string; icon: ReactNode }[];
};

interface PortalSidebarProps {
  isOpen: boolean;
  setIsOpen: (isOpen: boolean) => void;
  sections: PortalSidebarSection[];
  /** The page draws its own fixed look, so the light/dark switch is hidden. */
  fixedTheme?: boolean;
}

export default function PortalSidebar({
  isOpen,
  setIsOpen,
  sections,
  fixedTheme = false,
}: PortalSidebarProps) {
  const [isMobileOpen, setIsMobileOpen] = useState(false);
  const pathname = usePathname();
  const { data: session } = useSession();
  const { theme, setTheme } = useTheme();
  const mounted = useIsClient();

  const navHrefs = sections.flatMap((section) =>
    section.items.map((item) => item.href),
  );

  // Prevent scrolling when mobile menu is open
  useEffect(() => {
    if (isMobileOpen) document.body.style.overflow = "hidden";
    else document.body.style.overflow = "unset";
    return () => {
      document.body.style.overflow = "unset";
    };
  }, [isMobileOpen]);

  const themeLabel = theme === "dark" ? "Light theme" : "Dark theme";
  const ThemeIcon = theme === "dark" ? Sun : Moon;

  const brand = (
    <Link
      href="/dashboard"
      className="group flex min-h-11 items-center gap-2.5"
    >
      <Image
        src={logo}
        alt=""
        className="h-7 w-7 transition-transform duration-500 group-hover:rotate-[360deg]"
        width={28}
        height={28}
      />
      <span className="text-xl leading-none font-bold tracking-tighter text-[var(--text-primary)]">
        DS@GT
      </span>
    </Link>
  );

  // Settings sits in the footer for everyone, above the theme switch.
  const settingsActive = isPortalNavActive(pathname, "/settings", navHrefs);
  const footerItem =
    "flex w-full items-center gap-3 rounded-[var(--radius-sm)] px-3 py-2 text-sm transition-colors";
  const textButton = `${footerItem} text-[var(--text-muted)] hover:text-[var(--text-primary)] hover:bg-[var(--bg-secondary)]`;
  const settingsClass = `${footerItem} ${
    settingsActive
      ? "text-[var(--text-primary)] font-semibold bg-[var(--bg-secondary)]"
      : "text-[var(--text-muted)] hover:text-[var(--text-primary)] hover:bg-[var(--bg-secondary)]"
  }`;

  return (
    <>
      {/* Mobile top bar */}
      <div className="fixed top-0 right-0 left-0 z-40 flex h-16 items-center justify-between border-b border-[var(--border-subtle)] bg-[var(--bg-primary)] px-4 md:hidden">
        {brand}
        <button
          type="button"
          onClick={() => setIsMobileOpen(true)}
          aria-label="Open menu"
          className="flex h-11 w-11 items-center justify-center rounded-[var(--radius-sm)] transition-colors hover:bg-[var(--bg-secondary)]"
        >
          <Menu
            className="h-5 w-5 text-[var(--text-primary)]"
            strokeWidth={1.75}
          />
        </button>
      </div>

      {/* Mobile menu */}
      {isMobileOpen && (
        <div className="fixed inset-0 z-50 flex flex-col overflow-y-auto bg-[var(--bg-primary)] px-6 pt-4 pb-8 md:hidden">
          <div className="flex h-12 items-center justify-between">
            {brand}
            <button
              type="button"
              onClick={() => setIsMobileOpen(false)}
              aria-label="Close menu"
              className="rounded-[var(--radius-sm)] p-2.5 transition-colors hover:bg-[var(--bg-secondary)]"
            >
              <X
                className="h-5 w-5 text-[var(--text-primary)]"
                strokeWidth={1.75}
              />
            </button>
          </div>

          <nav className="mt-8 flex flex-col gap-8">
            {sections.map((section) => (
              <div key={section.id}>
                {section.label && (
                  <h3 className="mb-2 text-xs text-[var(--text-subtle)]">
                    {section.label}
                  </h3>
                )}
                <div className="flex flex-col border-t border-[var(--border-subtle)]">
                  {section.items.map((route) => {
                    const isActive = isPortalNavActive(
                      pathname,
                      route.href,
                      navHrefs,
                    );
                    return (
                      <Link
                        key={route.href}
                        href={route.href}
                        onClick={() => setIsMobileOpen(false)}
                        aria-current={isActive ? "page" : undefined}
                        className={`flex items-center justify-between border-b border-[var(--border-subtle)] py-3.5 font-[family-name:var(--font-display)] text-2xl tracking-[-0.01em] ${
                          isActive
                            ? "font-semibold text-[var(--text-primary)]"
                            : "text-[var(--text-muted)]"
                        }`}
                      >
                        {route.name}
                        {isActive && (
                          <span
                            className="bg-accent h-2 w-2 rounded-full"
                            aria-hidden="true"
                          />
                        )}
                      </Link>
                    );
                  })}
                </div>
              </div>
            ))}
          </nav>

          <div className="mt-auto flex flex-col gap-1 pt-10">
            <div className="flex items-center gap-3 pb-4">
              <img
                src={session?.user?.image || "/avatars/default.svg"}
                alt=""
                className="h-9 w-9 rounded-full object-cover"
              />
              <div className="min-w-0">
                <p className="truncate text-sm font-semibold text-[var(--text-primary)]">
                  {session?.user?.name || "Guest"}
                </p>
                <p className="truncate text-xs text-[var(--text-subtle)]">
                  {session?.user?.email}
                </p>
              </div>
            </div>
            <Link
              href="/settings"
              onClick={() => setIsMobileOpen(false)}
              aria-current={settingsActive ? "page" : undefined}
              className={`${settingsClass} min-h-11`}
            >
              <Settings className="h-4 w-4" strokeWidth={1.75} />
              Settings
            </Link>
            {mounted && !fixedTheme && (
              <button
                type="button"
                onClick={() => setTheme(theme === "dark" ? "light" : "dark")}
                className={`${textButton} min-h-11`}
              >
                <ThemeIcon className="h-4 w-4" strokeWidth={1.75} />
                {themeLabel}
              </button>
            )}
            <button
              type="button"
              onClick={() => signOut({ callbackUrl: "/login" })}
              className={`${textButton} min-h-11`}
            >
              <LogOut className="h-4 w-4" strokeWidth={1.75} /> Sign out
            </button>
          </div>
        </div>
      )}

      {/* Desktop sidebar */}
      <div
        className={`fixed top-0 left-0 z-40 hidden h-screen flex-col border-r border-[var(--border-subtle)] bg-[var(--bg-primary)] transition-[width] duration-200 md:flex ${isOpen ? "w-60" : "w-[72px]"}`}
      >
        <div
          className={`flex h-20 items-center ${isOpen ? "justify-between px-6" : "justify-center"}`}
        >
          {isOpen ? (
            brand
          ) : (
            <button
              type="button"
              onClick={() => setIsOpen(true)}
              aria-label="Expand sidebar"
              title="Expand sidebar"
              className="rounded-[var(--radius-sm)] p-2 transition-colors hover:bg-[var(--bg-secondary)]"
            >
              <Image
                src={logo}
                alt=""
                className="h-6 w-6"
                width={24}
                height={24}
              />
            </button>
          )}
          {isOpen && (
            <button
              type="button"
              onClick={() => setIsOpen(false)}
              aria-label="Collapse sidebar"
              title="Collapse sidebar"
              className="-mr-2 rounded-[var(--radius-sm)] p-2 transition-colors hover:bg-[var(--bg-secondary)]"
            >
              <PanelLeftClose
                className="h-4 w-4 text-[var(--text-subtle)]"
                strokeWidth={1.75}
              />
            </button>
          )}
        </div>

        <nav
          className={`flex-1 overflow-y-auto pb-6 ${isOpen ? "px-3" : "px-2"}`}
        >
          {sections.map((section, index) => (
            <div key={section.id} className={index > 0 ? "mt-7" : "mt-1"}>
              {isOpen
                ? section.label && (
                    <div className="px-3 pb-1.5 text-xs text-[var(--text-subtle)]">
                      {section.label}
                    </div>
                  )
                : index > 0 && (
                    <div className="mx-auto mb-3 h-px w-6 bg-[var(--border-medium)]" />
                  )}
              <div className="flex flex-col gap-px">
                {section.items.map((route) => {
                  const isActive = isPortalNavActive(
                    pathname,
                    route.href,
                    navHrefs,
                  );
                  return (
                    <Link
                      key={route.href}
                      href={route.href}
                      title={!isOpen ? route.name : undefined}
                      aria-current={isActive ? "page" : undefined}
                      className={`relative flex items-center gap-3 rounded-[var(--radius-sm)] text-sm transition-colors ${
                        isOpen ? "px-3 py-2" : "justify-center py-2.5"
                      } ${
                        isActive
                          ? "bg-[var(--bg-secondary)] font-semibold text-[var(--text-primary)] [--nav-icon:var(--accent)]"
                          : "text-[var(--text-muted)] [--nav-icon:var(--text-subtle)] hover:bg-[var(--bg-secondary)] hover:text-[var(--text-primary)] hover:[--nav-icon:var(--text-primary)]"
                      }`}
                    >
                      {isActive && (
                        <span
                          aria-hidden="true"
                          className="bg-accent absolute top-2 bottom-2 left-0 w-[2px] rounded-full"
                        />
                      )}
                      {route.icon}
                      {isOpen && <span className="truncate">{route.name}</span>}
                    </Link>
                  );
                })}
              </div>
            </div>
          ))}
        </nav>

        <div
          className={`border-t border-[var(--border-subtle)] py-4 ${isOpen ? "px-3" : "px-2"}`}
        >
          <div
            className={`flex items-center gap-3 ${isOpen ? "px-3 pb-3" : "justify-center pb-2"}`}
          >
            <img
              src={session?.user?.image || "/avatars/default.svg"}
              alt=""
              className={`${isOpen ? "h-8 w-8" : "h-7 w-7"} flex-shrink-0 rounded-full object-cover`}
            />
            {isOpen && (
              <div className="min-w-0">
                <p className="truncate text-sm font-semibold text-[var(--text-primary)]">
                  {session?.user?.name || "Guest"}
                </p>
                <p className="truncate text-xs text-[var(--text-subtle)]">
                  {session?.user?.email}
                </p>
              </div>
            )}
          </div>
          {!isOpen && (
            <Link
              href="/settings"
              title="Settings"
              aria-label="Settings"
              aria-current={settingsActive ? "page" : undefined}
              className={`flex items-center justify-center rounded-[var(--radius-sm)] py-2.5 transition-colors ${
                settingsActive
                  ? "bg-[var(--bg-secondary)] text-[var(--text-primary)]"
                  : "text-[var(--text-subtle)] hover:bg-[var(--bg-secondary)] hover:text-[var(--text-primary)]"
              }`}
            >
              <Settings className="h-4 w-4" strokeWidth={1.75} />
            </Link>
          )}
          {isOpen && (
            <div className="flex flex-col">
              <Link
                href="/settings"
                aria-current={settingsActive ? "page" : undefined}
                className={settingsClass}
              >
                <Settings className="h-4 w-4" strokeWidth={1.75} />
                Settings
              </Link>
              {mounted && !fixedTheme && (
                <button
                  type="button"
                  onClick={() => setTheme(theme === "dark" ? "light" : "dark")}
                  className={textButton}
                >
                  <ThemeIcon className="h-4 w-4" strokeWidth={1.75} />
                  {themeLabel}
                </button>
              )}
              <button
                type="button"
                onClick={() => signOut({ callbackUrl: "/login" })}
                className={textButton}
              >
                <LogOut className="h-4 w-4" strokeWidth={1.75} />
                Sign out
              </button>
            </div>
          )}
        </div>
      </div>
    </>
  );
}
