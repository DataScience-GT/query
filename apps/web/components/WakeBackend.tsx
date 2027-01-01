"use client";

import { useEffect } from "react";

// Hover, keyboard focus and press.
const INTENT = ["pointerover", "focusin", "pointerdown", "touchstart"];
const SIGN_IN = 'a[href="/login"], a[href^="/login?"]';

// Outside the component so moving between pages doesn't reset it.
let woken = false;

function wake({ target }: Event) {
  if (woken || !(target instanceof Element) || !target.closest(SIGN_IN)) return;
  woken = true;
  fetch("/api/wake", { priority: "low" }).catch(() => undefined);
}

/** Wakes the database once someone looks like they're about to sign in. */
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
