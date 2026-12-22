import type { Caller } from "@query/contract/backend";
import {
  backendUrl,
  callerHeaders,
  serviceHeaders,
} from "@query/contract/backend";
import {
  IDENTITY_HEADER_PREFIX,
  JUDGE_GUEST_COOKIE,
  PLAIN_SESSION_COOKIE,
  SECURE_SESSION_COOKIE,
} from "@query/contract/headers";
import { siteOrigin } from "@query/core/server";

import { resolveClientIp } from "./client-ip";
import { CALL_TIMEOUT_MS } from "./shared";

/**
 * The most a request body may hold. The largest method input is an uploaded text
 * file of 12 MiB, which base64 and JSON grow by a third, so Go reads more than
 * this and refuses what it does not accept.
 */
export const MAX_BODY_BYTES = 13 << 20;

/** The value of the first cookie called `name`, decoded; undefined when it is missing or not valid. */
function readCookie(cookie: string | null, name: string): string | undefined {
  for (const part of cookie?.split(";") ?? []) {
    const split = part.indexOf("=");
    if (split === -1 || part.slice(0, split).trim() !== name) continue;
    try {
      return decodeURIComponent(part.slice(split + 1).trim()) || undefined;
    } catch {
      return undefined;
    }
  }
  return undefined;
}

/**
 * Who a request is from: its Auth.js session, its judging guest cookie and its
 * client address. Anything else the browser sent stays here.
 */
export function callerOf(headers: Headers): Caller {
  const cookie = headers.get("cookie");
  // Auth.js reads one name, picked by the site's scheme. Taking the other would
  // let a cookie set from a sibling http host stand in for the session.
  const secure = siteOrigin().startsWith("https:");
  return {
    session: readCookie(
      cookie,
      secure ? SECURE_SESSION_COOKIE : PLAIN_SESSION_COOKIE,
    ),
    judgeGuest: readCookie(cookie, JUDGE_GUEST_COOKIE),
    clientIp: resolveClientIp(headers.get("x-forwarded-for")),
  };
}

/**
 * Whether the request names an origin that is neither the site's own nor the
 * request's. A browser sends Origin with every cross-site POST, and a cookie that
 * rides on one must not act for the site. The request's own origin is accepted
 * too, so local dev and previews on a host other than the configured one keep
 * working: a cross-site attacker cannot make a browser send our host as Origin.
 */
export function isForeignOrigin(req: Request): boolean {
  const origin = req.headers.get("origin");
  if (!origin || origin === siteOrigin()) return false;
  try {
    return origin !== new URL(req.url).origin;
  } catch {
    return true;
  }
}

/** A Connect error, which is what the browser's transport knows how to read. */
export function refuse(
  status: number,
  code: string,
  message: string,
): Response {
  return Response.json(
    { code, message },
    { status, headers: { "cache-control": "no-store" } },
  );
}

const unavailable = () => refuse(503, "unavailable", "Backend unavailable.");

/** The body, or undefined when it holds more than `max` bytes. */
async function readCapped(
  req: Request,
  max: number,
): Promise<Blob | undefined> {
  if (Number(req.headers.get("content-length")) > max) {
    return undefined;
  }
  // A chunked body declares no length, so count what arrives.
  const chunks: Uint8Array[] = [];
  let size = 0;
  const reader = req.body?.getReader();
  try {
    for (;;) {
      const next = await reader?.read();
      if (!next || next.done) break;
      size += next.value.byteLength;
      if (size > max) return undefined;
      chunks.push(next.value);
    }
  } finally {
    await reader?.cancel().catch(() => undefined);
  }
  return new Blob(chunks as BlobPart[]);
}

/** What Go sends back that the browser gets. Go's other headers stay here. */
const RESPONSE_HEADERS = [
  "content-type",
  "content-disposition",
  "cache-control",
  // What a public cross-origin form needs of Go's answer: its CORS headers, and
  // when to try again.
  "access-control-allow-origin",
  "access-control-allow-methods",
  "access-control-allow-headers",
  "access-control-max-age",
  "vary",
  "retry-after",
];

