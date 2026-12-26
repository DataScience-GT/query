import { RpcHydrate } from "@/lib/rpc/client";
import { getQueryClient } from "@/lib/rpc/server";
import { dehydrate } from "@tanstack/react-query";

/**
 * Hands the queries a page prefetched to the browser, so the client components
 * under it find their data already there. Only settled queries go: render it
 * after the reads it should carry have landed.
 */
export function HydrateClient({ children }: { children: React.ReactNode }) {
  return (
    <RpcHydrate state={dehydrate(getQueryClient())}>{children}</RpcHydrate>
  );
}
