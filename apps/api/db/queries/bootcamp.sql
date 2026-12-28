-- name: MemberBootcampTerm :one
SELECT bootcamp_term FROM member WHERE user_id = $1;

-- name: BootcampSessions :many
-- The sessions of one bootcamp, in the order they are taught. A session whose
-- date was cleared keeps its term and loses its week.
SELECT id, bootcamp_week AS week, title, description, location, event_date, check_in_enabled
FROM event
WHERE bootcamp_term = $1 AND bootcamp_week IS NOT NULL
ORDER BY bootcamp_week;

-- name: AdminBootcampSessions :many
-- Staff only: carries the door QR code, which a member-facing read must never.
SELECT id, bootcamp_week AS week, title, description, location, event_date, check_in_enabled,
  qr_code, max_check_ins,
  (SELECT count(*) FROM event_check_in c WHERE c.event_id = event.id)::int AS current_check_ins
FROM event
WHERE bootcamp_term = $1 AND bootcamp_week IS NOT NULL
ORDER BY bootcamp_week;

-- name: UserCheckInsAmong :many
SELECT event_id FROM event_check_in WHERE user_id = $1 AND event_id = ANY(sqlc.arg('event_ids')::uuid[]);

-- name: SessionCheckIns :many
SELECT event_id, user_id FROM event_check_in WHERE event_id = ANY($1::uuid[]);

-- name: WorkshopsForTerm :many
-- Workshop metadata joined to an optional meeting date by term and week.
SELECT sqlc.embed(w), e.event_date AS session_date, e.location AS session_location
FROM bootcamp_workshop w
LEFT JOIN event e ON e.bootcamp_term = w.term AND e.bootcamp_week = w.week
WHERE w.term = $1 AND (NOT sqlc.arg('published_only')::bool OR w.is_published)
ORDER BY w.week;

-- name: BootcampRan :one
-- Whether any workshop or event has this term.
SELECT (
  EXISTS (SELECT 1 FROM bootcamp_workshop WHERE term = $1)
  OR EXISTS (SELECT 1 FROM event WHERE bootcamp_term = $1)
)::bool;

-- name: CreateWorkshop :one
INSERT INTO bootcamp_workshop (term, week, title, recording_url)
VALUES ($1, $2, $3, sqlc.narg('recording_url'))
RETURNING *;

-- name: UpdateWorkshop :one
-- A field left NULL is left as it was, except the recording, which is set (to
-- NULL too) only when set_recording_url says the caller named it.
UPDATE bootcamp_workshop SET
  title = COALESCE(sqlc.narg('title'), title),
  recording_url = CASE WHEN sqlc.arg('set_recording_url')::bool THEN sqlc.narg('recording_url')::text ELSE recording_url END,
  updated_at = sqlc.arg('now')
WHERE id = sqlc.arg('id')
RETURNING *;

-- name: SetPublished :one
UPDATE bootcamp_workshop SET is_published = $2, updated_at = $3 WHERE id = $1 RETURNING *;

-- name: WorkshopByID :one
SELECT * FROM bootcamp_workshop WHERE id = $1;

-- name: DetachBootcampSession :one
-- The event keeps its QR code, check-ins and term; only its week goes, so the
-- row does not turn into a club event.
UPDATE event SET bootcamp_week = NULL, bootcamp_only = false, updated_at = $3
WHERE bootcamp_week = $1 AND bootcamp_term = $2
RETURNING *;

-- name: RenameBootcampSession :exec
UPDATE event SET title = $1, updated_at = $2 WHERE bootcamp_term = $3 AND bootcamp_week = $4;

-- name: UpsertBootcampSession :one
-- The QR code is insert-only, so printed signs survive a reschedule. The room is
-- written only when set_location says the caller named it.
INSERT INTO event (title, location, event_date, qr_code, created_by_id, bootcamp_week, bootcamp_term, bootcamp_only)
VALUES (sqlc.arg('title'), sqlc.narg('location'), sqlc.arg('event_date'), gen_random_uuid()::text, sqlc.arg('created_by_id'), sqlc.arg('week'), sqlc.arg('term'), true)
ON CONFLICT (bootcamp_week, bootcamp_term) DO UPDATE SET
  location = CASE WHEN sqlc.arg('set_location')::bool THEN EXCLUDED.location ELSE event.location END,
  event_date = EXCLUDED.event_date,
  bootcamp_only = true,
  updated_at = sqlc.arg('now')
RETURNING *;

-- name: BootcampRoster :many
-- A member has one bootcamp_term, so adding a later one would drop them from an
-- earlier grid: whoever checked in at one of its sessions is listed too.
SELECT m.user_id, m.first_name, m.last_name, u.email, m.school
FROM member m
JOIN "user" u ON u.id = m.user_id
WHERE m.bootcamp_term = $1
  OR EXISTS (SELECT 1 FROM event_check_in c JOIN event e ON e.id = c.event_id
    WHERE c.user_id = m.user_id AND e.bootcamp_term = $1 AND e.bootcamp_week IS NOT NULL)
ORDER BY m.last_name, m.first_name;

-- name: EventBootcampTerms :many
SELECT DISTINCT bootcamp_term FROM event WHERE bootcamp_term IS NOT NULL ORDER BY bootcamp_term DESC;

-- name: WorkshopTerms :many
SELECT DISTINCT term FROM bootcamp_workshop ORDER BY term DESC;

-- name: SetWorkshopFile :one
-- Stores the file of one kind (materials or solution), or clears it when the key,
-- name and size are NULL.
UPDATE bootcamp_workshop SET
  materials_key = CASE WHEN sqlc.arg('kind')::text = 'materials' THEN sqlc.narg('key')::text ELSE materials_key END,
  materials_file_name = CASE WHEN sqlc.arg('kind')::text = 'materials' THEN sqlc.narg('file_name')::text ELSE materials_file_name END,
  materials_size_bytes = CASE WHEN sqlc.arg('kind')::text = 'materials' THEN sqlc.narg('size_bytes')::int ELSE materials_size_bytes END,
  solution_key = CASE WHEN sqlc.arg('kind')::text = 'solution' THEN sqlc.narg('key')::text ELSE solution_key END,
  solution_file_name = CASE WHEN sqlc.arg('kind')::text = 'solution' THEN sqlc.narg('file_name')::text ELSE solution_file_name END,
  solution_size_bytes = CASE WHEN sqlc.arg('kind')::text = 'solution' THEN sqlc.narg('size_bytes')::int ELSE solution_size_bytes END,
  updated_at = sqlc.arg('now')
WHERE id = sqlc.arg('id')
RETURNING id;

-- name: DeleteWorkshop :one
DELETE FROM bootcamp_workshop WHERE id = $1 RETURNING id;
