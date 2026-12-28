import { backendUrl, serviceHeaders } from "@query/contract/backend";

/**
 * Wakes the database for a visitor who has just arrived, so the sign-in or
 * registration page they open next does not wait for it. The home page and the
 * Hacklytics site ask for this; neither reads the database itself.
 *
 * Neon bills compute while awake and suspends after five idle minutes, so this
 * runs at most once every four: the CDN and the browser keep the answer that
 * long, and `wokenAt` covers a URL the CDN has not seen. /api/ping is the uptime
 * probe's and must never come here.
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
