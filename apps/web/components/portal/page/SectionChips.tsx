"use client";

import Link from "next/link";

/** A chip is a link to a sibling page, or a button that switches this one. */
export type SectionChip = { label: string; current?: boolean } & (
  | { href: string; onClick?: never }
  | { onClick: () => void; href?: never }
);

/** A chip's look, for a row that needs its own roles, such as tabs. */
export const chipClass = (current?: boolean) =>
  `inline-flex min-h-11 shrink-0 items-center whitespace-nowrap rounded-full px-4 text-[15px] transition-colors md:px-5 md:text-base ${
    current
      ? "bg-[var(--text-primary)] font-semibold text-[var(--bg-primary)]"
      : "bg-[var(--bg-chip)] font-medium text-[var(--text-secondary)] hover:bg-[var(--bg-chip-hover)] hover:text-[var(--text-primary)]"
  }`;

// Scrolls the phone's row, never the page, so the current chip is in sight. A
// stable function, so React calls it only when another chip becomes current.
function showCurrent(node: HTMLElement | null) {
  const row = node?.parentElement;
  if (node && row) {
    row.scrollLeft =
      node.offsetLeft - (row.clientWidth - node.offsetWidth) / 2;
  }
}

/**
 * The row of section chips under a page title. It scrolls sideways on a phone,
 * bleeding to the screen edges, so place it directly in the page container.
 * `label` names the row for a screen reader.
 */
export function SectionChips({
  label,
  items,
  className = "",
}: {
  label: string;
  items: SectionChip[];
  className?: string;
}) {
  return (
    <nav
      aria-label={label}
      className={`relative -mx-5 mb-8 flex gap-2 overflow-x-auto px-5 py-1 [scrollbar-width:none] sm:-mx-8 sm:px-8 md:mx-0 md:mb-14 md:flex-wrap md:px-0 ${className}`}
    >
      {items.map((item) => {
        const ref = item.current ? showCurrent : undefined;
        return item.href !== undefined ? (
          <Link
            key={item.label}
            ref={ref}
            href={item.href}
            aria-current={item.current ? "page" : undefined}
            className={chipClass(item.current)}
          >
            {item.label}
          </Link>
        ) : (
          <button
            key={item.label}
            ref={ref}
            type="button"
            onClick={item.onClick}
            aria-current={item.current ? "true" : undefined}
            className={chipClass(item.current)}
          >
            {item.label}
          </button>
        );
      })}
    </nav>
  );
}
