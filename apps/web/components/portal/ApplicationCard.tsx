"use client";

import type { ReactNode } from "react";
import { useState } from "react";
import { RaisedCard } from "@/components/portal/page/RaisedCard";

import { itemTitle, pillQuiet } from "@query/ui/classes";

const pillDanger =
  "inline-flex min-h-12 items-center justify-center rounded-full border border-[var(--danger)]/40 px-[22px] text-base font-semibold text-[var(--danger)] transition-colors hover:bg-[var(--danger-glow)] disabled:opacity-50";

/**
 * One thing the viewer applied to: its name, where the application stands, and
 * the way out of it, asked twice.
 */
export function ApplicationCard({
  title,
  status,
  leave,
  error,
  children,
}: {
  title: string;
  status: ReactNode;
  /** Absent when there is nothing to take back. */
  leave?: {
    label: "Leave" | "Withdraw";
    question: string;
    pending: boolean;
    run: () => void;
  };
  error?: string;
  children?: ReactNode;
}) {
  const [confirm, setConfirm] = useState(false);

  return (
    <RaisedCard className="md:!py-5">
      <div className="flex flex-col gap-3 md:flex-row md:items-start md:justify-between md:gap-6">
        <div className="min-w-0">
          <h2 className={`${itemTitle} break-words`}>{title}</h2>
          {children}
        </div>
        <div className="flex shrink-0 items-center justify-between gap-5">
          {status}
          {leave && !confirm && (
            <button
              type="button"
              onClick={() => setConfirm(true)}
              className={pillQuiet}
            >
              {leave.label}
            </button>
          )}
        </div>
      </div>

      {leave && confirm && (
        <div className="mt-3 flex flex-wrap items-center gap-3">
          <p className="text-[15px] text-[var(--text-primary)]">
            {leave.question}
          </p>
          <button
            type="button"
            disabled={leave.pending}
            onClick={() => {
              leave.run();
              setConfirm(false);
            }}
            className={pillDanger}
          >
            {leave.label}
          </button>
          <button
            type="button"
            onClick={() => setConfirm(false)}
            className={pillQuiet}
          >
            Cancel
          </button>
        </div>
      )}

      {error && (
        <p role="alert" className="mt-3 text-sm text-[var(--danger)]">
          {error}
        </p>
      )}
    </RaisedCard>
  );
}
