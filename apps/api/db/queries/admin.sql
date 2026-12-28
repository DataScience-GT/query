-- name: AdminAnalyticsOverview :one
-- The analytics page covers both domains: a QR scan lands in a different table
-- depending on which. A hackathon badge scan is in hackathon_event_attendee and a
-- club door check-in in event_check_in. `since` is midnight in Atlanta.
SELECT
  (SELECT count(*) FROM hackathon_participant)::int AS total_participants,
  (SELECT count(*) FROM event WHERE kind = 'club' AND event_date <= now())::int AS total_events,
  (SELECT count(*) FROM hackathon WHERE status IN ('open', 'in_progress'))::int AS total_hackathons,
  (SELECT count(*) FROM hackathon_event_attendee a WHERE a.checked_in_at >= sqlc.arg(since))::int AS badge_scans_today,
  (SELECT count(*) FROM event_check_in c WHERE c.checked_in_at >= sqlc.arg(since))::int AS door_checkins_today;

-- name: AdminGrowthMembers :many
-- One pass over the member table: the club is a few thousand rows, and the
-- cumulative series has to see everyone who joined before the window anyway.
SELECT created_at, is_active, membership_end_date, bootcamp_member, bootcamp_term FROM member;

-- name: AdminList :many
SELECT
  a.id, a.user_id, a.role, a.permissions, a.is_active, a.expires_at, a.created_at, a.updated_at,
  u.name AS person_name, u.email AS person_email, u.image AS person_image
FROM admin a
JOIN "user" u ON u.id = a.user_id
ORDER BY a.created_at DESC, a.id;

-- name: AdminFindUserByEmail :one
-- lower() on both sides: some older rows kept the casing they were typed in.
-- Served by user_email_lower_unique_idx.
SELECT id, name, email, image FROM "user" WHERE lower(email) = $1;

-- name: AdminRoleOfUser :one
SELECT id, role, is_active, expires_at FROM admin WHERE user_id = $1;

-- name: AdminCreateChecks :one
SELECT
  EXISTS (SELECT 1 FROM "user" u WHERE u.id = $1) AS user_exists,
  EXISTS (SELECT 1 FROM admin a WHERE a.user_id = $1) AS already_admin;

-- name: AdminInsert :one
INSERT INTO admin (user_id, role, permissions, expires_at)
VALUES ($1, $2, $3, $4)
RETURNING *;

-- name: AdminByID :one
SELECT * FROM admin WHERE id = $1;

-- name: AdminSuperAdmins :many
-- Who could still hand the role out is judged by the caller, which knows which
-- of them has a term that has run out.
SELECT * FROM admin WHERE role = 'super_admin' AND is_active;

-- name: AdminUpdate :one
-- A field left NULL is left as it was. clear_expires_at is how a term is made
-- standing again: NULL is also how it is cleared.
-- only_volunteer guards the write itself for non-super-admin callers so a
-- concurrent promotion past volunteer cannot be overwritten or demoted.
UPDATE admin SET
  role = COALESCE(sqlc.narg('role'), role),
  permissions = COALESCE(sqlc.narg('permissions')::text[], permissions),
  is_active = COALESCE(sqlc.narg('is_active'), is_active),
  expires_at = CASE WHEN @clear_expires_at::bool THEN NULL ELSE COALESCE(sqlc.narg('expires_at'), expires_at) END,
  updated_at = @updated_at
WHERE id = @id
  AND (NOT @only_volunteer::bool OR role = 'volunteer')
RETURNING *;

-- name: AdminDelete :execrows
-- only_volunteer guards the delete itself for non-super-admin callers so a
-- concurrent promotion past volunteer cannot be removed.
DELETE FROM admin
WHERE id = @id
  AND (NOT @only_volunteer::bool OR role = 'volunteer');
