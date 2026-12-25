"use client";

import type { ReactNode } from "react";
import { useRouter } from "next/navigation";
import { errorText } from "@/lib/rpc/errors";
import { useInvalidateMembership } from "@/lib/use-invalidate-membership";
import { useMutation } from "@connectrpc/connect-query";
import { useSession } from "next-auth/react";

import { MemberService } from "@query/contract/gen/query/v1/member_pb";
import { Alert } from "@query/ui/Alert";

/**
 * Joins or renews in one press, free. The bootcamp is not added: it is chosen
 * on the bootcamp page, and a renewal that added it could replace an earlier
 * semester's materials.
 */
export function JoinClubButton({
  label,
  className,
  children,
}: {
  label: string;
  className: string;
  children?: ReactNode;
}) {
  const { data: session } = useSession();
  const router = useRouter();
  const invalidate = useInvalidateMembership();
  const join = useMutation(MemberService.method.join, {
    onSuccess: async () => {
      await invalidate();
      // An account made by email code has no name: /club asks for one.
      if (!session?.user?.name) router.push("/club#membership");
    },
  });

  return (
    <>
      <button
        type="button"
        onClick={() => join.mutate({ bootcamp: false })}
        disabled={join.isPending}
        className={className}
      >
        {join.isPending ? "Saving…" : label}
        {children}
      </button>
      {join.error && <Alert size={14}>{errorText(join.error)}</Alert>}
    </>
  );
}
