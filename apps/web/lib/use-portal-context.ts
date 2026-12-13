"use client";

import { useRouter } from "next/navigation";
import { useSession } from "next-auth/react";
import { portalContextQueryOptions } from "@/lib/query-client";
import { useQuery, createConnectQueryKey } from "@connectrpc/connect-query";
import { UserService } from "@query/contract/gen/query/v1/user_pb";
import { useQueryClient } from "@tanstack/react-query";

export function usePortalContext() {
  const { data: session, status } = useSession();

  return useQuery(UserService.method.getPortalContext, undefined, {
    ...portalContextQueryOptions,
    enabled: status === "authenticated" && !!session,
  });
}

/**
 * Call after mutations that change admin, judge, or member status. The portal
 * layout draws the sidebar from the same context on the server, so this
 * refreshes the route too.
 */
export function useInvalidatePortalContext() {
  const queryClient = useQueryClient();
  const router = useRouter();
  return () => {
    router.refresh();
    return queryClient.invalidateQueries({
      queryKey: createConnectQueryKey({
        schema: UserService.method.getPortalContext,
        cardinality: undefined,
      }),
    });
  };
}

/**
 * Who may open the admin pages: staff, plus read-only bug testers. Writes are
 * refused by the API for bug testers, so this only decides what renders.
 */
export function canViewAdmin(
  ctx: { isAdmin?: boolean; isBugTester?: boolean } | undefined | null,
) {
  return !!ctx?.isAdmin || !!ctx?.isBugTester;
}

/** Tooltip for write controls a bug tester sees disabled. */
export const READ_ONLY_TITLE =
  "Read-only access: bug testers can't make changes.";

/**
 * True for a bug tester on the admin side. Write controls render disabled
 * with READ_ONLY_TITLE; the API refuses the write either way, this only keeps
 * the page honest about it.
 */
export function useReadOnly() {
  const { data } = usePortalContext();
  return !!data?.isBugTester && !data?.isAdmin;
}

export function useIsAdmin() {
  const { data } = usePortalContext();
  return data?.isAdmin ?? false;
}
