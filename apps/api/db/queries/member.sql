-- name: MemberProfileGet :one
-- The member row of a person, if they have one.
SELECT * FROM member WHERE user_id = $1;

-- name: MemberProfileInsert :one
-- A profile, not a membership: no term, and not active. Only joining, or staff
-- granting one, gives it a term.
INSERT INTO member (
  user_id, member_type, first_name, last_name, phone_number, school, major, graduation_year,
  skills, interests, linkedin_url, github_url, portfolio_url, membership_start_date, membership_end_date, is_active
)
VALUES ($1, 'new', $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, NULL, false)
RETURNING *;

-- name: MemberProfileUpdate :one
-- A field left NULL is left as it was. The columns that may be empty are written
-- only when their set_ flag says the request named them, and NULL then clears them.
UPDATE member SET
  first_name = COALESCE(sqlc.narg('first_name'), first_name),
  last_name = COALESCE(sqlc.narg('last_name'), last_name),
  phone_number = CASE WHEN sqlc.arg('set_phone_number')::bool THEN sqlc.narg('phone_number') ELSE phone_number END,
  school = CASE WHEN sqlc.arg('set_school')::bool THEN sqlc.narg('school') ELSE school END,
  major = CASE WHEN sqlc.arg('set_major')::bool THEN sqlc.narg('major') ELSE major END,
  graduation_year = CASE WHEN sqlc.arg('set_graduation_year')::bool THEN sqlc.narg('graduation_year')::int ELSE graduation_year END,
  skills = COALESCE(sqlc.narg('skills')::text[], skills),
  interests = COALESCE(sqlc.narg('interests')::text[], interests),
  linkedin_url = CASE WHEN sqlc.arg('set_linkedin_url')::bool THEN sqlc.narg('linkedin_url') ELSE linkedin_url END,
  github_url = CASE WHEN sqlc.arg('set_github_url')::bool THEN sqlc.narg('github_url') ELSE github_url END,
  portfolio_url = CASE WHEN sqlc.arg('set_portfolio_url')::bool THEN sqlc.narg('portfolio_url') ELSE portfolio_url END,
  updated_at = sqlc.arg('now')
WHERE user_id = sqlc.arg('user_id')
RETURNING *;

-- name: MemberDirectoryList :many
-- What the staff directory shows of an active member, which leaves out the phone
-- number. Oldest first, so a page of it holds still while members join.
SELECT m.id, m.first_name, m.last_name, m.school, m.major, m.skills, m.interests, m.joined_at, m.member_type,
       u.id AS user_id, u.name AS user_name, u.image AS user_image
FROM member m
JOIN "user" u ON u.id = m.user_id
WHERE m.is_active AND m.membership_end_date > now()
  AND (sqlc.narg('member_type')::text IS NULL OR m.member_type = sqlc.narg('member_type'))
ORDER BY m.joined_at, m.id
LIMIT sqlc.arg('row_limit') OFFSET sqlc.arg('row_offset');

-- name: MemberDirectoryGet :one
-- One directory entry, active or not.
SELECT m.id, m.first_name, m.last_name, m.school, m.major, m.skills, m.interests, m.joined_at, m.member_type,
       u.id AS user_id, u.name AS user_name, u.image AS user_image
FROM member m
JOIN "user" u ON u.id = m.user_id
WHERE m.id = $1;

-- name: MemberHistoryList :many
-- A member's membership changes, newest first.
SELECT * FROM membership_history WHERE member_id = $1 ORDER BY created_at DESC, id LIMIT $2;

-- name: MemberPass :one
SELECT pass_code, first_name, last_name FROM member WHERE user_id = $1;

-- name: MemberPassRotate :one
-- A new random pass. The old one matches no row from here on.
UPDATE member SET pass_code = gen_random_uuid(), updated_at = $2 WHERE user_id = $1 RETURNING pass_code;

-- name: MemberAdminSearch :many
-- Users matching a LIKE pattern on name or email, with their member row when
-- they have one.
SELECT u.id AS user_id, u.name, u.email,
       m.id AS member_id, m.first_name, m.last_name, m.is_active, m.membership_end_date,
       m.member_type, m.renewal_count, m.bootcamp_member
FROM "user" u
LEFT JOIN member m ON m.user_id = u.id
WHERE u.email ILIKE sqlc.arg('pattern') OR u.name ILIKE sqlc.arg('pattern')
ORDER BY u.email, u.id
LIMIT sqlc.arg('row_limit');

-- name: MemberAdminTermSet :exec
-- Moves a membership's term for staff. A term in the past leaves the row lapsed.
UPDATE member
SET is_active = sqlc.arg('is_active'), membership_end_date = sqlc.arg('membership_end_date')::pg_catalog.timestamptz,
    member_type = 'continuous', updated_at = sqlc.arg('updated_at')
WHERE id = sqlc.arg('id');

-- name: MemberAdminEnd :exec
-- Ends a membership at the given instant and keeps the row. The bootcamp goes
-- with it.
UPDATE member SET is_active = false, bootcamp_term = NULL, bootcamp_member = false, membership_end_date = sqlc.arg('at')::pg_catalog.timestamptz, updated_at = sqlc.arg('at')::pg_catalog.timestamptz WHERE id = sqlc.arg('id');

-- name: MemberAdminHistoryInsert :exec
-- A history row with the staff note that explains it.
INSERT INTO membership_history (member_id, action, start_date, end_date, notes)
VALUES ($1, $2, $3, $4, $5);
