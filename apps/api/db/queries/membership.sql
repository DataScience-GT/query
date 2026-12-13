-- name: MemberForUpdate :one
-- The member row of a person, locked: two payments for one person cannot both
-- read the same end date and both extend from it, which lost a paid term.
SELECT * FROM member WHERE user_id = $1 FOR UPDATE;

-- name: ExtendMember :exec
UPDATE member
SET is_active = true,
    membership_end_date = $2,
    renewal_count = $3,
    member_type = 'continuous',
    phone_number = $4,
    bootcamp_member = $5,
    bootcamp_term = $6,
    updated_at = $7
WHERE id = $1;

-- name: StampBootcamp :exec
-- A bootcamp add-on bought alone: the term and the flag, never the year.
UPDATE member
SET bootcamp_member = true, bootcamp_term = $2, updated_at = $3
WHERE id = $1;

-- name: InsertMember :one
-- No row back means a concurrent first grant for the same person committed
-- first (unique_member_per_user), and the caller extends that row instead.
INSERT INTO member (
  user_id, first_name, last_name, member_type, is_active, membership_start_date,
  membership_end_date, renewal_count, phone_number, bootcamp_member, bootcamp_term
)
VALUES ($1, $2, $3, 'new', true, $4, $5, 0, $6, $7, $8)
ON CONFLICT (user_id) DO NOTHING
RETURNING id;

-- name: InsertMembershipHistory :exec
-- The only record of which years somebody was a member: a renewal overwrites
-- member.membership_end_date in place.
INSERT INTO membership_history (member_id, action, start_date, end_date)
VALUES ($1, $2, $3, $4);

-- name: HasAccountLink :one
SELECT EXISTS (SELECT 1 FROM user_account_link WHERE user_id = $1);

-- name: UnlinkedPaidPayments :many
-- Oldest first, so the claim is repeatable. customer_email is stored lowercased
-- by every writer; $1 is lowercased too.
SELECT * FROM stripe_payment
WHERE customer_email = $1 AND linked_user_id IS NULL AND payment_status = 'paid'
ORDER BY created_at, id;

-- name: ClaimPayment :execrows
-- `linked_user_id IS NULL` carries the read into the write, so two sign-ins racing
-- for one payment cannot both claim it.
UPDATE stripe_payment
SET linked_user_id = $2, linked_at = $3, updated_at = $3
WHERE id = $1 AND linked_user_id IS NULL;

-- name: InsertAccountLink :exec
INSERT INTO user_account_link (user_id, stripe_payment_id, provided_first_name, provided_last_name, provided_email)
VALUES ($1, $2, $3, $4, $5);

-- name: UserEmailName :one
SELECT email, name FROM "user" WHERE id = $1;

-- name: CurrentHackathonID :one
-- The edition a membership belongs to when nobody names one: the one running,
-- else the newest by start date. Drafts and announced editions are never current
-- (PRE_CURRENT_STATUSES): staff announce next year months ahead, and it must not
-- retarget every membership read.
SELECT id FROM hackathon
WHERE status NOT IN ('draft', 'announced')
ORDER BY (start_date <= $1 AND end_date >= $1) DESC, start_date DESC, id
LIMIT 1;

-- name: UnlinkedPaidPaymentsByEmail :many
-- link-payments: every paid, unlinked payment whose email is some account's.
SELECT sp.id AS payment_id, sp.customer_email, sp.amount_total, u.id AS user_id, u.name AS user_name
FROM stripe_payment sp
JOIN "user" u ON lower(u.email) = lower(sp.customer_email)
WHERE sp.linked_user_id IS NULL AND sp.payment_status = 'paid'
ORDER BY sp.created_at, sp.id;

-- name: CountUnlinkedPaidPayments :one
SELECT count(*)::int FROM stripe_payment WHERE linked_user_id IS NULL AND payment_status = 'paid';

-- name: CheckInCounts :many
SELECT event_id AS id, count(*)::int AS n
FROM event_check_in
WHERE event_id = ANY($1::uuid[])
GROUP BY event_id;

-- name: TeamMemberCounts :many
SELECT team_id AS id, count(*)::int AS n
FROM hackathon_participant
WHERE team_id = ANY($1::uuid[])
GROUP BY team_id;

-- name: TeamMemberCountsForUser :many
-- The counts of every team one user sits on, without needing those ids first.
SELECT hp.team_id AS id, count(*)::int AS n
FROM hackathon_participant hp
WHERE hp.team_id IN (SELECT mine.team_id FROM hackathon_participant mine WHERE mine.user_id = $1 AND mine.team_id IS NOT NULL)
GROUP BY hp.team_id;

-- name: SeatedCounts :many
-- A seat belongs to somebody accepted: SEATED_STATUSES in
-- routers/hackathon/admin/seats.ts, which this agrees with.
SELECT hackathon_id AS id, count(*)::int AS n
FROM hackathon_participant
WHERE hackathon_id = ANY($1::uuid[]) AND registration_status IN ('approved', 'checked_in')
GROUP BY hackathon_id;

-- name: PaymentGrantClaim :execrows
-- Claims a payment's one grant. No row back means it was granted already.
INSERT INTO payment_grant (stripe_payment_id)
VALUES ($1)
ON CONFLICT (stripe_payment_id) DO NOTHING;

-- name: MemberClearBootcamp :exec
-- Takes the bootcamp add-on back: the term gates every bootcamp read. Staff reversals use it.
UPDATE member SET bootcamp_term = NULL, bootcamp_member = false, updated_at = $2 WHERE id = $1;
