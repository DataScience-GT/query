import Link from "next/link";

const DESTINATIONS = [
  { href: "/", label: "Home", note: "What DS@GT is and what we build" },
  { href: "/events", label: "Events", note: "Meetings, workshops and talks" },
  { href: "/bootcamp", label: "Bootcamp", note: "The weekly data science course" },
  { href: "/projects", label: "Projects", note: "Club projects you can join" },
  { href: "/status", label: "Status", note: "Whether the site is up right now" },
  { href: "/dashboard", label: "Portal", note: "Sign in as a member or judge" },
];

/** Where to go from a 404 or a crash: one card per public destination. */
export function ErrorLinks() {
  return (
    <nav aria-label="Pages on this site">
      <ul className="grid gap-3 sm:grid-cols-2 nav:grid-cols-3">
        {DESTINATIONS.map(({ href, label, note }) => (
          <li key={href}>
            <Link
              href={href}
              // The portal asks who's signed in even on a prefetch.
              prefetch={href === "/dashboard" ? false : undefined}
              className="group flex h-full flex-col gap-1 rounded-[22px] border border-[#ADE1E5]/15 p-6 transition-colors hover:bg-[#0C2A2B]"
            >
              <span className="group-hover:text-dsgt-teal text-xl font-semibold tracking-tight text-white transition-colors">
                {label} <span aria-hidden="true">&rarr;</span>
              </span>
              <span className="text-[15px] text-neutral-400">{note}</span>
            </Link>
          </li>
        ))}
      </ul>
    </nav>
  );
}
