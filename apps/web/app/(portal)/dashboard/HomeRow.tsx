import type { ReactNode } from "react";
import Link from "next/link";
import { ArrowRight } from "lucide-react";

/**
 * One line of Home that opens something: what it is, its name and where it
 * stands. Columns from `md`, stacked on a phone.
 */
export function HomeRow({
  href,
  label,
  value,
  note,
}: {
  href: string;
  label: string;
  value: ReactNode;
  note?: ReactNode;
}) {
  return (
    <li className="border-t border-[var(--border-subtle)] first:border-t-0">
      <Link
        href={href}
        className="focus-visible:outline-accent grid min-h-[78px] grid-cols-[minmax(0,1fr)_20px] content-center items-center gap-x-5 py-3 focus-visible:outline-2 md:grid-cols-[118px_minmax(0,1fr)_auto_20px]"
      >
        <span className="col-start-1 text-[15px] text-[var(--text-subtle)] md:row-start-1">
          {label}
        </span>
        <span className="col-start-1 min-w-0 text-xl font-semibold tracking-[-0.025em] break-words text-[var(--text-primary)] md:col-start-2 md:row-start-1 md:text-[23px]">
          {value}
        </span>
        <span className="col-start-1 text-[15px] text-[var(--text-subtle)] md:col-start-3 md:row-start-1">
          {note}
        </span>
        <ArrowRight
          aria-hidden="true"
          strokeWidth={1.8}
          className="text-accent col-start-2 row-span-3 row-start-1 h-5 w-5 md:col-start-4 md:row-span-1"
        />
      </Link>
    </li>
  );
}
