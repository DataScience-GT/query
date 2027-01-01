import { backendUrl, serviceHeaders } from "@query/contract/backend";

/**
 * Wakes the database when someone reaches for a sign-in, Join or Apply link, so
 * the next page doesn't wait on it. Just reading the site never calls this.
 *
 * Neon bills for time awake and naps after five quiet minutes, so we only do it
 * every four. The CDN and browser hang on to the answer that long, and `wokenAt`
 * covers whoever gets past them. Never point /api/ping here.
 */
export const dynamic = "force-dynamic";

const EVERY_MS = 4 * 60_000;
const TIMEOUT_MS = 5_000;

let wokenAt = 0;
let waking: Promise<boolean> | undefined;

export async function GET() {
  let left = wokenAt + EVERY_MS - Date.now();
  if (left <= 0) {
    // Visitors who arrive during a wake share it.
    waking ??= wake().finally(() => {
      waking = undefined;
    });
    if (await waking) {
      wokenAt = Date.now();
      left = EVERY_MS;
    }
  }
  // Kept only until the next wake is due, or later visitors would be handed
  // this answer after the database had gone back to sleep. The visitor never
  // sees it, so a failure is not an error, only not kept.
  return new Response("ok", {
    headers: {
      "cache-control":
        left > 0 ? `public, max-age=${Math.ceil(left / 1000)}` : "no-store",
    },
  });
}

async function wake() {
  const url = backendUrl();
  if (!url) return false;
  try {
    const { ok } = await fetch(`${url}/healthz/db`, {
      headers: await serviceHeaders(url),
      // The headers carry the service token, so it goes to Go and nowhere else.
      redirect: "error",
      signal: AbortSignal.timeout(TIMEOUT_MS),
    });
    return ok;
  } catch {
    return false;
  }
}
