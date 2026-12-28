import type { DescService } from "@bufbuild/protobuf";
import { createClient } from "@connectrpc/connect";

import {
  backendUrl,
  createBackendTransport,
  RPC_PREFIX,
} from "@query/contract/backend";

/** A hung Go must not stall a page for the default five minutes. */
const PUBLIC_TIMEOUT_MS = 10_000;

/**
 * A client for a public page: it has no caller, so it reads no `headers()`.
 */
export const publicClient = <T extends DescService>(service: T) =>
  createClient(
    service,
    createBackendTransport({
      baseUrl: backendUrl(),
      prefix: RPC_PREFIX,
      timeoutMs: PUBLIC_TIMEOUT_MS,
    }),
  );

const FRESH_MS = 5 * 60_000;
const MAX_STALE_MS = 30 * 60_000;

const held = new Map<
  string,
  { value: unknown; at: number; refresh?: Promise<unknown> }
>();

const warn = (what: string, error: unknown) =>
  console.warn(
    `Failed to load ${what}: ${error instanceof Error ? error.message : String(error)}`,
  );

/**
 * The last good answer to a public read, held by this server instance, so a page
 * rendered per request seldom waits for Go. Up to 30 minutes old it is returned
 * at once and replaced in the background; older, the caller waits for Go. A
 * failed read keeps it. With nothing held a failure throws. `key` names the
 * read and its arguments.
 */
export async function lastGood<T>(
  key: string,
  read: () => Promise<T>,
): Promise<T> {
  const store = (value: T) => {
    held.set(key, { value, at: Date.now() });
    return value;
  };
  const entry = held.get(key);
  if (!entry) return store(await read());

  const age = Date.now() - entry.at;
  if (age < FRESH_MS) return entry.value as T;

  entry.refresh ??= read().then(store, (error: unknown) => {
    entry.refresh = undefined;
    warn(key, error);
    return entry.value;
  });
  return (age < MAX_STALE_MS ? entry.value : await entry.refresh) as T;
}

/**
 * What a public page does when Go does not answer and nothing is held. A running
 * server rethrows, so the visitor gets an error, never a page that says there is
 * nothing. In dev, which may have no Go, the page renders its empty state.
 */
export function unreachable<T>(error: unknown, what: string, empty: T): T {
  if (process.env.NODE_ENV === "production") throw error;
  warn(what, error);
  return empty;
}
