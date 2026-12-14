import type { DescService } from "@bufbuild/protobuf";
import { createClient } from "@connectrpc/connect";

import {
  backendUrl,
  createBackendTransport,
  RPC_PREFIX,
} from "@query/contract/backend";

/** A hung Go must not stall a regeneration for the default five minutes. */
const PUBLIC_TIMEOUT_MS = 10_000;

/**
 * A client for a page that is prerendered and revalidated, so it has no request
 * to take a caller from. Reading `headers()` here would make the page dynamic.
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

/**
 * What a public page does when Go does not answer. `next build` has no invoker
 * identity for Go, so there (and in dev) the page renders its empty state and
 * the first revalidation fills it. A running server rethrows instead: Next keeps
 * serving the last good page and tries again on the next request, where an
 * empty answer would be cached for the whole revalidate window.
 */
export function unreachable<T>(error: unknown, what: string, empty: T): T {
  if (
    process.env.NODE_ENV === "production" &&
    process.env.NEXT_PHASE !== "phase-production-build"
  ) {
    throw error;
  }
  // One line, not the stack: every public page hits this at each build.
  console.warn(
    `Failed to load ${what}: ${error instanceof Error ? error.message : String(error)}`,
  );
  return empty;
}
