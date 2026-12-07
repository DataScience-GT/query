"use client";

import type { DehydratedState } from "@tanstack/react-query";
import {
  addStaticKeyToTransport,
  TransportProvider,
} from "@connectrpc/connect-query";
import { createConnectTransport } from "@connectrpc/connect-web";
import { HydrationBoundary } from "@tanstack/react-query";
import superjson from "superjson";

import { PROXY_PATH, TRANSPORT_KEY } from "./shared";

// The browser never calls Go itself: its calls go to `/api/rpc`, which checks
// them and adds the session.
const transport = addStaticKeyToTransport(
  createConnectTransport({ baseUrl: PROXY_PATH }),
  TRANSPORT_KEY,
);

/** Gives the client components under it the Connect transport. */
export function RpcProvider({ children }: { children: React.ReactNode }) {
  return (
    <TransportProvider transport={transport}>{children}</TransportProvider>
  );
}

/**
 * Hydrates the queries `prefetch` started on the server. They were dehydrated with
 * superjson because a protobuf Timestamp holds a bigint. The option is this
 * boundary's own, so the tRPC state beside it is read as it always was.
 */
export function RpcHydrate({
  state,
  children,
}: {
  state: DehydratedState;
  children: React.ReactNode;
}) {
  return (
    <HydrationBoundary
      state={state}
      options={{ defaultOptions: { deserializeData: superjson.deserialize } }}
    >
      {children}
    </HydrationBoundary>
  );
}
