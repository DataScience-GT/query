import type { ReactNode } from "react";

import {
  adminTitle,
  kicker as kickerClass,
  pageDek,
  pageTitle,
} from "@query/ui/classes";

import { BackLink } from "./BackLink";

export type PageHeaderProps = {
  /** The page name: the same words as the nav item and the metadata title. */
  title: string;
  /** One short line above the title: a date, a place, a live status. */
  kicker?: ReactNode;
  /** One or two sentences under the title. Inline content only. */
  dek?: ReactNode;
  /** Buttons and links for the page. At most one is the filled primary. */
  actions?: ReactNode;
  /** The parent page, when the top bar does not already show where you are. */
  back?: { href: string; label: string };
  /** `member` pages use `page` and the big title; `admin` pages `adminPage` and `adminTitle`. */
  variant?: "member" | "admin";
};

/**
 * The top of a portal page: optional back link, kicker, the h1, a dek, and an
 * actions row that sits beside the title on wide screens and under it on a
 * phone. Place it first inside the page container. The h1 is the page's name,
 * not a sentence: live status belongs in `kicker` or `dek`.
 */
export function PageHeader({
  title,
  kicker,
  dek,
  actions,
  back,
  variant = "member",
}: PageHeaderProps) {
  return (
    <header className="mb-8 md:mb-10">
      {back && (
        <div className="-mt-2 mb-2">
          <BackLink href={back.href} label={back.label} />
        </div>
      )}
      <div className="flex flex-col gap-5 sm:flex-row sm:items-end sm:justify-between sm:gap-8">
        <div className="min-w-0">
          {kicker && <p className={`${kickerClass} mb-3`}>{kicker}</p>}
          <h1
            className={
              variant === "admin" ? adminTitle : `portal-title ${pageTitle}`
            }
          >
            {title}
          </h1>
          {dek && <p className={pageDek}>{dek}</p>}
        </div>
        {actions && (
          <div className="flex shrink-0 flex-wrap items-center gap-3">
            {actions}
          </div>
        )}
      </div>
    </header>
  );
}
