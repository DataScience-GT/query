"use client";

import type { ReactNode, Ref } from "react";
import { useRef } from "react";
import Link from "next/link";
import { usePathname } from "next/navigation";
import { isPortalNavActive } from "@/lib/portal-nav";
import { ArrowRight, Menu, SlidersVertical, Trophy, Users } from "lucide-react";
import { useSession } from "next-auth/react";

import type { PortalShellSection } from "../portal-nav-sections";
import { ClubWave } from "../page/ClubWave";
import { SignOutButton, ThemeToggle } from "./AccountActions";
import { Brand } from "./Brand";

const MORE = "portal-more";

type Tab = { href: string; label: string; icon: ReactNode; current: boolean };

const sectionIcon = { className: "h-[22px] w-[22px]", strokeWidth: 1.8 };

// Home, then a tab per section, or two of its links when there is only one.
function tabsFor(
  sections: PortalShellSection[],
  isCurrent: (href: string) => boolean,
): Tab[] {
  const tab = (
    item: PortalShellSection["items"][number],
    label: string,
  ): Tab => ({
    href: item.href,
    label,
    icon: item.icon,
    current: isCurrent(item.href),
  });
  const home = sections
    .filter((s) => s.id === "home")
    .flatMap((s) => s.items.map((item) => tab(item, item.name)));
  const others = sections.filter((s) => s.id !== "home");

  if (others.length > 1) {
    return [
      ...home,
      ...others.flatMap((section) => {
        const first = section.items[0];
        // Admin lives under More.
        if (!first || section.id === "admin") return [];
        return {
          href: first.href,
          label: section.label,
          icon:
            section.id === "hackathon" ? (
              <Trophy {...sectionIcon} />
            ) : (
              <Users {...sectionIcon} />
            ),
          current: section.items.some((item) => isCurrent(item.href)),
        };
      }),
    ];
  }

  const items = others[0]?.items ?? [];
  return [
    ...home,
    ...[...items.filter((i) => i.tab), ...items.filter((i) => !i.tab)]
      .slice(0, 2)
      .map((item) => tab(item, item.tab ?? item.name)),
  ];
}

const tabClass = (current: boolean) =>
  `flex min-w-0 flex-1 basis-0 flex-col items-center justify-center gap-[3px] rounded-full text-[13px] leading-tight transition-colors ${
    current
      ? "bg-[var(--accent)] font-semibold text-[var(--text-on-accent)]"
      : "font-medium text-[var(--text-secondary)]"
  }`;

/** The floating bar: up to three links and More, which opens or closes the list. */
function TabRow({
  label,
  tabs,
  moreCurrent,
  moreAction,
  moreRef,
}: {
  label: string;
  tabs: Tab[];
  moreCurrent: boolean;
  moreAction: "toggle" | "hide";
  moreRef?: Ref<HTMLButtonElement>;
}) {
  return (
    <nav
      aria-label={label}
      className="fixed inset-x-3 bottom-[calc(14px+env(safe-area-inset-bottom))] z-40 flex h-[68px] rounded-full border border-[var(--nav-border)] bg-[var(--nav-bar)] p-[5px] lg:hidden print:hidden"
    >
      {tabs.map((t) => (
        <Link
          key={t.href}
          href={t.href}
          aria-current={t.current ? "page" : undefined}
          className={tabClass(t.current)}
        >
          {t.icon}
          <span className="max-w-full truncate px-1">{t.label}</span>
        </Link>
      ))}
      <button
        ref={moreRef}
        type="button"
        popoverTarget={MORE}
        popoverTargetAction={moreAction}
        aria-current={moreCurrent ? "true" : undefined}
        className={tabClass(moreCurrent)}
      >
        <Menu {...sectionIcon} />
        More
      </button>
    </nav>
  );
}

const row =
  "flex min-h-14 w-full items-center gap-4 text-lg font-medium text-[var(--text-primary)]";
const rowRule = "border-t border-[var(--border-subtle)] first:border-t-0";
const groupLabel =
  "mt-7 mb-1 text-[15px] font-medium text-[var(--text-subtle)]";

/** The phone's nav below `lg`: the tab bar, and the full list behind More. */
export function PortalTabBar({ sections }: { sections: PortalShellSection[] }) {
  const pathname = usePathname();
  const { data: session } = useSession();
  const moreButton = useRef<HTMLButtonElement>(null);
  const moreHeading = useRef<HTMLHeadingElement>(null);

  const hrefs = sections.flatMap((s) => s.items.map((item) => item.href));
  const isCurrent = (href: string) => isPortalNavActive(pathname, href, hrefs);
  const tabs = tabsFor(sections, isCurrent);
  // More is "you are here" for a page that no tab of its own covers.
  const moreCurrent =
    !tabs.some((t) => t.current) && [...hrefs, "/settings"].some(isCurrent);

  const link = (href: string, name: string, icon: ReactNode) => (
    <li key={href} className={rowRule}>
      <Link
        href={href}
        aria-current={isCurrent(href) ? "page" : undefined}
        className={row}
      >
        {icon}
        {name}
        <ArrowRight
          className="ml-auto h-[18px] w-[18px] shrink-0 text-[var(--accent)]"
          strokeWidth={1.8}
        />
      </Link>
    </li>
  );

  return (
    <>
      <TabRow
        label="Portal tabs"
        tabs={tabs}
        moreCurrent={moreCurrent}
        moreAction="toggle"
        moreRef={moreButton}
      />
      {/* The key closes it on any change of page, Back included. No display
          class here: it would show the popover while closed. */}
      <div
        key={pathname}
        id={MORE}
        popover="auto"
        role="dialog"
        aria-label="More"
        onToggle={(event) => {
          // The list covers the button that opened it, so focus moves in with
          // it, and back out when it closes.
          if (event.newState === "open") moreHeading.current?.focus();
          else moreButton.current?.focus();
        }}
        onClick={(event) => {
          if ((event.target as Element).closest("a")) {
            event.currentTarget.hidePopover();
          }
        }}
        className="inset-0 m-0 h-dvh max-h-none w-full max-w-none overflow-y-auto overscroll-contain border-0 bg-[var(--bg-primary)] p-0 text-[var(--text-primary)] lg:hidden"
      >
        <div className="relative isolate min-h-full pb-[var(--portal-tabbar)]">
          <ClubWave crop="more" />
          <div className="flex h-[var(--portal-header)] items-center px-5">
            <Brand />
          </div>
          <nav aria-label="All pages" className="px-5 pt-5">
            <h2
              ref={moreHeading}
              tabIndex={-1}
              className="text-5xl font-extrabold tracking-[-0.042em] outline-none"
            >
              More
            </h2>
            {sections
              .filter((s) => s.id !== "home")
              .map((section) => (
                <div key={section.id}>
                  <h3 className={groupLabel}>{section.label}</h3>
                  <ul>
                    {section.items.map((item) =>
                      link(item.href, item.name, item.icon),
                    )}
                  </ul>
                </div>
              ))}
            <h3 className={`truncate ${groupLabel}`}>
              {session?.user?.name || "Account"}
            </h3>
            <ul>
              {link(
                "/settings",
                "Settings",
                <SlidersVertical {...sectionIcon} />,
              )}
              <li className={rowRule}>
                <ThemeToggle className={row} />
              </li>
              <li className={rowRule}>
                <SignOutButton className={row} />
              </li>
            </ul>
          </nav>
        </div>
        <TabRow
          label="Portal tabs while More is open"
          tabs={tabs.map((t) => ({ ...t, current: false }))}
          moreCurrent
          moreAction="hide"
        />
      </div>
    </>
  );
}
