"use client";

import type { ReactNode, ToggleEvent } from "react";
import { useRef } from "react";
import { MoreHorizontal } from "lucide-react";

/** A button small enough for a table row, 44px tall on a phone. */
export const rowButton =
  "inline-flex min-h-11 items-center justify-center gap-1.5 whitespace-nowrap rounded-[var(--radius-sm)] border border-[var(--border-medium)] px-3 text-[13px] font-semibold text-[var(--text-primary)] transition-colors hover:border-[var(--border-hover)] hover:bg-[var(--bg-secondary)] disabled:cursor-not-allowed disabled:opacity-50 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent md:min-h-9";

const GAP = 4;

/**
 * The "More" menu on a table row. It uses the browser's popover API, which
 * draws in the top layer, so a table's horizontal scroll does not clip it, and
 * Escape and a click outside close it. Place it under the button when it opens,
 * or above when there is no room below.
 */
export function RowMenu({
  id,
  label,
  children,
}: {
  /** Unique on the page: the button finds its menu by it. */
  id: string;
  /** Names the button for a screen reader, e.g. "More actions for Ada". */
  label: string;
  children: ReactNode;
}) {
  const button = useRef<HTMLButtonElement>(null);

  const place = (event: ToggleEvent<HTMLDivElement>) => {
    if (event.newState !== "open" || !button.current) return;
    const menu = event.currentTarget;
    const anchor = button.current.getBoundingClientRect();
    const room = window.innerHeight - anchor.bottom;
    menu.style.inset = "auto";
    menu.style.margin = "0";
    menu.style.right = `${document.documentElement.clientWidth - anchor.right}px`;
    if (room < menu.offsetHeight + GAP && anchor.top > room) {
      menu.style.top = "auto";
      menu.style.bottom = `${window.innerHeight - anchor.top + GAP}px`;
    } else {
      menu.style.bottom = "auto";
      menu.style.top = `${anchor.bottom + GAP}px`;
    }
  };

  return (
    <>
      <button
        ref={button}
        type="button"
        popoverTarget={id}
        aria-label={label}
        aria-haspopup="menu"
        className={rowButton}
      >
        More
        <MoreHorizontal size={16} strokeWidth={1.75} aria-hidden="true" />
      </button>
      {/* No display class here: the browser hides a closed popover with
          display:none, and a class that sets display would show it. */}
      <div
        id={id}
        popover="auto"
        role="menu"
        onToggle={place}
        className="min-w-56 rounded-[var(--radius-md)] border border-[var(--border-medium)] bg-[var(--bg-elevated)] p-1 text-left text-[var(--text-primary)] shadow-lg"
      >
        <div className="flex flex-col">{children}</div>
      </div>
    </>
  );
}

/** One entry in a RowMenu. It closes the menu, then runs `onSelect`. */
export function MenuItem({
  onSelect,
  disabled,
  title,
  danger,
  children,
}: {
  onSelect: () => void;
  disabled?: boolean;
  title?: string;
  danger?: boolean;
  children: ReactNode;
}) {
  return (
    <button
      type="button"
      role="menuitem"
      disabled={disabled}
      title={title}
      onClick={(event) => {
        event.currentTarget.closest<HTMLElement>("[popover]")?.hidePopover?.();
        onSelect();
      }}
      className={`focus-visible:outline-accent flex min-h-11 w-full items-center rounded-[var(--radius-sm)] px-3 text-left text-[14px] transition-colors hover:bg-[var(--bg-secondary)] focus-visible:outline-2 disabled:cursor-not-allowed disabled:opacity-50 md:min-h-9 ${
        danger ? "text-[var(--danger)]" : "text-[var(--text-primary)]"
      }`}
    >
      {children}
    </button>
  );
}
