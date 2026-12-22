"use client";

import type { DescMethodUnary } from "@bufbuild/protobuf";
import { useInvalidatePortalContext } from "@/lib/use-portal-context";
import { createConnectQueryKey } from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";

import { BootcampService } from "@query/contract/gen/query/v1/bootcamp_pb";
import { MemberService } from "@query/contract/gen/query/v1/member_pb";

const MEMBERSHIP_READS: DescMethodUnary[] = [
  MemberService.method.checkStatus,
  MemberService.method.me,
  MemberService.method.history,
  MemberService.method.myPass,
  BootcampService.method.myProgress,
  BootcampService.method.workshops,
];

/**
 * Call after joining or renewing, and after adding or removing the bootcamp:
 * the status, pass, history and bootcamp reads all move with it.
 */
export function useInvalidateMembership() {
  const queryClient = useQueryClient();
  const invalidatePortalContext = useInvalidatePortalContext();
  return () =>
    Promise.all([
      invalidatePortalContext(),
      ...MEMBERSHIP_READS.map((schema) =>
        queryClient.invalidateQueries({
          queryKey: createConnectQueryKey({ schema, cardinality: undefined }),
        }),
      ),
    ]);
}
