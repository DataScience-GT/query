-- name: SubteamListOpen :many
-- The partial unique index leaves at most one pending or accepted application
-- per member and subteam, so the join adds no rows.
SELECT s.id, s.name, s.summary, s.description, s.questions, m.status AS my_status
FROM subteam s
LEFT JOIN subteam_application m
  ON m.subteam_id = s.id AND m.user_id = $1 AND m.status IN ('pending', 'accepted')
WHERE s.is_open AND s.archived_at IS NULL
ORDER BY s.name, s.id
LIMIT 60;

-- name: SubteamMyApplications :many
-- A withdrawal is an exit, not a record to carry on the member's page. It stays
-- in the admins' history.
SELECT
  a.id, s.id AS subteam_id, s.name AS subteam_name, s.archived_at AS subteam_archived_at,
  a.status, a.answers, a.note, a.decision_note, a.applied_at, a.decided_at
FROM subteam_application a
JOIN subteam s ON s.id = a.subteam_id
WHERE a.user_id = $1 AND a.status <> 'withdrawn'
ORDER BY a.applied_at DESC, a.id
LIMIT 60;

-- name: SubteamForUpdate :one
-- Locks the row before reading it, so an admin closing or archiving mid-flight is
-- seen and the application does not land anyway.
SELECT * FROM subteam WHERE id = $1 FOR UPDATE;

-- name: SubteamActiveApplication :one
SELECT status FROM subteam_application
WHERE subteam_id = $1 AND user_id = $2 AND status IN ('pending', 'accepted')
LIMIT 1;

-- name: SubteamApplicationInsert :exec
INSERT INTO subteam_application (subteam_id, user_id, answers, note, status)
VALUES ($1, $2, $3, $4, 'pending');

-- name: SubteamApplicationWithdraw :execrows
-- Only the caller's own, and only while nobody has decided on it. Status in the
-- WHERE, so a withdrawal racing an accept cannot undo the decision.
UPDATE subteam_application SET status = 'withdrawn'
WHERE id = $1 AND user_id = $2 AND status = 'pending';

-- name: SubteamAdminList :many
SELECT
  s.*,
  (SELECT count(*) FROM subteam_application a WHERE a.subteam_id = s.id AND a.status = 'pending')::int AS pending,
  (SELECT count(*) FROM subteam_application a WHERE a.subteam_id = s.id AND a.status = 'accepted')::int AS accepted
FROM subteam s
ORDER BY s.name, s.id
LIMIT 200;

-- name: SubteamInsert :one
INSERT INTO subteam (name, summary, description, is_open, questions, created_by_id)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING *;

-- name: SubteamByID :one
SELECT * FROM subteam WHERE id = $1;

-- name: SubteamUpdate :one
-- Every nullable column is written as given, so clearing a summary clears it.
UPDATE subteam
SET name = $2, summary = $3, description = $4, is_open = $5, questions = $6, updated_at = $7
WHERE id = $1
RETURNING *;

-- name: SubteamSetArchived :one
-- Archiving shuts the door, so restoring later does not silently re-open
-- applications nobody decided to re-open.
UPDATE subteam
SET archived_at = $2, is_open = is_open AND NOT sqlc.arg(archived)::bool, updated_at = $3
WHERE id = $1
RETURNING id, archived_at;

-- name: SubteamApplicants :many
-- Oldest first: the queue is worked in the order hands went up. A NULL status or
-- pattern filters nothing.
SELECT a.id, a.user_id, u.name, u.email, a.status, a.answers, a.note, a.decision_note, a.applied_at, a.decided_at
FROM subteam_application a
JOIN "user" u ON u.id = a.user_id
WHERE a.subteam_id = $1
  AND (sqlc.narg(status)::text IS NULL OR a.status = sqlc.narg(status))
  AND (sqlc.narg(pattern)::text IS NULL OR u.name ILIKE sqlc.narg(pattern) OR u.email ILIKE sqlc.narg(pattern))
ORDER BY a.applied_at, a.id
LIMIT 500;

-- name: SubteamStatusCounts :many
-- Unfiltered, so the filter chips can say how many each one holds.
SELECT status, count(*)::int AS total FROM subteam_application WHERE subteam_id = $1 GROUP BY status;

-- name: SubteamRoster :many
SELECT a.id, a.user_id, u.name, u.email, a.decided_at
FROM subteam_application a
JOIN "user" u ON u.id = a.user_id
WHERE a.subteam_id = $1 AND a.status = 'accepted'
ORDER BY u.name, a.id
LIMIT 500;

-- name: SubteamApplicationForDecision :one
SELECT a.user_id, a.status, s.name AS subteam_name, s.archived_at AS subteam_archived_at
FROM subteam_application a
JOIN subteam s ON s.id = a.subteam_id
WHERE a.id = $1;

-- name: SubteamApplicationDecide :execrows
-- Status in the WHERE too: two admins deciding at once both pass the read, and
-- only one of them may apply, and send one email.
UPDATE subteam_application
SET status = $2, decided_at = $3, decided_by_id = $4, decision_note = $5
WHERE id = $1 AND status = 'pending';

-- name: SubteamRemoveMember :execrows
-- A status, not a delete, so the record of having been on the subteam stays.
UPDATE subteam_application
SET status = 'removed', decided_at = $2, decided_by_id = $3, decision_note = $4
WHERE id = $1 AND status = 'accepted';
