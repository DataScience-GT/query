import Link from "next/link";

import { textLink } from "@query/ui/classes";

/**
 * The one way back to a parent page: "← Label". The hit area is 44px tall so a
 * thumb finds it. Use it for a real parent (a list from its detail page), not
 * for pages the sidebar already shows.
 */
export function BackLink({ href, label }: { href: string; label: string }) {
  return (
    <Link href={href} className={`${textLink} min-h-11`}>
      <span aria-hidden="true">&larr;</span>
      {label}
    </Link>
  );
}
