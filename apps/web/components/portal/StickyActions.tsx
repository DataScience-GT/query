import type { ReactNode } from "react";

/**
 * The action row at the end of a long form. On a phone it sticks to the bottom
 * of the screen, above the tab bar, with the page's own background behind it, so Save is always one
 * thumb press away however far the person has scrolled; from `md` up it is an
 * ordinary row in the flow. It reaches the page edges by cancelling the page's
 * side padding, and sits last inside the form so it stops at the form's end.
 */
export function StickyActions({
  children,
  className = "",
}: {
  children: ReactNode;
  className?: string;
}) {
  return (
    <div
      className={`sticky bottom-[var(--portal-tabbar,0px)] z-10 -mx-5 flex flex-wrap items-center gap-3 border-t border-[var(--border-subtle)] bg-[var(--bg-primary)] px-5 py-3 sm:-mx-8 sm:px-8 md:static md:mx-0 md:border-t-0 md:bg-transparent md:p-0 ${className}`}
    >
      {children}
    </div>
  );
}
