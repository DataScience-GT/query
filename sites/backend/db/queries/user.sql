-- name: PortalContextRows :one
-- One read for the four things the portal asks of a user: the admin row (which
-- may be expired, and the caller judges the term), a judge row, whether they lead
-- a project, and the member row. A user with none of them still gets one row.
SELECT
  a.id AS admin_id, a.role AS admin_role, a.permissions AS admin_permissions, a.expires_at AS admin_expires_at,
  j.id AS judge_id, j.name AS judge_name,
  (pl.id IS NOT NULL)::bool AS is_project_leader,
  m.id AS member_id, m.is_active AS member_is_active, m.membership_end_date AS member_end_date,
  m.member_type, m.renewal_count AS member_renewal_count
FROM (SELECT 1) AS one
LEFT JOIN admin a ON a.user_id = $1 AND a.is_active
LEFT JOIN judge j ON j.id = (
  SELECT id FROM judge WHERE user_id = $1 AND is_active ORDER BY created_at, id LIMIT 1
)
LEFT JOIN project_leader pl ON pl.user_id = $1 AND pl.is_active
LEFT JOIN member m ON m.user_id = $1;

-- name: UpdateUserNameImage :exec
-- A field left NULL is left as it was.
UPDATE "user" SET name = COALESCE(sqlc.narg('name'), name), image = COALESCE(sqlc.narg('image'), image)
WHERE id = $1;

-- name: UpsertProfile :exec
-- A field left NULL is left as it was, except gt_email, which is set (to NULL
-- too) only when set_gt_email says the caller named it: NULL is how it is cleared.
INSERT INTO user_profile (user_id, bio, website, location, gt_email)
VALUES ($1, sqlc.narg('bio'), sqlc.narg('website'), sqlc.narg('location'), sqlc.narg('gt_email'))
ON CONFLICT (user_id) DO UPDATE SET
  bio = COALESCE(EXCLUDED.bio, user_profile.bio),
  website = COALESCE(EXCLUDED.website, user_profile.website),
  location = COALESCE(EXCLUDED.location, user_profile.location),
  gt_email = CASE WHEN sqlc.arg('set_gt_email')::bool THEN EXCLUDED.gt_email ELSE user_profile.gt_email END,
  updated_at = sqlc.arg('now');

-- name: UpdateUserImage :exec
UPDATE "user" SET image = $2 WHERE id = $1;
