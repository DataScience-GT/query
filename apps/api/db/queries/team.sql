-- name: TeamHackathon :one
SELECT * FROM hackathon WHERE id = $1;

-- name: TeamParticipant :one
SELECT * FROM hackathon_participant WHERE hackathon_id = $1 AND user_id = $2;

-- name: TeamInHackathon :one
SELECT * FROM hackathon_team WHERE id = $1 AND hackathon_id = $2;

-- name: TeamLock :one
-- Joiners, leavers and the disband take this row lock, so two joiners cannot
-- both count the last seat as free, and a join in flight finds the team or finds
-- it gone. Roster size is the participant rows below it, never a counter.
SELECT * FROM hackathon_team WHERE id = $1 AND hackathon_id = $2 FOR UPDATE;

-- name: TeamCountMembers :one
SELECT count(*)::int FROM hackathon_participant WHERE team_id = sqlc.arg('team_id')::uuid;

-- name: TeamInsert :one
INSERT INTO hackathon_team (hackathon_id, name, description, captain_id, max_members)
VALUES ($1, $2, sqlc.narg('description'), $3, $4)
RETURNING *;

-- name: TeamClaimSeat :execrows
-- team_id IS NULL carries the caller's read into the write, so a racing join
-- loses here instead of moving the user off the team it seated. The status is
-- repeated for a rejection that lands after the read.
UPDATE hackathon_participant SET team_id = sqlc.arg('team_id')::uuid
WHERE id = $1 AND team_id IS NULL AND registration_status IN ('approved', 'checked_in');

-- name: TeamGiveUpSeat :exec
-- A second Leave matches no row and is a no-op.
UPDATE hackathon_participant SET team_id = NULL WHERE id = $1 AND team_id = sqlc.arg('team_id')::uuid;

-- name: TeamProject :one
SELECT * FROM hackathon_project WHERE hackathon_id = $1 AND team_id = sqlc.arg('team_id')::uuid;

-- name: TeamSoloProject :one
SELECT * FROM hackathon_project WHERE hackathon_id = $1 AND team_id IS NULL AND submitted_by_id = $2;

-- name: TeamDeleteProjects :exec
DELETE FROM hackathon_project WHERE team_id = sqlc.arg('team_id')::uuid;

-- name: TeamDelete :exec
DELETE FROM hackathon_team WHERE id = $1;

-- name: TeamSetOpen :exec
UPDATE hackathon_team SET is_open = sqlc.arg('is_open')::bool, updated_at = sqlc.arg('now')::pg_catalog.timestamptz WHERE id = $1;

-- name: TeamHasLiveEntry :one
SELECT EXISTS (SELECT 1 FROM judging_entry WHERE source_project_id = sqlc.arg('project_id')::uuid AND deleted_at IS NULL);

-- name: TeamHasPulledEntry :one
-- A removed judging entry is how an organiser's pull from judging shows: a team
-- can only withdraw before judging has the project.
SELECT EXISTS (SELECT 1 FROM judging_entry WHERE source_project_id = sqlc.arg('project_id')::uuid AND deleted_at IS NOT NULL);

-- name: TeamInsertProject :one
INSERT INTO hackathon_project (
  hackathon_id, team_id, submitted_by_id, name, description, technologies, tracks, challenges,
  is_create_x, github_url, demo_url, video_url, status, submitted_at
) VALUES (
  $1, sqlc.narg('team_id'), sqlc.arg('submitted_by_id')::uuid, $2, $3, $4, $5, $6, sqlc.arg('is_create_x')::bool,
  sqlc.narg('github_url'), sqlc.narg('demo_url'), sqlc.narg('video_url'), 'submitted', sqlc.arg('submitted_at')::pg_catalog.timestamptz
)
RETURNING *;

