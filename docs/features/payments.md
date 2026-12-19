# Payments and pricing

Members pay club dues through Stripe. The portal sells one membership in two lengths, plus a bootcamp add-on. The server decides every price, records every charge in its own table, and has several independent ways to turn a recorded charge into a membership so that a closed tab or a missed webhook never leaves someone paid but not a member. Members use the payment modal. Staff watch the metrics and fix leftovers by hand in [Admin tools](./admin.md).

What a grant does to a member row is in [Membership](./membership.md). Alerts on this flow are in [Status and metrics](./status.md).

## Prices

All in `apps/api/internal/membership/pricing.go`, in cents. The UI quotes the same numbers from `apps/web/lib/pricing.ts`, a display-only copy of the three prices; Go checks every amount on the claim paths.

| Item | Cents | Notes |
| --- | --- | --- |
| Annual membership | 2500 | One year |
| Semester membership | 1500 | Ends 31 May or 31 Dec |
| Bootcamp add-on | 1000 | On top of either plan, or alone for an active member |
| Ceiling | 10000 | `MaxMembershipChargeCents`. Anything above is ignored by the webhook, confirm and reconcile |

`PriceForCents(withBootcamp, plan)` is the quote (`priceForCents` in `lib/pricing.ts`). `EntitlementForCents` maps an amount back to what it buys, and is used only for Checkout Sessions that carry no metadata (a payment link or a Dashboard charge). It is exact, not "at least": 2500, 1500, 3500 and 1000 buy something; any other amount buys nothing and the row is left for staff. A semester plus add-on (2500) reads as an annual year, which cannot short-change a buyer.

## Paying: the card flow

The modal (`components/portal/StripePaymentModal.tsx`, opened from `LinkStripeAccount` on `/club#membership` and `BootcampAddOn` on `/club/bootcamp`) uses a PaymentIntent and the Stripe Payment Element.

1. `StripeService.CreatePaymentIntent` computes the amount. It looks up the caller's own member row: if the bootcamp is requested and the membership is active, the charge is 1000 and `type` is `bootcamp_addon`; otherwise it is the plan price. The client cannot ask for add-on pricing. Metadata on the intent: `userId`, `userEmail`, `type` (`membership` or `bootcamp_addon`), `plan`, `bootcamp`.
2. The browser confirms the card with Stripe.
3. The browser calls `StripeService.ConfirmMembershipAfterPayment`. The server fetches the intent from Stripe, requires `status === "succeeded"`, `metadata.userId` equal to the caller, a known `type`, and an amount within the ceiling. A non-succeeded intent is refused with `invalid_argument`, "Payment not yet complete (status: ...)"; a wrong user, unknown type or amount over the ceiling with `permission_denied`, "Payment mismatch." Plan and bootcamp flags come from the charged intent, never from the client. It inserts a `stripe_payment` row and calls `membership.CreateOrUpdateMembership` in one transaction.
4. Independently, Stripe sends `payment_intent.succeeded` to the webhook, which does the same work for intents this app minted.

The confirm call and the webhook write the same session id, `pi_<intent id>`. `stripe_payment.stripe_session_id` is unique, so whichever lands second inserts nothing. The membership itself is claimed once: `PaymentGrantClaim` inserts `payment_grant` (`apps/api/db/migrations/00003_payment_grant.sql`) for that payment and does nothing on conflict, so a second path cannot extend the term again.

### Hosted Checkout

`StripeService.CreateCheckoutSession` builds a hosted Stripe Checkout page (mode `payment`, same prices, `customer_email` set to the account). No page in `apps/web` calls it today; it is exercised by tests (`apps/api/internal/rpc/stripe/checkout_test.go`). The webhook still handles `checkout.session.completed` for it, and for payment links.

### Mock mode

When `STRIPE_MOCK_MODE=true` and `AUTH_URL` is an `http://` address (a local run: the Go service has no `NODE_ENV`, so a deployed https site never mocks), `CreateCheckoutSession` records a paid row and grants immediately, and `CreatePaymentIntent` returns a fake id (`pi_mock_`, `pi_mock_addon_`, `pi_mock_sem_`) that `ConfirmMembershipAfterPayment` accepts through the normal path. The webhook skips signature verification (and parses the body as plain JSON) in the same mode only; the `Stripe-Signature` header must still be present. Anywhere else none of this applies, and a missing signature is refused.

## Recovery paths

A charge can exist in Stripe with no membership. Each path below starts from a stored or searchable charge and is safe to run repeatedly.

