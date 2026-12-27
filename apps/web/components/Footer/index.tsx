import { SiteLink } from "@/components/PublicPage/parts";
import { PORTAL_PAGE, PUBLIC_PAGES } from "@/lib/public-nav";

import { CONTACT_EMAIL, SOCIAL_LINKS } from "@query/core";

const NETWORK = [
  ["GitHub", SOCIAL_LINKS.github],
  ["LinkedIn", SOCIAL_LINKS.linkedin],
  ["Instagram", SOCIAL_LINKS.instagram],
  ["Email", `mailto:${CONTACT_EMAIL}`],
] as const;

// `!` beats the touch rule in globals.css that lets links in lists shrink.
const LINK =
  "inline-flex min-h-11! min-w-11 items-center underline-offset-4 hover:underline";

/** `wave={false}` is for a page whose last section already ends in one. */
export default function Footer({ wave = true }: { wave?: boolean }) {
  return (
    <footer
      id="contact"
      className="relative bg-[#050505] font-sans text-[15px] font-medium text-neutral-300 sm:text-neutral-400"
    >
      {wave && (
        <svg
          aria-hidden="true"
          viewBox="0 0 1280 150"
          preserveAspectRatio="none"
          className="nav:mt-20 nav:h-[150px] mt-14 block h-[72px] w-full sm:h-[110px]"
        >
          <path
            fill="#00A8A8"
            d="M0 66C90 80 240 86 400 72S700 24 880 24S1150 40 1280 56V86C1150 72 1040 60 900 60S620 82 480 92S150 98 0 76Z"
          />
        </svg>
      )}
      <div className="nav:px-12 mx-auto flex max-w-7xl flex-col gap-5 px-5 pt-11 pb-9 sm:flex-row-reverse sm:flex-wrap sm:items-center sm:justify-between sm:px-8 sm:pt-6">
        <nav aria-label="Footer">
          <ul className="grid grid-cols-2 sm:flex sm:gap-x-6">
            {/* The nav already lists these on wider screens. */}
            {[...PUBLIC_PAGES, PORTAL_PAGE].map(({ name, to }) => (
              <li key={name} className="sm:hidden">
                <SiteLink href={to} className={LINK}>
                  {name}
                </SiteLink>
              </li>
            ))}
            {NETWORK.map(([name, href]) => (
              <li key={name}>
                <SiteLink href={href} className={LINK}>
                  {name}
                </SiteLink>
              </li>
            ))}
          </ul>
        </nav>
        <p className="text-sm font-normal text-neutral-400 sm:text-[15px] sm:font-medium">
          {/* oxlint-disable-next-line react/purity */}©{" "}
          {new Date().getFullYear()} Data Science at Georgia Tech ·{" "}
          <SiteLink href="/privacy" className={LINK}>
            Privacy
          </SiteLink>
        </p>
      </div>
    </footer>
  );
}
