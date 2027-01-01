"use client";

import { useEffect } from "react";

import { PORTAL_INVITES } from "@/lib/public-nav";

// Hover, keyboard focus and press.
const INTENT = ["pointerover", "focusin", "pointerdown", "touchstart"];
// Sign in, join and apply.
const LINKS = [
  'a[href^="/login?"]',
  ...["/login", ...PORTAL_INVITES].map((href) => `a[href="${href}"]`),
].join();

// The server only wakes the database this often, so don't ask any sooner.
const EVERY_MS = 4 * 60_000;

// Outside the component so moving between pages doesn't reset it.
let sentAt = 0;

// Lets the next hover try again.
const forget = () => {
  sentAt = 0;
};

function wake({ target }: Event) {
  if (Date.now() - sentAt < EVERY_MS) return;
  if (!(target instanceof Element) || !target.closest(LINKS)) return;
  sentAt = Date.now();
  fetch("/api/wake", { priority: "low" }).then((res) => {
    // The route says no-store when it couldn't reach the database.
    if (!res.ok || res.headers.get("cache-control") === "no-store") forget();
  }, forget);
}

/** Wakes the database once someone looks like they're about to head inside. */
export default function WakeBackend() {
  useEffect(() => {
    for (const type of INTENT) {
      document.addEventListener(type, wake, { passive: true });
    }
    return () => {
      for (const type of INTENT) document.removeEventListener(type, wake);
    };
  }, []);
  return null;
}
