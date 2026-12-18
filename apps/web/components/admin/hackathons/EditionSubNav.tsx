import { chip } from "@query/ui/classes";

import type { VIEWS } from "./edition-tabs";

type Views = (typeof VIEWS)[keyof typeof VIEWS];

/**
 * The views inside one edition tab (Check-in, People, Points and store), as a
 * row of chips under the tab strip. Each is a link to the view's hash, so the
 * view survives a reload and a pasted link. 44px tall on a phone.
 */
export function EditionSubNav({
  label,
  views,
  current,
}: {
  label: string;
  views: Views;
  current: string | null;
}) {
  return (
    <nav aria-label={label} className="mb-8 flex flex-wrap gap-2">
      {views.map((view) => (
        <a
          key={view.hash}
          href={`#${view.hash}`}
          aria-current={current === view.hash ? "page" : undefined}
          className={`focus-visible:outline-accent inline-flex min-h-11 items-center focus-visible:outline-2 focus-visible:outline-offset-2 md:min-h-9 ${chip(current === view.hash)}`}
        >
          {view.label}
        </a>
      ))}
    </nav>
  );
}
