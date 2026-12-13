import type {
  DescMessage,
  DescMethodUnary,
  MessageInitShape,
} from "@bufbuild/protobuf";
import { cache } from "react";
import { headers } from "next/headers";
import { createServerQueryClient } from "@/lib/query-client";
import {
  addStaticKeyToTransport,
  createQueryOptions,
} from "@connectrpc/connect-query";

import {
  backendUrl,
  createBackendTransport,
  RPC_PREFIX,
} from "@query/contract/backend";

import { callerOf } from "./forward";
import { CALL_TIMEOUT_MS, TRANSPORT_KEY } from "./shared";

/** One QueryClient for the whole server render of a request. */
export const getQueryClient = cache(createServerQueryClient);

/**
 * Calls Go as the request's visitor. The request's cookies are read when a call is
 * made, not here: the transport is built before anything has asked for them, so a
 * prefetch can start in the page's own tick and its query still be dehydrated.
 */
const getTransport = cache(() =>
  addStaticKeyToTransport(
    createBackendTransport({
      baseUrl: backendUrl(),
      prefix: RPC_PREFIX,
      timeoutMs: CALL_TIMEOUT_MS,
      caller: async () => callerOf(await headers()),
    }),
    TRANSPORT_KEY,
  ),
);

/** Whether the request carries an Auth.js session cookie. */
export async function hasSession() {
  return callerOf(await headers()).session !== undefined;
}

/**
 * Starts a query for a client component to find, as `useQuery` would build it,
 * and puts it in the QueryClient `HydrateClient` dehydrates. Call it without
 * `await`: the query then streams to the browser when it settles. A failure is
 * swallowed here, and the browser asks again through `/api/rpc`.
 */
export function prefetch<I extends DescMessage, O extends DescMessage>(
  method: DescMethodUnary<I, O>,
  input?: MessageInitShape<I>,
) {
  return getQueryClient().prefetchQuery(
    createQueryOptions(method, input, { transport: getTransport() }),
  );
}

/**
 * The query's answer for a page that reads it itself and also renders a client
 * `useQuery` on the same call, so one request fills both. It rejects on failure,
 * which `prefetch` does not.
 */
export function load<I extends DescMessage, O extends DescMessage>(
  method: DescMethodUnary<I, O>,
  input?: MessageInitShape<I>,
) {
  return getQueryClient().fetchQuery(
    createQueryOptions(method, input, { transport: getTransport() }),
  );
}
