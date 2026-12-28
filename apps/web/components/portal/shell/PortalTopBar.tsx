"use client";

import Link from "next/link";
import { usePathname } from "next/navigation";
import { isPortalNavActive } from "@/lib/portal-nav";
import { SlidersVertical } from "lucide-react";
import { useSession } from "next-auth/react";

import type { PortalShellSection } from "../portal-nav-sections";
import { SignOutButton, ThemeToggle } from "./AccountActions";
import { Brand } from "./Brand";
import { menuItem, NavMenu } from "./NavMenu";

const pill = (current: boolean) =>
  `flex min-h-11 items-center gap-1.5 whitespace-nowrap rounded-full px-3 transition-colors xl:px-5 ${
    current
      ? "bg-[var(--accent)] font-semibold text-[var(--text-on-accent)]"
      : "font-medium text-[var(--text-secondary)] hover:bg-[var(--nav-hover)] hover:text-[var(--text-primary)]"
  }`;

const bar =
  "mx-auto flex h-[var(--portal-header)] w-full max-w-7xl items-center px-5 sm:px-8 md:px-12 lg:grid lg:grid-cols-[1fr_auto_1fr] lg:gap-4 lg:pt-7";

/** The bar before the visitor's menu is known: the logo, in its place. */
export function PortalTopBarLoading() {
  return (
    <header className="portal-header relative z-10 print:hidden">
      <div className={bar}>
        <Brand />
      </div>
    </header>
  );
}

/**
 * The top of every portal page. From `lg` it carries the nav as a pill and the
 * account menu; below that it is the logo alone and `PortalTabBar` has both.
 * One section puts its links straight in the pill, more get a menu each.
 */
export function PortalTopBar({ sections }: { sections: PortalShellSection[] }) {
  const pathname = usePathname();
  const { data: session } = useSession();

  const hrefs = sections.flatMap((s) => s.items.map((item) => item.href));
  const isCurrent = (href: string) => isPortalNavActive(pathname, href, hrefs);
  const home = sections.filter((s) => s.id === "home");
  const others = sections.filter((s) => s.id !== "home");
  const direct = others.length === 1 ? [...home, ...others] : home;
  const menus = others.length > 1 ? others : [];
  const settingsCurrent = isPortalNavActive(pathname, "/settings", hrefs);

  return (
    <header className="portal-header relative z-10 print:hidden">
      <div className={bar}>
        <Brand />
        <nav
          aria-label="Portal"
          className="hidden gap-0.5 rounded-full border border-[var(--nav-border)] bg-[var(--nav-bg)] p-[5px] lg:flex"
        >
          {direct
            .flatMap((section) => section.items)
            .map((item) => (
              <Link
                key={item.href}
                href={item.href}
                aria-current={isCurrent(item.href) ? "page" : undefined}
                className={pill(isCurrent(item.href))}
              >
                {item.name}
              </Link>
            ))}
          {menus.map((section) => {
            const current = section.items.some((item) => isCurrent(item.href));
            return (
              <NavMenu
                key={section.id}
                id={`portal-menu-${section.id}`}
                label={section.label}
                current={current}
                triggerClassName={pill(current)}
              >
                {section.items.map((item) => (
                  <Link
                    key={item.href}
                    href={item.href}
                    aria-current={isCurrent(item.href) ? "page" : undefined}
                    className={menuItem(isCurrent(item.href))}
                  >
                    {item.name}
                  </Link>
                ))}
              </NavMenu>
            );
          })}
        </nav>
        <div className="hidden min-w-0 justify-self-end lg:block">
          <NavMenu
            id="portal-account"
            end
            triggerClassName="flex min-h-11 items-center gap-1.5 rounded-full pl-3 font-medium text-[var(--text-primary)]"
            label={
              <span className="max-w-[14ch] truncate xl:max-w-[24ch]">
                {session?.user?.name || "Account"}
              </span>
            }
          >
            <div className="flex items-center gap-3 px-3.5 pt-2 pb-3">
              <img
                src={session?.user?.image || "/avatars/default.svg"}
                alt=""
                className="h-9 w-9 shrink-0 rounded-full object-cover"
              />
              <p className="min-w-0 truncate text-[13px] text-[var(--text-subtle)]">
                {session?.user?.email}
              </p>
            </div>
            <Link
              href="/settings"
              aria-current={settingsCurrent ? "page" : undefined}
              className={menuItem(settingsCurrent)}
            >
              <SlidersVertical
                className="h-[22px] w-[22px] shrink-0"
                strokeWidth={1.8}
              />
              Settings
            </Link>
            <ThemeToggle className={menuItem(false)} />
            <SignOutButton className={menuItem(false)} />
          </NavMenu>
        </div>
      </div>
    </header>
  );
}
