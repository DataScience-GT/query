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

const FRESH_MS = 60 * 60_000;

type Answer = { value: unknown; at: number; refresh?: Promise<unknown> };

// On globalThis because pages and route handlers can each get their own copy of
// this file, and a staff edit in one has to reach the other.
const shared = globalThis as typeof globalThis & {
  publicAnswers?: { held: Map<string, Answer>; edits: number };
};
const answers = (shared.publicAnswers ??= { held: new Map(), edits: 0 });

const warn = (what: string, error: unknown) =>
  console.warn(
    `Failed to load ${what}: ${error instanceof Error ? error.message : String(error)}`,
  );

/**
 * Call this after a staff edit. The next visit waits for fresh data, and still
 * gets the old answer if Go is down.
 */
export function expirePublicAnswers() {
  answers.edits++;
  for (const [key, { value }] of answers.held) {
    answers.held.set(key, { value, at: 0 });
  }
}

/**
 * Remembers the last good answer to a public read on this server, so most page
 * views never wake the database. Once it's older than `freshMs` the old answer
 * still goes out right away while a new one loads. At twice that the visitor
 * waits. If Go fails we keep what we had. `key` names the read and its
 * arguments.
 */
export async function lastGood<T>(
  key: string,
  read: () => Promise<T>,
  freshMs = FRESH_MS,
): Promise<T> {
  const edits = answers.edits;
  const keep = (value: T) => {
    // If someone edited while we were reading, this may be the old data.
    if (edits === answers.edits) {
      answers.held.set(key, { value, at: Date.now() });
    }
    return value;
  };
  const entry = answers.held.get(key);
  if (!entry) return keep(await read());

  const age = Date.now() - entry.at;
  if (age < freshMs) return entry.value as T;

  entry.refresh ??= read().then(keep, (error: unknown) => {
    entry.refresh = undefined;
    warn(key, error);
    return entry.value;
  });
  return (age < 2 * freshMs ? entry.value : await entry.refresh) as T;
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
