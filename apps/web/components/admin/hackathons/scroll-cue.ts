import type { CSSProperties } from "react";

const SHADOW = "color-mix(in srgb, var(--text-primary) 22%, transparent)";

/**
 * A row that scrolls sideways on a phone, with a soft shadow on each edge that
 * still has more to scroll to. The two "local" layers are page-coloured covers
 * that ride with the content and hide the shadow once the row is scrolled to
 * that end, so the shadows show only where there is more.
 */
export const scrollCue: CSSProperties = {
  background: [
    "linear-gradient(to right, var(--bg-primary) 30%, transparent) left / 2.5rem 100% no-repeat local",
    "linear-gradient(to left, var(--bg-primary) 30%, transparent) right / 2.5rem 100% no-repeat local",
    `radial-gradient(farthest-side at 0 50%, ${SHADOW}, transparent) left / 0.75rem 100% no-repeat scroll`,
    `radial-gradient(farthest-side at 100% 50%, ${SHADOW}, transparent) right / 0.75rem 100% no-repeat scroll`,
  ].join(", "),
};

/**
 * Ref for the current tab in a scrolling row: brings it into view, so opening
 * a link to "#stats" does not leave the active tab off-screen. A module-level
 * function keeps its identity, so it runs when the active tab changes and not
 * on every render (which would undo the user's own scrolling).
 */
export const centerInRow = (el: HTMLElement | null) =>
  el?.scrollIntoView({ inline: "center", block: "nearest" });
