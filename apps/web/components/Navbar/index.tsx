"use client";

import type { ComponentProps } from "react";
import { useEffect, useRef, useState } from "react";
import Image from "next/image";
import Link from "next/link";
import { usePathname } from "next/navigation";
import WakeBackend from "@/components/WakeBackend";
import { PORTAL_PAGE, PUBLIC_PAGES } from "@/lib/public-nav";

import logo from "../../assets/images/dsgt/apple-touch-icon.png";

// The full menu replaces the menu button from this width.
const WIDTH_THRESHOLD = 1000;

// These pages read the database, so we only fetch them ahead once someone
// actually reaches for the link.
const ON_INTENT = ["/", "/bootcamp", "/projects", "/events"];

function NavLink({
  href,
  ...props
}: Omit<ComponentProps<typeof Link>, "href" | "prefetch"> & { href: string }) {
  const [reached, setReached] = useState(false);
  // Pointer enter covers touch too.
  const reach = ON_INTENT.includes(href) ? () => setReached(true) : undefined;
  return (
    <Link
      {...props}
      href={href}
      prefetch={reached || undefined}
      onPointerEnter={reach}
      onFocus={reach}
    />
  );
}

export default function Navbar() {
  const [menuOpen, setMenuOpen] = useState(false);
  const toggle = useRef<HTMLButtonElement>(null);
  const pathname = usePathname();

  useEffect(() => {
    const handleResize = () => {
      if (window.innerWidth >= WIDTH_THRESHOLD) setMenuOpen(false);
    };
    window.addEventListener("resize", handleResize);
    return () => window.removeEventListener("resize", handleResize);
  }, []);

  useEffect(() => {
    if (!menuOpen) return;
    // Keeps the page still behind the open menu.
    document.body.style.overflow = "hidden";
    const handleKey = (event: KeyboardEvent) => {
      if (event.key !== "Escape") return;
      setMenuOpen(false);
      toggle.current?.focus();
    };
    window.addEventListener("keydown", handleKey);
    return () => {
      document.body.style.overflow = "";
      window.removeEventListener("keydown", handleKey);
    };
  }, [menuOpen]);

  const isCurrent = (to: string) =>
    pathname === to || pathname.startsWith(`${to}/`);
  const close = () => setMenuOpen(false);

  return (
    <>
      <WakeBackend />
      <header className="nav:h-[92px] sticky top-0 z-40 h-[68px] bg-linear-to-b from-[#050505] from-40% to-transparent">
        <div className="nav:px-12 mx-auto flex h-full max-w-7xl items-center justify-between px-5 sm:px-8">
          <NavLink
            href="/"
            className="flex min-h-11 shrink-0 items-center gap-2.5 text-[21px] font-bold tracking-[-0.04em] text-white"
            onClick={close}
          >
            <Image
              unoptimized
              src={logo}
              alt="DS@GT logo"
              width={36}
              height={36}
              className="nav:h-9 h-[34px] w-auto"
            />
            DS@GT
          </NavLink>

          <nav
            aria-label="Main"
            className="nav:flex hidden gap-0.5 rounded-full border border-[#ADE1E5]/15 bg-[#0A2C2D]/60 p-[5px]"
          >
            {PUBLIC_PAGES.map(({ name, to }) => (
              <NavLink
                key={name}
                href={to}
                aria-current={isCurrent(to) ? "page" : undefined}
                className={`inline-flex min-h-10 items-center rounded-full px-2.5 text-[15px] whitespace-nowrap transition-colors min-[75rem]:px-[15px] ${
                  isCurrent(to)
                    ? "bg-white text-[#050505]"
                    : "text-neutral-300 hover:bg-[#00A8A8]/25 hover:text-white"
                }`}
              >
                {name}
              </NavLink>
            ))}
          </nav>

          <div className="nav:gap-5 flex shrink-0 items-center gap-2">
            <Link
              href="/login"
              className="nav:inline-flex hidden min-h-11 items-center text-[15px] font-medium text-white transition-colors hover:text-[#79C7C5]"
            >
              Portal
            </Link>
            <Link
              href="/login"
              className="bg-dsgt-teal nav:px-5 inline-flex h-11 items-center rounded-full px-[18px] text-[15px] font-semibold whitespace-nowrap text-[#050505] transition-colors hover:bg-white"
              onClick={close}
            >
              Join<span className="max-nav:hidden">&nbsp;DS@GT</span>
            </Link>
            <button
              ref={toggle}
              type="button"
              className="nav:hidden -mr-2 grid size-11 place-items-center text-white"
              onClick={() => setMenuOpen(!menuOpen)}
              aria-label="Menu"
              aria-expanded={menuOpen}
              aria-controls="site-menu"
            >
              <svg
                aria-hidden="true"
                width="26"
                height="26"
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                strokeWidth="1.8"
                strokeLinecap="round"
              >
                <path
                  d={menuOpen ? "M6 6l12 12M18 6L6 18" : "M3 8h18M3 16h18"}
                />
              </svg>
            </button>
          </div>
        </div>
      </header>

      <div
        id="site-menu"
        inert={!menuOpen}
        className={`nav:hidden fixed inset-0 z-30 overflow-y-auto bg-[#050505] px-5 pt-32 pb-10 transition-opacity duration-300 sm:px-8 ${
          menuOpen ? "opacity-100" : "pointer-events-none opacity-0"
        }`}
      >
        <nav aria-label="Menu" className="flex flex-col">
          {[...PUBLIC_PAGES, PORTAL_PAGE].map(({ name, to }) => (
            <NavLink
              key={name}
              href={to}
              aria-current={isCurrent(to) ? "page" : undefined}
              onClick={close}
              className={`flex min-h-14 items-center border-b border-[#ADE1E5]/15 text-[32px] font-black tracking-[-0.02em] [font-kerning:none] ${
                isCurrent(to) ? "text-dsgt-teal" : "text-white"
              }`}
            >
              {name}
            </NavLink>
          ))}
        </nav>
      </div>
    </>
  );
}
