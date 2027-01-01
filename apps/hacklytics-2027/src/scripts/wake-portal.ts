import { SITE_ORIGIN } from "@query/core";

// Wakes the portal's database once someone reaches for a link to it, like Apply,
// so the page they land on isn't waiting. Just reading doesn't wake anything.
const INTENT = ["pointerover", "focusin", "pointerdown", "touchstart"];

function wake({ target }: Event) {
  if (!(target instanceof Element)) return;
  if (target.closest("a")?.origin !== SITE_ORIGIN) return;
  for (const type of INTENT) document.removeEventListener(type, wake);
  // The answer is never read (apps/web/app/api/wake/route.ts).
  fetch(`${SITE_ORIGIN}/api/wake`, {
    mode: "no-cors",
    credentials: "omit",
    priority: "low",
  }).catch(() => undefined);
}

for (const type of INTENT) {
  document.addEventListener(type, wake, { passive: true });
}
