import { SITE_ORIGIN } from "@query/core";

// Wakes the portal's database while the visitor reads, so Apply opens on one
// that is already up. The answer is not read (apps/web/app/api/wake/route.ts).
fetch(`${SITE_ORIGIN}/api/wake`, {
  mode: "no-cors",
  credentials: "omit",
  priority: "low",
}).catch(() => undefined);
