-- +goose Up
-- One row per payment whose membership grant has run. The grant claims it in the
-- same transaction that writes the term, so a payment can buy a term once however
-- the webhook, the confirm call and reconcile race. Expand-only: a new table, no
-- backfill. Payments granted before this have no row and stay guarded by the
-- membership_history check in reconcile, as they were.
CREATE TABLE "payment_grant" (
	"stripe_payment_id" uuid PRIMARY KEY REFERENCES "stripe_payment" ("id") ON DELETE CASCADE,
	"granted_at" timestamp with time zone DEFAULT now() NOT NULL
);

-- +goose Down
DROP TABLE "payment_grant";
