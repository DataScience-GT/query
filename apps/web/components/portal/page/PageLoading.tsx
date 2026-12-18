import { adminPage, page } from "@query/ui/classes";
import { Skeleton } from "@query/ui/Skeleton";

/**
 * What a route shows while its segment loads: a title bar and three blocks, in
 * the same container as the page so nothing jumps when it arrives. Every
 * `loading.tsx` is `return <PageLoading />` (`variant="admin"` for admin pages).
 */
export function PageLoading({
  variant = "member",
}: {
  variant?: "member" | "admin";
}) {
  return (
    <div
      className={variant === "admin" ? adminPage : page}
      role="status"
      aria-label="Loading"
    >
      <Skeleton className="h-10 w-2/3 max-w-md rounded-[var(--radius-sm)]" />
      <div className="mt-10 space-y-4">
        <Skeleton className="h-20 w-full rounded-[var(--radius-md)]" />
        <Skeleton className="h-20 w-full rounded-[var(--radius-md)]" />
        <Skeleton className="h-20 w-full rounded-[var(--radius-md)]" />
      </div>
    </div>
  );
}
