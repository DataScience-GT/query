"use client";

import { useId } from "react";
import { QrCode } from "lucide-react";

import { btnPrimary } from "@query/ui/classes";

// A blocked button is not a dimmed teal one: the portal dims every :disabled
// to half, which left a teal slab that still read as enabled. This one is
// neutral, so teal always means "press me".
const blocked =
  "inline-flex min-h-11 w-full cursor-not-allowed items-center justify-center gap-2 rounded-[var(--radius-sm)] border border-[var(--border-subtle)] bg-[var(--bg-secondary)] px-5 py-4 text-sm font-semibold text-[var(--text-muted)]";

/**
 * The one big button on a check-in desk: open the camera. With a
 * `blockedReason` it looks switched off and says why in the line beneath it, in
 * words for the person at the door. It stays focusable and uses `aria-disabled`
 * so a screen reader reads the reason with it.
 */
export function ScanButton({
  label,
  onClick,
  blockedReason,
}: {
  label: string;
  onClick: () => void;
  /** Why nothing can be scanned yet. Absent when the button works. */
  blockedReason?: string | null;
}) {
  const reasonId = useId();

  if (blockedReason) {
    return (
      <div className="mt-4">
        <button
          type="button"
          aria-disabled="true"
          aria-describedby={reasonId}
          className={blocked}
        >
          <QrCode className="h-4 w-4" strokeWidth={1.75} aria-hidden="true" />
          <span>{label}</span>
        </button>
        <p
          id={reasonId}
          className="mt-3 text-[15px] leading-snug text-[var(--text-secondary)]"
        >
          {blockedReason}
        </p>
      </div>
    );
  }

  return (
    <button
      type="button"
      onClick={onClick}
      className={`mt-4 min-h-11 w-full py-4 ${btnPrimary}`}
    >
      <QrCode className="h-4 w-4" strokeWidth={1.75} aria-hidden="true" />
      <span>{label}</span>
    </button>
  );
}
