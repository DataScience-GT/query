"use client";

import { useState, useEffect, useRef } from "react";
import dynamic from "next/dynamic";
import { useInvalidatePortalContext } from "@/lib/use-portal-context";
import { errorText } from "@/lib/rpc/errors";
import {
  MEMBERSHIP_CENTS,
  SEMESTER_MEMBERSHIP_CENTS,
  BOOTCAMP_ADDON_CENTS,
  priceForCents,
  formatCents,
} from "@/lib/pricing";
import type { MembershipPlan } from "@/lib/pricing";
import { Alert } from "@query/ui/Alert";
import { Spinner } from "@query/ui/Spinner";
import {
  body,
  btnPrimary,
  fieldLabel,
  input,
  itemTitle,
  meta,
  status,
  textLink,
} from "@query/ui/classes";
import { useMutation, createConnectQueryKey } from "@connectrpc/connect-query";
import { StripeService } from "@query/contract/gen/query/v1/stripe_pb";
import { MemberService } from "@query/contract/gen/query/v1/member_pb";
import { useQueryClient } from "@tanstack/react-query";

const StripePaymentModal = dynamic(
  () =>
    import("@/components/portal/StripePaymentModal").then(
      (mod) => mod.StripePaymentModal,
    ),
  { ssr: false },
);

/** "$25" for whole dollars, "$12.50" otherwise. Prices read shorter without ".00". */
export function formatPlanPrice(cents: number): string {
  return cents % 100 === 0 ? `$${cents / 100}` : formatCents(cents);
}

