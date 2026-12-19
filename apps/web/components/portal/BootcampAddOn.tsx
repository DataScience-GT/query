"use client";

import { useState } from "react";
import dynamic from "next/dynamic";
import { useInvalidatePortalContext } from "@/lib/use-portal-context";
import { errorText } from "@/lib/rpc/errors";
import { BOOTCAMP_ADDON_CENTS, formatCents } from "@/lib/pricing";
import { Alert } from "@query/ui/Alert";
import { btnPrimary, fieldHint } from "@query/ui/classes";
import { useMutation, createConnectQueryKey } from "@connectrpc/connect-query";
import { StripeService } from "@query/contract/gen/query/v1/stripe_pb";
import { BootcampService } from "@query/contract/gen/query/v1/bootcamp_pb";
import { MemberService } from "@query/contract/gen/query/v1/member_pb";
import { useQueryClient } from "@tanstack/react-query";

const StripePaymentModal = dynamic(
  () =>
    import("@/components/portal/StripePaymentModal").then(
      (mod) => mod.StripePaymentModal,
    ),
  { ssr: false },
);

/**
 * Buying the bootcamp alone, mid-year. The dashboard's join flow sells both as
 * one $35 purchase and only renders for non-members, so somebody who paid in
 * September had nowhere to go. The server prices it; this only asks.
 */
export function BootcampAddOn({ term }: { term: string }) {
  const queryClient = useQueryClient();
  const invalidatePortalContext = useInvalidatePortalContext();

  const [paymentData, setPaymentData] = useState<{
    clientSecret: string;
    publishableKey: string;
    isMock: boolean;
    mockPaymentIntentId?: string;
    amount: number;
  } | null>(null);
  const [error, setError] = useState<string | null>(null);

  const createIntent = useMutation(StripeService.method.createPaymentIntent, {
    onSuccess: (data) => {
      setPaymentData(data);
      setError(null);
    },
    onError: (err) => setError(errorText(err)),
  });

  const confirm = useMutation(
    StripeService.method.confirmMembershipAfterPayment,
  );

  const finish = async () => {
    setPaymentData(null);
    invalidatePortalContext();
    await Promise.all([
      queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: BootcampService.method.myProgress,
          cardinality: undefined,
        }),
      }),
      queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: MemberService.method.checkStatus,
          cardinality: undefined,
        }),
      }),
    ]);
  };

  return (
    <>
      <button
        type="button"
        disabled={createIntent.isPending}
        onClick={() => createIntent.mutate({ bootcamp: true })}
        className={`${btnPrimary} mt-6 min-h-11`}
      >
        {createIntent.isPending
          ? "Starting…"
          : `Join for ${formatCents(BOOTCAMP_ADDON_CENTS)}`}
      </button>

      <p className={fieldHint}>
        Covers {term}. Your membership is untouched — this does not renew it.
      </p>

      {error && (
        <Alert size={14} className="mt-3">
          {error}
        </Alert>
      )}

      {paymentData && (
        <StripePaymentModal
          clientSecret={paymentData.clientSecret}
          publishableKey={paymentData.publishableKey}
          isMock={paymentData.isMock}
          mockPaymentIntentId={paymentData.mockPaymentIntentId}
          amountCents={paymentData.amount}
          onConfirmPayment={async (paymentIntentId) => {
            await confirm.mutateAsync({ paymentIntentId });
          }}
          onSuccess={finish}
          // Card cleared, recording did not — the webhook grants it from the
          // charged intent, so just refresh and let it appear.
          onUnconfirmed={finish}
          onClose={() => setPaymentData(null)}
        />
      )}
    </>
  );
}
