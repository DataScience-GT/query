import { RpcHydrate } from "@/lib/rpc/client";
import { getQueryClient } from "@/lib/rpc/server";
import { dehydrate } from "@tanstack/react-query";

/**
 * Hands the queries a page prefetched to the browser, so the client components
 * under it find their data already there. Render it after the page has called
 * `prefetch`: a query that has not settled streams to the browser when it does.
 */
export function HydrateClient({ children }: { children: React.ReactNode }) {
  return (
    <RpcHydrate state={dehydrate(getQueryClient())}>{children}</RpcHydrate>
  );
}
