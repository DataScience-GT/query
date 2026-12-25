import { HydrateClient } from "@/components/rpc/HydrateClient";
import { getQueryClient, hasSession } from "@/lib/rpc/server";

/** The longest a page is held back for its reads. */
const READ_WAIT_MS = 3_000;

/**
 * Runs a page's first reads on the server and hands the results to the client
 * page's react-query cache, so its content ships with the HTML instead of after
 * hydration plus a fetch. The client page is unchanged: its `useQuery` calls
 * find the data already in the cache. `reads` calls `prefetch` for each read,
 * without `await` so they run side by side, or `load` for one a later read
 * depends on; the page is sent once all of them have settled, or after
 * `READ_WAIT_MS`, leaving a read still out for the browser to ask. With no
 * session cookie it renders the page as-is and the page redirects or signs in as
 * it always did.
 */
export async function PrefetchedPage({
  reads,
  children,
}: {
  reads: () => void | Promise<void>;
  children: React.ReactNode;
}) {
  if (!(await hasSession())) return children;
  let timer: ReturnType<typeof setTimeout> | undefined;
  const cap = new Promise<void>((resolve) => {
    timer = setTimeout(resolve, READ_WAIT_MS);
  });
  await Promise.race([settle(reads), cap]);
  clearTimeout(timer);
  return <HydrateClient>{children}</HydrateClient>;
}

/** Runs the reads and waits for every one they started. A failure is not one. */
async function settle(reads: () => void | Promise<void>) {
  // A reads function that throws costs the prefetch, not the page.
  await Promise.resolve()
    .then(reads)
    .catch(() => undefined);
  // Not streamed: a page draws its loading state while a read is pending, so
  // one that lands before hydration gives the browser a different first render
  // from the server's. A failed read is left for the browser to ask again.
  await Promise.allSettled(
    getQueryClient()
      .getQueryCache()
      .getAll()
      .map((query) => query.promise),
  );
}
