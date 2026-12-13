-- name: StripeMemberTerm :one
-- Whether the caller holds a year still running, which decides if the bootcamp is
-- bought alone.
SELECT is_active, membership_end_date FROM member WHERE user_id = $1;

-- name: StripePaymentByIntent :one
SELECT * FROM stripe_payment WHERE stripe_payment_intent_id = $1 ORDER BY created_at, id LIMIT 1;

-- name: StripePaymentBySession :one
SELECT * FROM stripe_payment WHERE stripe_session_id = $1;

-- name: StripePaymentsByIntents :many
SELECT * FROM stripe_payment WHERE stripe_payment_intent_id = ANY($1::text[]) ORDER BY created_at, id;

-- name: StripePaymentForUpdate :one
SELECT * FROM stripe_payment WHERE id = $1 FOR UPDATE;

-- name: StripeRecordIntent :one
-- A paid intent, under the session id "pi_<intent>" that the confirm call, the
-- webhook and reconcile all write: the unique on stripe_session_id settles a race
-- between them. No row back means one of them recorded it first.
INSERT INTO stripe_payment (
  stripe_session_id, stripe_customer_id, stripe_payment_intent_id, customer_email, customer_name,
  amount_total, currency, payment_status, linked_user_id, linked_at, metadata
)
VALUES ($1, $2, $3, $4, $5, $6, $7, 'paid', $8, $9, $10)
ON CONFLICT (stripe_session_id) DO NOTHING
RETURNING id;

-- name: StripeInsertSessionPayment :exec
-- A checkout session's payment. A repeat of the session violates the unique on
-- stripe_session_id, and the webhook answers 500 so Stripe retries into the row.
INSERT INTO stripe_payment (
  stripe_session_id, stripe_customer_id, stripe_payment_intent_id, customer_email, customer_name,
  amount_total, currency, payment_status, linked_user_id, linked_at, metadata
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11);

-- name: StripeUpgradePayment :one
-- Unpaid to paid, only while it is not paid yet: two deliveries of one settlement
-- both read "unpaid", and only the one that changed the row may grant. No row back
-- means another delivery got there first.
UPDATE stripe_payment SET payment_status = 'paid', updated_at = $2
WHERE id = $1 AND payment_status <> 'paid'
RETURNING id;

-- name: StripeUserByID :one
SELECT id, name, email FROM "user" WHERE id = $1;

-- name: StripeUserByEmail :one
SELECT id, name, email FROM "user" WHERE email = $1 LIMIT 1;

-- name: StripeUserByLowerEmail :one
-- $1 is lowercased by the caller.
SELECT id, name, email FROM "user" WHERE lower(email) = $1 LIMIT 1;

-- name: StripePaymentHasLink :one
SELECT EXISTS (SELECT 1 FROM user_account_link WHERE stripe_payment_id = $1);

-- name: StripeUnlinkedPayments :many
-- Paid payments nobody has claimed. A NULL pattern is no search.
SELECT id, customer_email, customer_name, amount_total, metadata, created_at
FROM stripe_payment
WHERE payment_status = 'paid' AND linked_user_id IS NULL
  AND (sqlc.narg('pattern')::text IS NULL
    OR customer_email ILIKE sqlc.narg('pattern')::text
    OR customer_name ILIKE sqlc.narg('pattern')::text)
ORDER BY created_at DESC, id DESC
LIMIT sqlc.arg('row_limit') OFFSET sqlc.arg('row_offset');

-- name: StripeCountUnlinkedPayments :one
SELECT count(*)::int FROM stripe_payment
WHERE payment_status = 'paid' AND linked_user_id IS NULL
  AND (sqlc.narg('pattern')::text IS NULL
    OR customer_email ILIKE sqlc.narg('pattern')::text
    OR customer_name ILIKE sqlc.narg('pattern')::text);

-- name: StripeLinkedPayment :one
SELECT l.created_at AS linked_at, p.customer_email, p.created_at AS payment_date
FROM user_account_link l
JOIN stripe_payment p ON p.id = l.stripe_payment_id
WHERE l.user_id = $1;

-- name: StripeMemberID :one
SELECT id FROM member WHERE user_id = $1;

-- name: StripeNewestGrant :one
SELECT created_at FROM membership_history WHERE member_id = $1 ORDER BY created_at DESC LIMIT 1;

-- name: StripeLockMember :exec
-- Two tabs of one portal load reconcile together: the loser waits here, then sees
-- the winner's history row.
SELECT id FROM member WHERE id = $1 FOR UPDATE;
