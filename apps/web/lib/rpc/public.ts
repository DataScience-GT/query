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

const held = new Map<
  string,
  { value: unknown; at: number; refreshing: boolean }
>();

const warn = (what: string, error: unknown) =>
  console.warn(
    `Failed to load ${what}: ${error instanceof Error ? error.message : String(error)}`,
  );

/**
 * The last good answer to a public read, held by this server instance, so a page
 * rendered per request seldom waits for Go. An old answer is returned at once
 * and replaced in the background; a failed read keeps it. With nothing held the
 * caller waits, and a failure throws. `key` names the read and its arguments.
 */
export async function lastGood<T>(
  key: string,
  read: () => Promise<T>,
): Promise<T> {
  const entry = held.get(key);
  const store = (value: T) => {
    held.set(key, { value, at: Date.now(), refreshing: false });
    return value;
  };
  if (!entry) return store(await read());

  if (!entry.refreshing && Date.now() - entry.at >= FRESH_MS) {
    entry.refreshing = true;
    void read().then(store, (error: unknown) => {
      entry.refreshing = false;
      warn(key, error);
    });
  }
  return entry.value as T;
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