```mermaid
flowchart TD
  A["Charge succeeded in Stripe"] --> B["Webhook records and grants"]
  A --> C["Browser calls confirm"]
  A --> D["Neither ran"]
  D --> E["ReconcileMyPayments on next dashboard load"]
  F["Paid row exists, linked to nobody"] --> G["Sign-in hook, same verified email"]
  F --> H["AttemptAutoLink, same account email"]
  F --> I["LinkAccount, account email proof"]
  B --> J["CreateOrUpdateMembership"]
  C --> J
  E --> J
  G --> J
  H --> J
  I --> J
```

| Path | Trigger | Proof of ownership |
| --- | --- | --- |
| Webhook | Stripe event | Signature, and `metadata.userId` or the receipt email |
| `ConfirmMembershipAfterPayment` | Browser after paying | Intent `metadata.userId` equals caller |
| `ReconcileMyPayments` | Mutation fired on dashboard load | Stripe search `metadata['userId']:'<id>' AND status:'succeeded'`, 20 results, same ceiling check. Keeps only `metadata.type === "membership"`, so a lost `bootcamp_addon` charge is not recovered this way (confirm and the webhook accept both types). Re-grants a linked payment only if `membership_history` has no row at or after the payment time |
| Sign-in hook | Every sign-in (`events.signIn` in `packages/auth/src/config.ts`, which calls `SignInService.ClaimPayments`) | Provider-verified email equals `customer_email`. Errors are swallowed so login never fails |
| Verify-email route | Email-code sign-in (`api/auth/verify-email/route.ts`; `AuthService.VerifyCode` claims in Go) | Same email rule |
| `AttemptAutoLink` | Dashboard load | Account email equals `customer_email`. Rate limited to one call per 10 seconds per user (`resource_exhausted`) |
| `LinkAccount` | User types first name, last name, email | Email on the payment equals the signed-in account's email. The typed email and name only find the payment and prove nothing; a payment made under another address is linked by an officer (`LinkPaymentToUser`). Failure messages match "no payment" so the form cannot probe which emails have unclaimed payments |

Every claim path (the sign-in hook, the verify-email route, confirm, reconcile, `AttemptAutoLink` and `LinkAccount`) updates through `ClaimPayment` (`apps/api/db/queries/membership.sql`), which has `linked_user_id IS NULL` in the `WHERE`, so two racers cannot both claim a payment. `LinkAccount` also locks the payment row first. The `unique_link_per_user` and `unique_link_per_payment` unique constraints on `user_account_link` (`user_id`, `stripe_payment_id`) back this up: one payment per user, one user per payment.

## Webhook

`POST /webhooks/stripe` in the Go service (`apps/api/internal/rpc/stripe/webhook.go`, mounted in `apps/api/cmd/server/routes_webhooks.go`). Stripe still calls the mainweb URL, `apps/web/app/(portal)/api/webhooks/stripe/route.ts`, which forwards the raw body and the `stripe-signature` header to Go and returns Go's answer. Needs `STRIPE_SECRET_KEY` and `STRIPE_WEBHOOK_SECRET` on the Go service. Handles:

| Event | Behaviour |
| --- | --- |
| `checkout.session.completed` and `checkout.session.async_payment_succeeded` | Records the session, then grants only when `payment_status` is `paid`. A bank debit arrives first as `unpaid`; the later event upgrades the row and grants. Entitlement comes from session metadata, else `entitlementForCents` |
| `payment_intent.succeeded` | Only intents with `metadata.type` of `membership` or `bootcamp_addon`. Checkout Sessions create their own intents without that metadata, so they are not counted twice |

The payment row is committed before the grant, in separate statements. If the grant throws, the charge is still recorded and the recovery paths above can finish it. A user is matched by `metadata.userId`, then by email. With no user found, the row is stored unlinked.

## Data

`stripe_payment` and `user_account_link` are in the baseline goose migration, `apps/api/db/migrations/00001_baseline.sql`. `payment_grant` is `00003_payment_grant.sql`. Queries are in `apps/api/db/queries/stripe.sql` and `membership.sql`.

| Table | Purpose |
| --- | --- |
| `stripe_payment` | One row per Stripe charge: ids, `customer_email` (lowercased), `amount_total` in cents, `payment_status` (`paid`, `unpaid`, `no_payment_required`), `linked_user_id`, `metadata` (JSON string of the Stripe metadata) |
| `payment_grant` | One row per payment whose grant passed a `PaymentID` (`00003_payment_grant.sql`): written by the PaymentIntent webhook, the confirm call, reconcile, and verified-email linking (`LinkPaidPaymentByVerifiedEmail`: sign-in hook, verify-email route and `queryctl link-payments`). The insert is the claim: a conflict means that payment was already granted. A successful bootcamp add-on also claims a row on an active member without buying a membership term. Checkout-session webhook grants, mock checkout and the other linking RPCs (`AttemptAutoLink`, `LinkAccount`, `LinkPaymentToUser`) write no row, and payments granted before the migration have none, so a missing row is not proof a payment was never granted |
| `user_account_link` | Which user claimed which payment, plus the name and email they typed |

