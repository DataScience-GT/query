-- name: MemberForUpdate :one
-- The member row of a person, locked: two joins or grants for one person cannot
-- both read the same end date and both extend from it.
SELECT * FROM member WHERE user_id = $1 FOR UPDATE;

-- name: ExtendMember :exec
UPDATE member
SET is_active = true,
    membership_start_date = $2,
    membership_end_date = $3,
    renewal_count = $4,
    member_type = $5,
    updated_at = $6
WHERE id = $1;

-- name: StampBootcamp :exec
-- The free bootcamp of one semester: the term and the flag, never the year.
UPDATE member
SET bootcamp_member = true, bootcamp_term = $2, updated_at = $3
WHERE id = $1;

-- name: InsertMember :one
-- No row back means a concurrent first join or grant for the same person
-- committed first (unique_member_per_user).
INSERT INTO member (
  user_id, first_name, last_name, member_type, is_active, membership_start_date,
  membership_end_date, renewal_count
)
VALUES ($1, $2, $3, 'new', true, $4, $5, 0)
ON CONFLICT (user_id) DO NOTHING
RETURNING id;

-- name: InsertMembershipHistory :exec
-- The only record of which years somebody was a member: a renewal overwrites
-- member.membership_end_date in place.
INSERT INTO membership_history (member_id, action, start_date, end_date)
VALUES ($1, $2, $3, $4);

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

-- name: MemberClearBootcamp :exec
-- Takes the bootcamp off: the term gates every bootcamp read.
UPDATE member SET bootcamp_term = NULL, bootcamp_member = false, updated_at = $2 WHERE id = $1;
