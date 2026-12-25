import type { ReactNode } from "react";

import { object } from "@query/ui/classes";

/** A quiet text action for a panel's header row: "Show all", "View calendar". */
export const panelAction =
  "inline-flex min-h-11 items-center text-[13px] font-semibold text-[var(--text-muted)] transition-colors hover:text-[var(--text-primary)] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent";

/**
 * A portal page section: a hairline-bordered panel with a header row (the
 * title on the left, an optional action on the right) and a body under a
 * hairline. `id` is the anchor (`/club#checkin`) and the heading's id.
 */
export function Panel({
  id,
  title,
  action,
  children,
  className = "",
}: {
  id?: string;
  title: string;
  action?: ReactNode;
  children: ReactNode;
  className?: string;
}) {
  return (
    <section
      id={id}
      aria-labelledby={id ? `${id}-title` : undefined}
      className={`${object} scroll-mt-6 ${className}`}
    >
      <div className="portal-panel-head flex min-h-12 items-center justify-between gap-4 border-b border-[var(--border-subtle)] px-5">
        <h2
          id={id ? `${id}-title` : undefined}
          className="min-w-0 text-sm font-semibold text-[var(--text-primary)]"
        >
          {title}
        </h2>
        {action && <div className="flex shrink-0 items-center">{action}</div>}
      </div>
      <div className="p-5">{children}</div>
    </section>
  );
}
