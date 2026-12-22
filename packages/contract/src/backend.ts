import type { Interceptor, Transport } from "@connectrpc/connect";
import { Code, ConnectError } from "@connectrpc/connect";
import { createConnectTransport } from "@connectrpc/connect-web";

import {
  CLIENT_IP_HEADER,
  JUDGE_GUEST_HEADER,
  SESSION_HEADER,
} from "./headers";

// How a server (the Next server, Auth.js) calls the Go service. Never import this
// from a client component: it reads the environment and holds credentials.

// This package loads no Node types. BACKEND_URL is all it reads of the environment.
declare const process: { env: { BACKEND_URL?: string } };

/** Where Go mounts the services a browser may call. */
export const RPC_PREFIX = "/rpc";
/** Where Go mounts the services only a server may call. */
export const INTERNAL_PREFIX = "/internal";

const METADATA_IDENTITY =
  "http://metadata.google.internal/computeMetadata/v1/instance/service-accounts/default/identity";

/** An identity token is renewed this long before it expires. */
const RENEW_BEFORE_MS = 5 * 60 * 1000;

/**
 * Go's address (`BACKEND_URL`) without a trailing slash, or undefined when it is
 * unset or not an http(s) address. Only the environment names it: no request can.
 */
export function backendUrl(): string | undefined {
  const raw = process.env.BACKEND_URL?.trim();
  if (!raw) return undefined;
  try {
    if (!/^https?:$/.test(new URL(raw).protocol)) return undefined;
  } catch {
    return undefined;
  }
  return raw.replace(/\/+$/, "");
}

const unavailable = () =>
  new ConnectError("Backend unavailable.", Code.Unavailable);

/** The `exp` of a JWT in milliseconds, or 0 when the token does not say. */
function expiryOf(jwt: string): number {
  try {
    const payload = jwt.split(".")[1] ?? "";
    const claims: { exp?: unknown } = JSON.parse(
      atob(payload.replace(/-/g, "+").replace(/_/g, "/")),
    );
    return typeof claims.exp === "number" ? claims.exp * 1000 : 0;
  } catch {
    return 0;
  }
}

const tokens = new Map<string, { value: string; renewAt: number }>();
const fetching = new Map<string, Promise<string>>();

async function fetchIdentityToken(audience: string): Promise<string> {
  const response = await fetch(
    `${METADATA_IDENTITY}?audience=${encodeURIComponent(audience)}`,
    {
      headers: { "Metadata-Flavor": "Google" },
      signal: AbortSignal.timeout(5000),
    },
  ).catch(() => null);
  if (!response?.ok) throw unavailable();
  const value = (await response.text()).trim();
  tokens.set(audience, { value, renewAt: expiryOf(value) - RENEW_BEFORE_MS });
  return value;
}

/**
 * An identity token for `audience` from the Google metadata server, reused until
 * five minutes before it expires. Calls that arrive while one is being fetched
 * wait for it.
 */
function identityToken(audience: string): Promise<string> {
  const held = tokens.get(audience);
  if (held && held.renewAt > Date.now()) return Promise.resolve(held.value);
  let pending = fetching.get(audience);
  if (!pending) {
    pending = fetchIdentityToken(audience).finally(() =>
      fetching.delete(audience),
    );
    fetching.set(audience, pending);
  }
  return pending;
}

/**
 * What Cloud Run needs to let a call in: an identity token in
 * `X-Serverless-Authorization`, so a forwarded `Authorization` header (cron,
 * metrics) reaches Go untouched. Cloud Run removes that header before Go sees
 * it, so the same token also rides in `X-Query-Caller-Token` for Go's caller
 * gate, which checks its signature itself. A local `http://` address has no
 * Cloud Run in front of it and gets none.
 */
export async function serviceHeaders(
  baseUrl: string,
): Promise<Record<string, string>> {
  const url = new URL(baseUrl);
  if (url.protocol !== "https:") return {};
  const bearer = `Bearer ${await identityToken(url.origin)}`;
  return {
    "x-serverless-authorization": bearer,
    "x-query-caller-token": bearer,
  };
}

/** Who is calling, as the Next server knows it. Each part is left out when unknown. */
export type Caller = {
  /** The Auth.js session token. */
  session?: string;
  /** The judging guest cookie's value. */
  judgeGuest?: string;
  /** The address `ClientIpResolver` picked from X-Forwarded-For. */
  clientIp?: string;
};

/** The identity headers Go reads. Go trusts them, so only the Next server sets them. */
export function callerHeaders({
  session,
  judgeGuest,
  clientIp,
}: Caller): Record<string, string> {
  return {
    ...(session ? { [SESSION_HEADER]: session } : {}),
    ...(judgeGuest ? { [JUDGE_GUEST_HEADER]: judgeGuest } : {}),
    ...(clientIp ? { [CLIENT_IP_HEADER]: clientIp } : {}),
  };
}

export type BackendTransportOptions = {
  /** `backendUrl()`. With none, every call fails with Unavailable before anything is sent. */
  baseUrl: string | undefined;
  /** `RPC_PREFIX` or `INTERNAL_PREFIX`. */
  prefix: string;
  /** Read for each call, so a transport built before a request exists still acts for it. */
  caller?: () => Caller | Promise<Caller>;
  /** How long a call waits before DeadlineExceeded. */
  timeoutMs?: number;
};

/**
 * A Connect transport to Go. Each call carries the caller's identity headers and
 * the service token. These credentials ride on every request, so a redirect is an
 * error here and is never followed to another address.
 */
export function createBackendTransport({
  baseUrl,
  prefix,
  caller,
  timeoutMs,
}: BackendTransportOptions): Transport {
  const sign: Interceptor = (next) => async (req) => {
    if (!baseUrl)
      throw new ConnectError("Backend is not configured.", Code.Unavailable);
    const headers = {
      ...(await serviceHeaders(baseUrl)),
      ...callerHeaders((await caller?.()) ?? {}),
    };
    for (const [name, value] of Object.entries(headers))
      req.header.set(name, value);
    return next(req);
  };
  return createConnectTransport({
    baseUrl: (baseUrl ?? "") + prefix,
    defaultTimeoutMs: timeoutMs,
    fetch: (input, init) => fetch(input, { ...init, redirect: "error" }),
    interceptors: [sign],
  });
}
