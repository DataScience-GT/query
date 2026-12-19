"use client";

import { textLink } from "@query/ui/classes";

/**
 * Back to the project list. A button, not a link: it steps back in history.
 * It looks like BackLink so every way back reads the same. Its own file so the
 * desk can show it while the project sheet's chunk is still loading, without
 * importing the sheet.
 */
export function BackButton({ onClose }: { onClose: () => void }) {
  return (
    <button type="button" onClick={onClose} className={`${textLink} min-h-11`}>
      <span aria-hidden="true">&larr;</span>
      Projects
    </button>
  );
}
