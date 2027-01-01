import type { ReactNode } from "react";
import Link from "next/link";
import { ArrowRight } from "lucide-react";

import { PORTAL_INVITES } from "@/lib/public-nav";
import { PortalLink } from "./PortalLink";

// Apart from index.tsx because a test replaces that module with a stub.

interface LinkProps {
  href: string;
  children: ReactNode;
  className?: string;
}

/**
 * The public pages' type scale: size shows order. Desktop sizes start at
 * `nav:`, and a title never leaves one word alone on a line.
 */
export const TYPE = {
  hero: "text-[44px] leading-[1.05] font-bold tracking-[-0.03em] text-balance text-white nav:text-[72px]",
  page: "text-[36px] leading-[1.05] font-bold tracking-[-0.02em] text-balance text-white nav:text-[56px]",
  section:
    "text-[26px] leading-[1.15] font-bold tracking-[-0.02em] text-balance text-white nav:text-[36px]",
  closing:
    "text-[28px] leading-[1.1] font-bold tracking-[-0.02em] text-balance text-white nav:text-[40px]",
  /** Board leads and faculty. */
  person:
    "text-[22px] leading-tight font-semibold tracking-tight text-balance text-white nav:text-[26px]",
  /** Events, projects, years, and every other titled row. */
  row: "text-xl leading-tight font-semibold tracking-tight text-balance text-white nav:text-2xl",
  date: "text-[17px] font-semibold whitespace-nowrap text-white",
} as const;

/** next/link for paths, a new tab for other sites, a plain link for mailto. */
export function SiteLink({ href, children, className }: LinkProps) {
  if (href.startsWith("http")) {
    return (
      <a
        href={href}
        target="_blank"
        rel="noopener noreferrer"
        className={className}
      >
        {children}
      </a>
    );
  }
  if (href.startsWith("mailto:")) {
    return (
      <a href={href} className={className}>
        {children}
      </a>
    );
  }
  if (PORTAL_INVITES.includes(href)) {
    return (
      <PortalLink href={href} className={className}>
        {children}
      </PortalLink>
    );
  }
  return (
    <Link href={href} className={className}>
      {children}
    </Link>
  );
}

export function ButtonLink({ href, children }: Omit<LinkProps, "className">) {
  return (
    <SiteLink
      href={href}
      className="transition-ui bg-dsgt-teal inline-flex min-h-14! items-center justify-center rounded-full px-7 text-[17px] font-semibold text-[#050505] hover:bg-white active:scale-[0.97] max-sm:w-full"
    >
      {children}
    </SiteLink>
  );
}

export function TextLink({ href, children, className = "" }: LinkProps) {
  return (
    <SiteLink
      href={href}
      className={`group inline-flex min-h-11 items-center font-medium text-white transition-colors hover:text-[#79C7C5] ${className}`}
    >
      <span className="border-dsgt-teal inline-flex items-center gap-2.5 border-b pb-1">
        {children}
        <ArrowRight
          size={18}
          strokeWidth={1.5}
          aria-hidden
          className="shrink-0 transition-transform group-hover:translate-x-1.5"
        />
      </span>
    </SiteLink>
  );
}

/** A page section. `aside` sits to the right of the heading. */
export function Block({
  id,
  title,
  aside,
  children,
}: {
  id?: string;
  title?: ReactNode;
  aside?: ReactNode;
  children: ReactNode;
}) {
  return (
    <section
      aria-labelledby={title ? id : undefined}
      className="nav:px-12 nav:pt-[72px] mx-auto w-full max-w-7xl scroll-mt-24 px-5 pt-14 sm:px-8"
    >
      {title && (
        // The margin collapses with a larger one on the first child.
        <div className="nav:mb-8 mb-6 flex flex-wrap items-end justify-between gap-x-10 gap-y-4">
          <h2 id={id} className={`scroll-mt-24 ${TYPE.section}`}>
            {title}
          </h2>
          {typeof aside === "string" ? (
            <p className="max-w-[26rem] text-lg leading-normal text-neutral-300">
              {aside}
            </p>
          ) : (
            aside && <div>{aside}</div>
          )}
        </div>
      )}
      {children}
    </section>
  );
}

/** The closing call to action of a page. */
export function NextStep({
  title,
  children,
}: {
  title: ReactNode;
  children: ReactNode;
}) {
  return (
    <section className="nav:grid-cols-[minmax(0,1fr)_26rem] nav:gap-12 nav:px-12 nav:pt-[72px] mx-auto grid w-full max-w-7xl items-start gap-4 px-5 pt-14 sm:px-8">
      <h2 className={TYPE.closing}>{title}</h2>
      <div className="flex flex-wrap items-center gap-x-6 gap-y-3 text-lg leading-normal text-neutral-300 [&>p]:mb-2.5 [&>p]:w-full">
        {children}
      </div>
    </section>
  );
}
