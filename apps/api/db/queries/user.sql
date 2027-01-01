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

-- name: UpdateUserNameImage :one
-- A field left NULL is left as it was. Returns the image from before the write,
-- read under the row lock, so two writes at once each see what they replaced.
UPDATE "user" u SET name = COALESCE(sqlc.narg('name'), u.name), image = COALESCE(sqlc.narg('image'), u.image)
FROM (SELECT o.id, o.image FROM "user" o WHERE o.id = sqlc.arg('id') FOR UPDATE) was
WHERE u.id = was.id
RETURNING was.image;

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

-- name: PhotoInlineTotals :one
-- The photos still held in the row as data URIs, for `queryctl move-photos`.
SELECT count(*) AS photos, COALESCE(sum(octet_length(image)), 0)::bigint AS bytes
FROM "user" WHERE image LIKE 'data:image/%';

-- name: PhotoInlineBatch :many
SELECT id, image FROM "user"
WHERE image LIKE 'data:image/%' AND id > sqlc.arg('after')
ORDER BY id
LIMIT sqlc.arg('batch');

-- name: PhotoMove :execrows
-- Only while the row still holds what was uploaded, so a newer photo stays.
UPDATE "user" SET image = sqlc.arg('link') WHERE id = sqlc.arg('id') AND image = sqlc.arg('inline');