type ForwardOptions = {
  /**
   * The request headers Go gets, by lowercase name. The browser's other headers
   * stay here, so it cannot set an `x-query-*` identity header of its own.
   */
  headers?: readonly string[];
  /** The most body bytes Go gets. Defaults to `MAX_BODY_BYTES`. */
  maxBodyBytes?: number;
  /**
   * A request that declares a body over this many bytes, or none, and carries no
   * session (or judging guest) cookie is refused before its body is read. Go still makes
   * the real check. Anonymous requests under it are not touched.
   */
  requireSessionAbove?: number;
};

/**
 * Sends the request to Go at `path` and answers with what Go answers. The method,
 * the query string and the raw body go as they came. The identity headers are
 * built here from the request's cookies, and the address is `BACKEND_URL`, which
 * only the environment sets.
 */
export async function forward(
  req: Request,
  path: string,
  {
    headers = ["content-type"],
    maxBodyBytes = MAX_BODY_BYTES,
    requireSessionAbove,
  }: ForwardOptions = {},
): Promise<Response> {
  const baseUrl = backendUrl();
  if (!baseUrl) return unavailable();

  try {
    const hasBody = req.method !== "GET" && req.method !== "HEAD";
    if (req.body !== null && requireSessionAbove !== undefined) {
      const { session, judgeGuest } = callerOf(req.headers);
      // Cookie presence only: sessions are in the database, so Go is the real check.
      // A body with no declared length (chunked, or HTTP/2 without one) counts as
      // over the line only where every body needs a sign-in; elsewhere the read cap
      // still bounds it.
      const length = req.headers.get("content-length");
      const over =
        length === null
          ? requireSessionAbove === 0
          : !(Number(length) <= requireSessionAbove);
      if (!session && !judgeGuest && over) {
        return refuse(401, "unauthenticated", "Sign in to upload.");
      }
    }
    const body = hasBody ? await readCapped(req, maxBodyBytes) : null;
    if (body === undefined) {
      return refuse(413, "resource_exhausted", "Request too large.");
    }

    // The service and identity headers go last, so nothing the browser sent
    // overrides them.
    const send = new Headers();
    for (const name of headers) {
      const value = req.headers.get(name);
      if (value !== null && !name.startsWith(IDENTITY_HEADER_PREFIX)) {
        send.set(name, value);
      }
    }
    const credentials = {
      ...(await serviceHeaders(baseUrl)),
      ...callerHeaders(callerOf(req.headers)),
    };
    for (const [name, value] of Object.entries(credentials)) {
      send.set(name, value);
    }

    const upstream = await fetch(baseUrl + path + new URL(req.url).search, {
      method: req.method,
      headers: send,
      body,
      // The credentials ride on this request: never follow it to another address.
      redirect: "error",
      cache: "no-store",
      signal: AbortSignal.any([
        req.signal,
        AbortSignal.timeout(CALL_TIMEOUT_MS),
      ]),
    });

    // Cloud Run answers a call its IAM refuses with a Google error page, which is
    // not Go's and not for the browser.
    if (
      (upstream.status === 401 || upstream.status === 403) &&
      (upstream.headers.get("content-type") ?? "").startsWith("text/html")
    ) {
      await upstream.body?.cancel();
      return unavailable();
    }

    const out = new Headers({ "cache-control": "no-store" });
    for (const name of RESPONSE_HEADERS) {
      const value = upstream.headers.get(name);
      if (value !== null) out.set(name, value);
    }
    return new Response(upstream.body, {
      status: upstream.status,
      headers: out,
    });
  } catch (error) {
    // The visitor left before the answer came: nobody to tell, nothing broken.
    // Compared by reason, so a failure of ours in the same moment is still logged.
    if (req.signal.aborted && error === req.signal.reason) return unavailable();
    // Only the name of the failure is logged: the message can hold the address.
    console.error(
      JSON.stringify({
        level: "error",
        event: "rpc.proxy",
        error: error instanceof Error ? error.name : "unknown",
      }),
    );
    return error instanceof Error && error.name === "TimeoutError"
      ? refuse(504, "deadline_exceeded", "Backend timed out.")
      : unavailable();
  }
}