export default function LinkStripeAccount() {
  const [showModal, setShowModal] = useState(false);
  const [showLinkForm, setShowLinkForm] = useState(false);
  const [formData, setFormData] = useState({
    firstName: "",
    lastName: "",
    email: "",
  });
  const [error, setError] = useState<string | null>(null);
  const [wantsBootcamp, setWantsBootcamp] = useState(false);
  const [plan, setPlan] = useState<MembershipPlan>("annual");
  const [success, setSuccess] = useState(false);
  const [isChecking, setIsChecking] = useState(true);

  // Payment intent state (for the modal)
  const [paymentData, setPaymentData] = useState<{
    clientSecret: string;
    publishableKey: string;
    isMock: boolean;
    mockPaymentIntentId?: string;
  } | null>(null);

  const queryClient = useQueryClient();
  const invalidatePortalContext = useInvalidatePortalContext();

  // Auto-link on mount
  const autoLinkMutation = useMutation(StripeService.method.attemptAutoLink, {
    onSuccess: (data) => {
      setIsChecking(false);
      if (data.success) {
        setSuccess(true);
        queryClient.invalidateQueries({
          queryKey: createConnectQueryKey({
            schema: MemberService.method.checkStatus,
            cardinality: undefined,
          }),
        });
        invalidatePortalContext();
      }
    },
    onError: () => setIsChecking(false),
  });

  /**
   * Recovers a charge Stripe took that never got recorded here — the case
   * where the browser died between the card clearing and the confirm call.
   * Runs on load so the money reappears as a membership without anyone
   * having to contact support.
   */
  const reconcileMutation = useMutation(
    StripeService.method.reconcileMyPayments,
    {
      onSuccess: (data) => {
        if (data.recovered > 0) {
          setSuccess(true);
          queryClient.invalidateQueries({
            queryKey: createConnectQueryKey({
              schema: MemberService.method.checkStatus,
              cardinality: undefined,
            }),
          });
          invalidatePortalContext();
        }
      },
    },
  );

  // Guard: only fire once even in React StrictMode double-invoke
  const autoLinkFired = useRef(false);
  useEffect(() => {
    if (autoLinkFired.current) return;
    autoLinkFired.current = true;
    autoLinkMutation.mutate({});
    reconcileMutation.mutate({});
    // mutation refs are stable — intentionally omitted from deps
    // oxlint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // Server-side confirm after payment
  const confirmMutation = useMutation(
    StripeService.method.confirmMembershipAfterPayment,
  );

  const createIntentMutation = useMutation(
    StripeService.method.createPaymentIntent,
    {
      onSuccess: (data) => {
        setPaymentData(data);
        setShowModal(true);
        setError(null);
      },
      onError: (err) => {
        setError(errorText(err));
      },
    },
  );

  // Link existing payment by email/name
  const linkMutation = useMutation(StripeService.method.linkAccount, {
    onSuccess: () => {
      setSuccess(true);
      setError(null);
      queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: MemberService.method.checkStatus,
          cardinality: undefined,
        }),
      });
      // Sidebar and dashboard gate on portal context, not checkStatus.
      invalidatePortalContext();
    },
    onError: (err) => {
      setError(errorText(err));
    },
  });

  const handleOpenModal = () => {
    setError(null);
    createIntentMutation.mutate({ bootcamp: wantsBootcamp, plan });
  };

  const handlePaymentSuccess = () => {
    setShowModal(false);
    setPaymentData(null);
    setSuccess(true);
    invalidatePortalContext();
    queryClient.invalidateQueries({
      queryKey: createConnectQueryKey({
        schema: MemberService.method.checkStatus,
        cardinality: undefined,
      }),
    });
  };

  /**
   * The modal calls this when the card cleared but recording it did not. Money
   * has moved, so reconcile immediately rather than waiting for a remount —
   * the message shown to the user promises the membership will just appear.
   */
  const handlePaymentUnconfirmed = () => {
    reconcileMutation.mutate({});
  };

  const handleLinkSubmit = (e: React.FormEvent) => {
    e.preventDefault();
    setError(null);
    linkMutation.mutate(formData);
  };

  // ── Success state ────────────────────────────────────────────────────────
  if (success) {
    return (
      <div role="status">
        <p className={status("success")}>Membership active</p>
        <p className={`mt-2 ${body}`}>
          Your membership is activated. Refreshing…
        </p>
      </div>
    );
  }

  // ── Loading / syncing state ──────────────────────────────────────────────
  if (isChecking) {
    return (
      <div role="status" className="flex items-center gap-3 py-2">
        <Spinner tone="track" />
        <p className={body}>Checking for an existing payment…</p>
      </div>
    );
  }

  // ── Link existing payment form ───────────────────────────────────────────
  if (showLinkForm) {
    return (
      <div>
        <div className="flex items-baseline justify-between gap-4">
          <h3 className={itemTitle}>Link a payment you already made</h3>
          <button
            type="button"
            onClick={() => {
              setShowLinkForm(false);
              setError(null);
            }}
            className={`min-h-11 ${textLink}`}
          >
            Back
          </button>
        </div>

        <p className={`mt-2 ${body}`}>
          Enter the name and email you used when paying through Stripe, and
          we&apos;ll attach that payment to this account. The payment email
          must match the email on this account. If you paid under a different
          address, contact an officer and they can link your payment to this account.
        </p>

        <form onSubmit={handleLinkSubmit} className="mt-6 space-y-4">
          <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
            <div>
              <label htmlFor="first-name" className={fieldLabel}>
                First name
              </label>
              <input
                id="first-name"
                type="text"
                value={formData.firstName}
                onChange={(e) =>
                  setFormData({ ...formData, firstName: e.target.value })
                }
                className={input}
                placeholder="John"
                required
              />
            </div>
            <div>
              <label htmlFor="last-name" className={fieldLabel}>
                Last name
              </label>
              <input
                id="last-name"
                type="text"
                value={formData.lastName}
                onChange={(e) =>
                  setFormData({ ...formData, lastName: e.target.value })
                }
                className={input}
                placeholder="Doe"
                required
              />
            </div>
          </div>

          <div>
            <label htmlFor="payment-email" className={fieldLabel}>
              Payment email
            </label>
            <input
              id="payment-email"
              type="email"
              autoComplete="email"
              spellCheck={false}
              value={formData.email}
              onChange={(e) =>
                setFormData({ ...formData, email: e.target.value })
              }
              className={input}
              placeholder="you@example.com"
              required
            />
          </div>

          {error && (
            <Alert>
              {error}
            </Alert>
          )}

          <button
            type="submit"
            disabled={linkMutation.isPending}
            className={`min-h-11 w-full ${btnPrimary}`}
          >
            {linkMutation.isPending ? "Verifying…" : "Link payment"}
          </button>
        </form>
      </div>
    );
  }

  // ── Default: choose a term and pay ───────────────────────────────────────
  const totalCents = priceForCents(wantsBootcamp, plan);

  return (
    <>
      <div>
        {/* Term choice. The server prices from the same constants, so a
            tampered selection cannot buy a year for the semester price. */}
        <fieldset>
          <legend className={fieldLabel}>
            Same access either way. Pick how long you want it for.
          </legend>
          <div className="mt-1 grid grid-cols-2 gap-3">
            {(
              [
                { value: "annual", label: "Yearly", cents: MEMBERSHIP_CENTS, note: "Full year" },
                { value: "semester", label: "Semester", cents: SEMESTER_MEMBERSHIP_CENTS, note: "Ends with the term" },
              ] as const
            ).map((option) => {
              const selected = plan === option.value;
              return (
                <label
                  key={option.value}
                  className={`cursor-pointer rounded-[var(--radius-sm)] border p-4 transition-colors has-[input:focus-visible]:outline-2 has-[input:focus-visible]:outline-offset-2 has-[input:focus-visible]:outline-accent ${
                    selected
                      ? "border-accent bg-[var(--accent-dim)]"
                      : "border-[var(--border-medium)] hover:border-[var(--border-hover)]"
                  }`}
                >
                  <input
                    type="radio"
                    name="membership-plan"
                    value={option.value}
                    checked={selected}
                    onChange={() => setPlan(option.value)}
                    className="sr-only"
                  />
                  <span className="flex items-center gap-2 text-sm font-semibold text-[var(--text-primary)]">
                    <span
                      aria-hidden="true"
                      className={`h-3.5 w-3.5 flex-shrink-0 rounded-full border ${
                        selected
                          ? "border-[4px] border-accent"
                          : "border-[var(--border-hover)]"
                      }`}
                    />
                    {option.label}
                  </span>
                  <span className="mt-2 block font-[family-name:var(--font-display)] text-[28px] sm:text-[40px] font-semibold leading-none tracking-[-0.02em] text-[var(--text-primary)]">
                    {formatPlanPrice(option.cents)}
                  </span>
                  <span className={`mt-2 block ${meta}`}>{option.note}</span>
                </label>
              );
            })}
          </div>
        </fieldset>

        {/* Add-on, priced from the same constants the server charges from. */}
        <label className="mt-5 flex min-h-11 items-start gap-3 cursor-pointer">
          <input
            type="checkbox"
            checked={wantsBootcamp}
            onChange={(e) => setWantsBootcamp(e.target.checked)}
            className="mt-1 h-4 w-4 flex-shrink-0 accent-[var(--accent)]"
          />
          <span className={body}>
            <span className="font-semibold text-[var(--text-primary)]">
              Add Bootcamp access
            </span>{" "}
            for {formatPlanPrice(BOOTCAMP_ADDON_CENTS)} more, charged together.
          </span>
        </label>

        <div className="mt-6 flex flex-col gap-4 sm:flex-row sm:items-center">
          <button
            type="button"
            onClick={handleOpenModal}
            disabled={createIntentMutation.isPending}
            className={`min-h-11 w-full sm:w-auto ${btnPrimary}`}
          >
            {createIntentMutation.isPending ? (
              <>
                <Spinner />
                Opening…
              </>
            ) : (
              <>Pay {formatPlanPrice(totalCents)}</>
            )}
          </button>

          <button
            type="button"
            onClick={() => setShowLinkForm(true)}
            className={`min-h-11 self-start sm:self-auto ${textLink}`}
          >
            Already paid? Link your payment
          </button>
        </div>

        {error && (
          <Alert className="mt-4">
            {error}
          </Alert>
        )}
      </div>

      {/* Stripe Payment Modal */}
      {showModal && paymentData && (
        <StripePaymentModal
          clientSecret={paymentData.clientSecret}
          publishableKey={paymentData.publishableKey}
          isMock={paymentData.isMock}
          mockPaymentIntentId={paymentData.mockPaymentIntentId}
          onSuccess={handlePaymentSuccess}
          onConfirmPayment={async (paymentIntentId) => {
            await confirmMutation.mutateAsync({ paymentIntentId });
          }}
          onUnconfirmed={handlePaymentUnconfirmed}
          amountCents={totalCents}
          onClose={() => {
            setShowModal(false);
            setPaymentData(null);
          }}
        />
      )}
    </>
  );
}
