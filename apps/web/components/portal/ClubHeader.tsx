import type { ReactNode } from "react";
import { ClubWave } from "@/components/portal/page/ClubWave";
import { PageHeader } from "@/components/portal/page/PageHeader";
import { SectionChips } from "@/components/portal/page/SectionChips";

const PAGES = [
  { href: "/club", label: "Club", crop: "club" },
  { href: "/club/bootcamp", label: "Bootcamp", crop: "bootcamp" },
  { href: "/initiatives", label: "Club projects", crop: "projects" },
  { href: "/subteams", label: "Subteams", crop: "subteams" },
] as const;

/** A heading that names a block on a club page: "Next event", "Open". */
export const blockTitle =
  "font-[family-name:var(--font-display)] text-[28px] font-bold leading-none tracking-[-0.045em] text-[var(--text-primary)] md:text-[40px]";

/** The heading inside a raised card. */
export const cardTitle =
  "font-[family-name:var(--font-display)] text-[28px] font-bold leading-none tracking-[-0.045em] text-[var(--text-primary)] md:text-[30px]";

/** A row of an open list: things still to apply to, two to a line from lg. */
export const openRow =
  "min-w-0 border-t border-[var(--border-subtle)] py-4 first:border-t-0 md:py-6 lg:only:col-span-2 lg:[&:nth-child(2)]:border-t-0";
export const openTitle =
  "text-xl leading-tight font-bold tracking-[-0.035em] break-words text-[var(--text-primary)] md:text-[26px]";

/**
 * The top of the four club pages: wave, title and the chips between them. Place
 * it first inside the page container.
 */
export function ClubHeader({
  current,
  actions,
}: {
  current: (typeof PAGES)[number]["href"];
  actions?: ReactNode;
}) {
  const here = PAGES.find((item) => item.href === current) ?? PAGES[0];

  return (
    <>
      <ClubWave crop={here.crop} />
      <PageHeader title={here.label} actions={actions} />
      <SectionChips
        label="Club pages"
        items={PAGES.map(({ href, label }) => ({
          href,
          label,
          current: href === current,
        }))}
      />
    </>
  );
}
