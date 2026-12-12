-- name: ResumeMine :one
-- The metadata of a user's resume, never its bytes.
SELECT file_name, size_bytes, uploaded_at FROM member_resume WHERE user_id = $1;

-- name: ResumeAdminList :many
-- One page of the resume book. A paid, unexpired membership is is_active with an
-- end date after now; pattern is a LIKE pattern, or NULL for no search.
SELECT u.id AS user_id, u.name, u.email,
       m.first_name, m.last_name, m.school, m.major, m.graduation_year,
       m.is_active AS is_member_active, m.membership_end_date,
       r.storage_key, r.file_name, r.size_bytes, r.uploaded_at
FROM member_resume r
JOIN "user" u ON u.id = r.user_id
LEFT JOIN member m ON m.user_id = r.user_id
WHERE (NOT sqlc.arg('members_only')::bool OR (m.is_active AND m.membership_end_date > sqlc.arg('now')::pg_catalog.timestamptz))
  AND (sqlc.narg('grad_year')::int IS NULL OR m.graduation_year = sqlc.narg('grad_year'))
  AND (sqlc.narg('pattern')::text IS NULL
       OR u.name ILIKE sqlc.narg('pattern') OR u.email ILIKE sqlc.narg('pattern')
       OR m.first_name ILIKE sqlc.narg('pattern') OR m.last_name ILIKE sqlc.narg('pattern')
       OR m.major ILIKE sqlc.narg('pattern'))
-- Members with no club profile sort after the named ones.
ORDER BY m.last_name ASC NULLS LAST, u.name ASC, r.user_id
LIMIT sqlc.arg('row_limit') OFFSET sqlc.arg('row_offset');

-- name: ResumeAdminCount :one
-- How many ResumeAdminList matches, whatever the page.
SELECT count(*)::int
FROM member_resume r
JOIN "user" u ON u.id = r.user_id
LEFT JOIN member m ON m.user_id = r.user_id
WHERE (NOT sqlc.arg('members_only')::bool OR (m.is_active AND m.membership_end_date > sqlc.arg('now')::pg_catalog.timestamptz))
  AND (sqlc.narg('grad_year')::int IS NULL OR m.graduation_year = sqlc.narg('grad_year'))
  AND (sqlc.narg('pattern')::text IS NULL
       OR u.name ILIKE sqlc.narg('pattern') OR u.email ILIKE sqlc.narg('pattern')
       OR m.first_name ILIKE sqlc.narg('pattern') OR m.last_name ILIKE sqlc.narg('pattern')
       OR m.major ILIKE sqlc.narg('pattern'));

-- name: ResumeBook :many
-- Every resume the filters match, for the ZIP: the same filters and order as
-- ResumeAdminList, with no page. user_ids is a hand-picked set, or NULL for all.
SELECT u.id AS user_id, u.name, u.email,
       m.first_name, m.last_name, m.school, m.major, m.graduation_year,
       m.is_active AS is_member_active, m.membership_end_date,
       r.storage_key
FROM member_resume r
JOIN "user" u ON u.id = r.user_id
LEFT JOIN member m ON m.user_id = r.user_id
WHERE (sqlc.narg('user_ids')::text[] IS NULL OR r.user_id = ANY(sqlc.narg('user_ids')::text[]))
  AND (NOT sqlc.arg('members_only')::bool OR (m.is_active AND m.membership_end_date > sqlc.arg('now')::pg_catalog.timestamptz))
  AND (sqlc.narg('grad_year')::int IS NULL OR m.graduation_year = sqlc.narg('grad_year'))
  AND (sqlc.narg('pattern')::text IS NULL
       OR u.name ILIKE sqlc.narg('pattern') OR u.email ILIKE sqlc.narg('pattern')
       OR m.first_name ILIKE sqlc.narg('pattern') OR m.last_name ILIKE sqlc.narg('pattern')
       OR m.major ILIKE sqlc.narg('pattern'))
ORDER BY m.last_name ASC NULLS LAST, u.name ASC, r.user_id;

-- name: ResumeFile :one
-- Where one person's resume is stored, and the name to file it under.
SELECT r.storage_key, m.first_name, m.last_name, u.name
FROM member_resume r
JOIN "user" u ON u.id = r.user_id
LEFT JOIN member m ON m.user_id = r.user_id
WHERE r.user_id = $1;

-- name: ResumeUpsert :exec
-- One resume per person: a replacement overwrites the row.
INSERT INTO member_resume (user_id, storage_key, file_name, size_bytes)
VALUES ($1, $2, $3, $4)
ON CONFLICT (user_id) DO UPDATE
SET storage_key = EXCLUDED.storage_key, file_name = EXCLUDED.file_name,
    size_bytes = EXCLUDED.size_bytes, uploaded_at = sqlc.arg('now')::pg_catalog.timestamptz;

-- name: ResumeDelete :one
-- Removes the row and says which object it pointed at.
DELETE FROM member_resume WHERE user_id = $1 RETURNING storage_key;
