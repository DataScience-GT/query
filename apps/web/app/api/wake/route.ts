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

export async function GET() {
  const now = Date.now();
  let awake = true;
  if (now - wokenAt >= EVERY_MS) {
    // Set before the call, so visitors who arrive during it do not repeat it.
    wokenAt = now;
    awake = await wake();
    if (!awake) wokenAt = 0;
  }
  // The visitor never sees this answer, so a failure is not an error. It is not
  // kept either: the next visitor tries again.
  return new Response("ok", {
    headers: {
      "cache-control": awake
        ? `public, max-age=${EVERY_MS / 1000}`
        : "no-store",
    },
  });
}

async function wake() {
  const url = backendUrl();
  if (!url) return false;
  try {
    const { ok } = await fetch(`${url}/healthz/db`, {
      headers: await serviceHeaders(url),
      signal: AbortSignal.timeout(TIMEOUT_MS),
    });
    return ok;
  } catch {
    return false;
  }
}