-- name: TeamUpdateProject :one
-- A link left empty stays as it was. The status only ever moves forward: writing
-- "submitted" unconditionally let a team editing a demo link after promotion
-- knock their project out of "judging", which re-opened the withdraw guard.
UPDATE hackathon_project SET
  name = $2, description = $3, technologies = $4, tracks = $5, challenges = $6, is_create_x = sqlc.arg('is_create_x')::bool,
  github_url = COALESCE(sqlc.narg('github_url'), github_url),
  demo_url = COALESCE(sqlc.narg('demo_url'), demo_url),
  video_url = COALESCE(sqlc.narg('video_url'), video_url),
  status = CASE WHEN status IN ('judging', 'winner') THEN status ELSE 'submitted' END,
  submitted_at = sqlc.arg('submitted_at')::pg_catalog.timestamptz
WHERE id = $1
RETURNING *;

-- name: TeamSetSubmitted :exec
UPDATE hackathon_participant SET has_submitted_project = sqlc.arg('submitted')::bool WHERE id = $1;

-- name: TeamWithdrawProject :exec
UPDATE hackathon_project SET status = 'draft', submitted_at = NULL WHERE id = $1;

-- name: TeamList :many
SELECT sqlc.embed(t), c.name AS captain_name, c.image AS captain_image
FROM hackathon_team t
JOIN "user" c ON c.id = t.captain_id
WHERE t.hackathon_id = $1
ORDER BY t.created_at DESC;

-- name: TeamRoster :many
SELECT p.team_id, p.user_id, u.name AS user_name, u.image AS user_image, p.school AS user_school
FROM hackathon_participant p
JOIN "user" u ON u.id = p.user_id
WHERE p.hackathon_id = $1 AND p.team_id IS NOT NULL
ORDER BY p.registered_at, p.id;

-- name: TeamMyProjects :many
-- One round trip: the caller's team ids and solo registrations are subqueries,
-- not a read of their own first. A caller with no registration matches nothing.
SELECT sqlc.embed(p), t.id AS team_ref_id, t.name AS team_ref_name
FROM hackathon_project p
LEFT JOIN hackathon_team t ON t.id = p.team_id
WHERE p.team_id IN (SELECT hp.team_id FROM hackathon_participant hp WHERE hp.user_id = $1 AND hp.team_id IS NOT NULL)
  OR (p.team_id IS NULL AND p.submitted_by_id IN (SELECT hp.id FROM hackathon_participant hp WHERE hp.user_id = $1 AND hp.team_id IS NULL))
ORDER BY p.submitted_at DESC;

-- name: TeamLockOfParticipants :many
-- The teams these participants sit on, locked in id order, before a write that
-- rejects them.
SELECT id FROM hackathon_team
WHERE id IN (SELECT team_id FROM hackathon_participant WHERE id = ANY(sqlc.arg('ids')::uuid[]))
ORDER BY id
FOR UPDATE;

-- name: TeamLockOfEmail :many
-- The same for a ban, which rejects by address.
SELECT id FROM hackathon_team
WHERE id IN (
  SELECT p.team_id FROM hackathon_participant p
  JOIN "user" u ON u.id = p.user_id
  WHERE lower(u.email) = sqlc.arg('email')::text)
ORDER BY id
FOR UPDATE;

-- name: TeamRejectedSeats :many
SELECT id, user_id, hackathon_id, team_id
FROM hackathon_participant
WHERE id = ANY(sqlc.arg('ids')::uuid[]) AND registration_status = 'rejected' AND team_id IS NOT NULL
ORDER BY team_id, id;

-- name: TeamNextCaptain :one
-- Whoever registered first of those still seated. A rejected person who kept a
-- seat comes last.
SELECT user_id FROM hackathon_participant
WHERE team_id = sqlc.arg('team_id')::uuid
ORDER BY registration_status = 'rejected', registered_at, id
LIMIT 1;

-- name: TeamSetCaptain :exec
UPDATE hackathon_team SET captain_id = sqlc.arg('captain_id'), updated_at = sqlc.arg('now')::pg_catalog.timestamptz WHERE id = $1;
