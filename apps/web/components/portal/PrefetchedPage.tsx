import { HydrateClient } from "@/components/rpc/HydrateClient";
import { hasSession } from "@/lib/rpc/server";

/**
 * Runs a page's first reads on the server and hands the results to the client
 * page's react-query cache, so its content ships with the HTML instead of after
 * hydration plus a fetch. The client page is unchanged: its `useQuery` calls
 * find the data already in the cache. `reads` calls `prefetch` for each read
 * (without `await`, so it streams when it settles) or `load` for one a later
 * read depends on. With no session cookie it renders the page as-is and the
 * page redirects or signs in as it always did.
 */
export async function PrefetchedPage({
  reads,
  children,
}: {
  reads: () => void | Promise<void>;
  children: React.ReactNode;
}) {
  if (!(await hasSession())) return children;
  // A reads function that throws costs the prefetch, not the page.
  await Promise.resolve()
    .then(reads)
    .catch(() => undefined);
  return <HydrateClient>{children}</HydrateClient>;
}
