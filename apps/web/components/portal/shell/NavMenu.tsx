"use client";

import type { ReactNode } from "react";
import { useRef } from "react";
import { ChevronDown } from "lucide-react";

/**
 * A dropdown on the browser's own popover: it opens on click or Enter, closes
 * on Escape, an outside click or a followed link, and hands focus back.
 */
export function NavMenu({
  id,
  label,
  current = false,
  end = false,
  triggerClassName,
  children,
}: {
  id: string;
  label: ReactNode;
  /** The page being shown is inside this menu. */
  current?: boolean;
  /** Line the menu up with the button's right edge. */
  end?: boolean;
  triggerClassName: string;
  children: ReactNode;
}) {
  const button = useRef<HTMLButtonElement>(null);
  return (
    <>
      <button
        ref={button}
        type="button"
        popoverTarget={id}
        aria-current={current ? "true" : undefined}
        className={triggerClassName}
      >
        {label}
        <ChevronDown className="h-4 w-4 shrink-0" strokeWidth={1.8} />
      </button>
      <div
        id={id}
        popover="auto"
        onBeforeToggle={(event) => {
          if (event.newState === "open" && button.current) {
            place(event.currentTarget, button.current, end);
          }
        }}
        onClick={(event) => {
          if ((event.target as Element).closest("a")) {
            event.currentTarget.hidePopover();
          }
        }}
        className="absolute inset-auto m-0 min-w-56 rounded-[18px] border border-[var(--nav-border)] bg-[var(--bg-raised)] p-1.5 text-[var(--text-secondary)] shadow-[var(--shadow-xl)]"
      >
        {children}
      </div>
    </>
  );
}

/** A row in a menu. */
export const menuItem = (current: boolean) =>
  `flex min-h-11 w-full items-center gap-3 rounded-[14px] px-3.5 text-[15px] font-medium transition-colors hover:bg-[var(--nav-hover)] hover:text-[var(--text-primary)] ${
    current ? "bg-[var(--nav-hover)] text-[var(--text-primary)]" : ""
  }`;

// A popover sits above the page, so it is placed against the document: under
// its button, and scrolling with it.
function place(panel: HTMLElement, button: HTMLElement, end: boolean) {
  const rect = button.getBoundingClientRect();
  panel.style.top = `${rect.bottom + window.scrollY + 8}px`;
  if (end) {
    panel.style.right = `${document.documentElement.clientWidth - rect.right}px`;
  } else {
    panel.style.left = `${rect.left + window.scrollX}px`;
  }
}
