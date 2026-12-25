import type { ReactNode } from "react";
import Link from "next/link";
import { ArrowRight } from "lucide-react";

// Apart from index.tsx because a test replaces that module with a stub.

interface LinkProps {
  href: string;
  children: ReactNode;
  className?: string;
}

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
      className="nav:px-12 nav:pt-28 mx-auto w-full max-w-7xl scroll-mt-24 px-5 pt-[88px] sm:px-8"
    >
      {title && (
        // The margin collapses with a larger one on the first child.
        <div className="mb-10 flex flex-wrap items-end justify-between gap-x-14 gap-y-4">
          <h2
            id={id}
            className="scroll-mt-24 text-[clamp(3.125rem,4.4vw,3.5rem)] leading-none font-bold tracking-[-0.03em] text-balance text-white [font-kerning:none]"
          >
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
    <section className="nav:grid-cols-[minmax(0,1fr)_26rem] nav:gap-16 nav:px-12 nav:pt-32 mx-auto grid w-full max-w-7xl items-end gap-6 px-5 pt-[88px] sm:px-8">
      <h2 className="text-[clamp(3.5rem,7.5vw,6rem)] leading-[0.88] font-black tracking-[-0.04em] text-balance text-white [font-kerning:none]">
        {title}
      </h2>
      <div className="flex flex-wrap items-center gap-x-6 gap-y-3 text-lg leading-normal text-neutral-300 [&>p]:mb-2.5 [&>p]:w-full">
        {children}
      </div>
    </section>
  );
}