`EntitlementForPayment` (in `apps/api/internal/membership/pricing.go`) reads `metadata` and checks it against the amount charged. Metadata that names a plan must match that plan's catalog price exactly; metadata that names none falls back to the price table. Anything else buys nothing and is left for staff.

## Methods

`StripeService` (`packages/contract/proto/query/v1/stripe.proto`, handlers in `apps/api/internal/rpc/stripe`). All need a signed-in caller, and the last two staff methods need an officer; none is public. The webhook is a plain route, not a method.

| Method | Purpose |
| --- | --- |
| `CreatePaymentIntent` | Quote and start a card payment. Returns `client_secret`, `publishable_key`, `amount`, `add_on_only` (and in mock mode `is_mock` and `mock_payment_intent_id`) |
| `ConfirmMembershipAfterPayment` | Verify and record a succeeded intent |
| `CreateCheckoutSession` | Hosted Checkout URL. `return_url` must be on the site's own origin |
| `ReconcileMyPayments` | Recover unrecorded charges for the caller. Returns `recovered` |
| `AttemptAutoLink` | Claim an unlinked paid row matching the account email |
| `LinkAccount` | Claim a payment by typed name and email |
| `GetLinkedPayment` | The caller's linked payment: `linked_at`, `stripe_email`, `payment_date` |
| `ListUnlinkedPayments` | Officers: paid payments nobody has claimed, newest first, searchable by payer email or name |
| `LinkPaymentToUser` | Officers: attach a payment to an account whose email differs from the payer's, by user id or email. Audited |

## Limits and failure modes

- Secret and publishable keys must be the same mode (live or test). A mismatch is refused with `unavailable` and logs a security event.
- Stripe errors return a generic "Payment service is temporarily unavailable" message. The real cause goes to the security log, so key state is never leaked.
- Stripe's search index lags writes by up to about a minute, so `ReconcileMyPayments` is a backstop, not the fast path. If search is unavailable it returns `recovered: 0`.
- A $10 add-on paid by someone with no member row records the payment and does nothing else. Staff can see it as an unlinked or ungranted payment.
- The ceiling means a large invoice on the same Stripe account is never read as a membership.
- Counters, declared in `apps/api/internal/metrics/metrics.go`: `dsgt_payment_intents_total`, `dsgt_membership_grants_total{source,plan}`, `dsgt_membership_grant_failures_total{source}`, `dsgt_payments_recovered_total`, and the `dsgt_payments_unlinked` gauge (set in `gauges.go`). Sources are `confirm`, `webhook_intent`, `webhook_checkout`, `reconcile`, `autolink` and `link`; `reconcile` counts its grants under plan `unknown`. A grant failure is counted for `confirm`, `webhook_intent` and `webhook_checkout` only.

## Code and tests

| What | Where |
| --- | --- |
| Service | `packages/contract/proto/query/v1/stripe.proto`, `apps/api/internal/rpc/stripe/` (`checkout.go`, `linking.go`, `reconcile.go`) |
| Prices | `apps/api/internal/membership/pricing.go`, `apps/web/lib/pricing.ts` (display) |
| Webhook | `apps/api/internal/rpc/stripe/webhook.go`, forwarded by `apps/web/app/(portal)/api/webhooks/stripe/route.ts` |
| Grant and link rules | `apps/api/internal/membership/` (`grant.go`, `pricing.go`, `terms.go`) |
| SQL | `apps/api/db/queries/stripe.sql`, `apps/api/db/queries/membership.sql` (`PaymentGrantClaim`) |
| Schema | `apps/api/db/migrations/00001_baseline.sql`, `00003_payment_grant.sql` |
| UI | `apps/web/components/portal/StripePaymentModal.tsx`, `LinkStripeAccount.tsx`, `BootcampAddOn.tsx` |
| Tests | `apps/api/internal/rpc/stripe/` (`checkout_test.go`, `linking_test.go`, `reconcile_test.go`, `race_test.go`, `webhook_test.go`), `apps/api/internal/membership/` (`grant_test.go`, `link_test.go`, `pricing_test.go`, `terms_test.go`), `apps/web/components/portal/__tests__/StripePaymentModal.test.tsx` |

Payment-affecting changes need executive review; see [Club project](../club-project.md).
