import { SITE_ORIGIN } from "@query/core";

// Wakes the portal's database once someone reaches for a link to it, like Apply,
// so the page they land on isn't waiting. Just reading doesn't wake anything.
const INTENT = ["pointerover", "focusin", "pointerdown", "touchstart"];
// The portal only wakes it this often, so don't ask any sooner.
const EVERY_MS = 4 * 60_000;

let sentAt = 0;

function wake({ target }: Event) {
  if (Date.now() - sentAt < EVERY_MS) return;
  if (!(target instanceof Element)) return;
  if (target.closest("a")?.origin !== SITE_ORIGIN) return;
  sentAt = Date.now();
  // We can't read the answer from here (apps/web/app/api/wake/route.ts), so only
  // a request that never got through is tried again.
  fetch(`${SITE_ORIGIN}/api/wake`, {
    mode: "no-cors",
    credentials: "omit",
    priority: "low",
  }).catch(() => {
    sentAt = 0;
  });
}

for (const type of INTENT) {
  document.addEventListener(type, wake, { passive: true });
}
