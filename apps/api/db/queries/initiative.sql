-- name: InitiativeListMine :many
-- Proposals and declines live in the member's own list and the admin review
-- queue; this is for initiatives that exist. Staff ($1) see every leader's.
SELECT
  i.id, i.title, i.summary, i.description, i.commitment, i.status, i.max_members,
  i.archived_at, i.leader_user_id, u.name AS leader_name, i.created_at,
  (SELECT count(*) FROM initiative_application a WHERE a.initiative_id = i.id AND a.status = 'pending' AND i.archived_at IS NULL)::int AS pending,
  (SELECT count(*) FROM initiative_application a WHERE a.initiative_id = i.id AND a.status = 'accepted')::int AS accepted
FROM initiative i
JOIN "user" u ON u.id = i.leader_user_id
WHERE i.status IN ('draft', 'open', 'closed')
  AND (sqlc.arg(every)::bool OR i.leader_user_id = sqlc.arg(user_id)::text)
ORDER BY i.created_at DESC, i.id
LIMIT 200;

-- name: InitiativeByID :one
SELECT * FROM initiative WHERE id = $1;

-- name: InitiativeForUpdate :one
-- Locks the row before reading it, so every guard sees it as it is now: a leader
-- closing, archiving or lowering the cap mid-flight is seen, and decisions on
-- one initiative are serialised, which is what makes a cap with one seat left
-- hold. A missing id locks nothing.
SELECT * FROM initiative WHERE id = $1 FOR UPDATE;

-- name: InitiativeApplicants :many
-- Oldest first: a leader works the queue in the order hands went up.
SELECT a.user_id, u.name, u.email, u.image, a.status, a.pitch, a.resume_file_name, a.applied_at, a.decided_at
FROM initiative_application a
JOIN "user" u ON u.id = a.user_id
WHERE a.initiative_id = $1
ORDER BY a.applied_at, a.id;

-- name: InitiativeApplicantResume :one
SELECT resume_file_name, resume_data, resume_key
FROM initiative_application
WHERE initiative_id = $1 AND user_id = $2
LIMIT 1;

-- name: InitiativeInsert :one
INSERT INTO initiative (leader_user_id, title, summary, description, commitment, max_members, status)
VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING *;

-- name: InitiativeUpdate :one
-- Every nullable column is written as given, so clearing a summary clears it.
UPDATE initiative
SET title = $2, summary = $3, description = $4, commitment = $5, max_members = $6, updated_at = $7
WHERE id = $1
RETURNING *;

-- name: InitiativeSetStatus :one
UPDATE initiative SET status = $2, updated_at = $3 WHERE id = $1
RETURNING id, status;

-- name: InitiativeSetArchived :one
UPDATE initiative SET archived_at = $2, status = $3, updated_at = $4 WHERE id = $1
RETURNING id, archived_at;

-- name: InitiativeLockApplicant :exec
-- Serialises one person's applications until the transaction ends. Transaction
-- level, so it is safe behind a pooler.
SELECT pg_advisory_xact_lock(hashtextextended(sqlc.arg(key)::text, 0));

-- name: InitiativeActiveApplications :one
-- What counts against a person's limit. Exact because every new application
-- takes InitiativeLockApplicant before counting.
SELECT count(*)::int FROM initiative_application a
JOIN initiative i ON i.id = a.initiative_id
WHERE a.user_id = $1 AND a.status IN ('pending', 'accepted') AND i.archived_at IS NULL;

-- name: InitiativeApplicationFor :one
-- Locked, so the resume key read here is the one a re-application replaces.
SELECT id, status, resume_key FROM initiative_application WHERE initiative_id = $1 AND user_id = $2 FOR UPDATE;

-- name: InitiativeAcceptedSeats :one
-- Exact because every writer locks the initiative row before counting.
SELECT count(*)::int FROM initiative_application WHERE initiative_id = $1 AND status = 'accepted';

-- name: InitiativeApplicationDecide :execrows
-- A withdrawal that lands after the application was read stands.
UPDATE initiative_application SET status = $2, decided_at = $3, decided_by_id = $4
WHERE id = $1 AND status <> 'withdrawn';

-- name: InitiativeMemberActive :one
-- Applying is a member benefit, so it needs an unlapsed membership. Keyed on the
-- person alone, not on an edition.
SELECT EXISTS (SELECT 1 FROM member WHERE user_id = $1 AND is_active AND membership_end_date > now());

-- name: InitiativeListOpen :many
SELECT
  i.id, i.title, i.summary, i.description, i.commitment, i.status, i.max_members,
  i.archived_at, u.name AS leader_name, u.image AS leader_image,
  (SELECT count(*) FROM initiative_application a WHERE a.initiative_id = i.id AND a.status = 'accepted')::int AS accepted,
  m.status AS my_status
FROM initiative i
JOIN "user" u ON u.id = i.leader_user_id
LEFT JOIN initiative_application m ON m.initiative_id = i.id AND m.user_id = $1
WHERE i.status = 'open' AND i.archived_at IS NULL AND i.leader_user_id <> $1
ORDER BY i.title, i.id
LIMIT 60;

