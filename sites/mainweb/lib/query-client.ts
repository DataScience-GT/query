import {
  defaultShouldDehydrateQuery,
  QueryClient,
} from "@tanstack/react-query";
import superjson from "superjson";

export function createAppQueryClient() {
  return new QueryClient({
    defaultOptions: {
      queries: {
        staleTime: 5 * 60 * 1000,
        gcTime: 30 * 60 * 1000,
        refetchOnWindowFocus: false,
        retry: 1,
        networkMode: "offlineFirst",
      },
    },
  });
}

/**
 * The QueryClient of a server render. What it holds reaches the browser through
 * RSC props as `RpcHydrate` reads them: dehydrated with superjson, because a
 * protobuf Timestamp holds a bigint, and with the queries still pending, which
 * stream to the browser when they settle.
 */
export function createServerQueryClient() {
  return new QueryClient({
    defaultOptions: {
      queries: {
        // A query a page prefetches and also loads is read once.
        staleTime: 5 * 60 * 1000,
      },
      dehydrate: {
        serializeData: superjson.serialize,
        shouldDehydrateQuery: (query) =>
          defaultShouldDehydrateQuery(query) ||
          query.state.status === "pending",
      },
    },
  });
}

export const portalContextQueryOptions = {
  staleTime: 30 * 60 * 1000,
  gcTime: 60 * 60 * 1000,
  refetchOnWindowFocus: false,
} as const;