-- name: InitiativeMyApplications :many
-- A withdrawal is an exit, not a record to carry forever.
SELECT
  i.id, i.title, i.summary, i.status, i.max_members, i.archived_at,
  u.name AS leader_name, u.email AS leader_email,
  a.status AS my_status, a.applied_at, a.decided_at
FROM initiative_application a
JOIN initiative i ON i.id = a.initiative_id
JOIN "user" u ON u.id = i.leader_user_id
WHERE a.user_id = $1 AND a.status <> 'withdrawn'
ORDER BY a.applied_at DESC, a.id
LIMIT 60;

-- name: InitiativeApplicationReapply :exec
-- Re-applying reuses the row the unique index already holds and clears the stale
-- decision with it. A resume left out keeps the one on file. A new one is in
-- the bucket, so any older copy in the row goes.
UPDATE initiative_application
SET status = 'pending',
    pitch = $2,
    resume_file_name = COALESCE(sqlc.narg(resume_file_name), resume_file_name),
    resume_key = COALESCE(sqlc.narg(resume_key), resume_key),
    resume_data = CASE WHEN sqlc.narg(resume_key)::text IS NULL THEN resume_data END,
    resume_uploaded_at = COALESCE(sqlc.narg(resume_uploaded_at), resume_uploaded_at),
    applied_at = $3,
    decided_at = NULL,
    decided_by_id = NULL,
    withdrawn_at = NULL
WHERE id = $1;

-- name: InitiativeApplicationInsert :exec
INSERT INTO initiative_application (initiative_id, user_id, pitch, resume_file_name, resume_key, resume_uploaded_at, status)
VALUES ($1, $2, $3, $4, $5, $6, 'pending');

-- name: InitiativeApplicationWithdraw :execrows
-- A repeat call is a genuine no-op. A rejection stands: withdrawing it would
-- let them apply again. withdrawn_at is what the daily cleanup counts a
-- resume's year from.
UPDATE initiative_application
SET status = 'withdrawn', decided_at = NULL, decided_by_id = NULL, withdrawn_at = now()
WHERE initiative_id = $1 AND user_id = $2 AND status IN ('pending', 'accepted');

-- name: InitiativeProposedCount :one
SELECT count(*)::int FROM initiative WHERE leader_user_id = $1 AND status = 'proposed';

-- name: InitiativeMyProposals :many
SELECT id, title, summary, description, commitment, status, max_members, archived_at, reviewed_at, review_note, created_at
FROM initiative
WHERE leader_user_id = $1
ORDER BY created_at DESC, id
LIMIT 40;

-- name: InitiativeWithdrawProposal :execrows
-- Only while it is still untouched. Once approved it is a real initiative with
-- applicants, and archiving is the way out.
DELETE FROM initiative WHERE id = $1 AND leader_user_id = $2 AND status = 'proposed';

-- name: InitiativeListProposals :many
-- Oldest first: proposals are answered in order.
SELECT
  i.id, i.title, i.summary, i.description, i.commitment, i.max_members, i.status, i.created_at,
  i.leader_user_id AS proposer_id, u.name AS proposer_name, u.email AS proposer_email
FROM initiative i
JOIN "user" u ON u.id = i.leader_user_id
WHERE i.status = 'proposed'
ORDER BY i.created_at, i.id
LIMIT 100;

-- name: InitiativeReview :one
-- Status in the WHERE too: two admins deciding at once both pass the read, and
-- only one of them may apply.
UPDATE initiative
SET status = $2, reviewed_at = $3, reviewed_by_id = $4, review_note = $5, updated_at = $3
WHERE id = $1 AND status = 'proposed'
RETURNING id;

-- name: InitiativeLeaderByUser :one
SELECT * FROM project_leader WHERE user_id = $1;

-- name: InitiativeLeaderSetActive :exec
UPDATE project_leader SET is_active = $2, updated_at = $3 WHERE id = $1;

-- name: InitiativeLeaderInsert :exec
INSERT INTO project_leader (user_id, is_active, appointed_by) VALUES ($1, true, $2);

-- name: InitiativeListLeaders :many
SELECT pl.id, pl.user_id, u.name, u.email, u.image, pl.is_active, pl.created_at
FROM project_leader pl
JOIN "user" u ON u.id = pl.user_id
ORDER BY u.email, pl.id
LIMIT 200;

-- name: InitiativeResumesInRows :one
-- What `queryctl move-project-resumes` still has to move.
SELECT count(*), COALESCE(sum(octet_length(resume_data)), 0)::bigint AS bytes
FROM initiative_application
WHERE resume_data IS NOT NULL;

-- name: InitiativeResumeBatch :many
SELECT id, resume_data, resume_key
FROM initiative_application
WHERE resume_data IS NOT NULL AND id > sqlc.arg(after)::uuid
ORDER BY id
LIMIT sqlc.arg(batch)::int;

-- name: InitiativeResumeMoved :execrows
-- Only while the row still holds the resume that was uploaded.
UPDATE initiative_application
SET resume_key = sqlc.arg(key)::text, resume_data = NULL
WHERE id = sqlc.arg(id) AND resume_data = sqlc.arg(data)::text;
