-- Challenges, the Devpost and portal import, the late-push repo check and the
-- judging resets. Every name starts with Intake so it never meets another file's.

-- name: IntakeSetupLock :one
-- What freezes the shape of judging: a saved schedule, a score or a score in progress.
SELECT
  EXISTS (SELECT 1 FROM judging_schedule s WHERE s.hackathon_id = $1) AS schedule_saved,
  EXISTS (SELECT 1 FROM judging_evaluation e WHERE e.hackathon_id = $1) AS has_evaluation,
  EXISTS (SELECT 1 FROM judging_evaluation_draft d WHERE d.hackathon_id = $1) AS has_draft;

-- name: IntakeChallenges :many
-- The edition's challenges in display order.
SELECT * FROM judging_challenge
WHERE hackathon_id = $1
ORDER BY display_order, created_at, id;

-- name: IntakeStarterGroupsInsert :exec
-- General and MLH Challenges. The MLH group collects MLH labels unless an
-- organiser's group already does (a null match).
INSERT INTO judging_challenge (hackathon_id, label, is_group, is_general, mode, import_label_match, display_order)
VALUES
  (sqlc.arg(hackathon_id), 'General', true, true, 'scheduled', NULL, 0),
  (sqlc.arg(hackathon_id), 'MLH Challenges', true, false, 'unscheduled', sqlc.narg(mlh_match), 1)
ON CONFLICT DO NOTHING;

-- name: IntakeGroupsInitialized :exec
UPDATE judging_config
SET groups_initialized_at = sqlc.arg(now)::pg_catalog.timestamptz, updated_at = sqlc.arg(now)::pg_catalog.timestamptz
WHERE hackathon_id = sqlc.arg(hackathon_id);

-- name: IntakeChallengeInsert :one
INSERT INTO judging_challenge (hackathon_id, label, parent_id)
VALUES ($1, $2, $3)
RETURNING id, label;

-- name: IntakeDerivedDelete :exec
-- The derived memberships of some entries, or of every entry when entry_ids is null.
DELETE FROM judging_entry_challenge
WHERE hackathon_id = sqlc.arg(hackathon_id) AND NOT is_opt_in
  AND (sqlc.narg(entry_ids)::uuid[] IS NULL OR entry_id = ANY(sqlc.narg(entry_ids)::uuid[]));

-- name: IntakeOptIns :many
SELECT entry_id, challenge_id FROM judging_entry_challenge
WHERE hackathon_id = sqlc.arg(hackathon_id)
  AND (sqlc.narg(entry_ids)::uuid[] IS NULL OR entry_id = ANY(sqlc.narg(entry_ids)::uuid[]));

-- name: IntakeEntryIDs :many
SELECT id FROM judging_entry WHERE hackathon_id = $1;

-- name: IntakeNewIDs :many
SELECT gen_random_uuid()::text FROM generate_series(1, sqlc.arg(n)::bigint);

-- name: IntakeActiveChallengeRooms :many
-- Every active room that judges a plain challenge.
SELECT r.name, r.challenge_id, c.label
FROM judging_room r
JOIN judging_challenge c ON c.id = r.challenge_id
WHERE r.hackathon_id = $1 AND r.archived_at IS NULL AND NOT c.is_group;

-- name: IntakePortalChallengeIDs :many
SELECT DISTINCT ec.challenge_id
FROM judging_entry_challenge ec
JOIN judging_entry e ON e.id = ec.entry_id
WHERE e.hackathon_id = $1 AND e.source = 'portal' AND e.deleted_at IS NULL;

-- name: IntakeDevpostEntriesDelete :execrows
DELETE FROM judging_entry WHERE hackathon_id = $1 AND source = 'devpost';

-- name: IntakeDevpostMarks :many
-- What an organiser decided about Devpost projects, read before a replace deletes them.
SELECT submission_url, deleted_at, deleted_by_id, prize_ineligible_at, prize_ineligible_by_id
FROM judging_entry
WHERE hackathon_id = $1 AND source = 'devpost' AND submission_url IS NOT NULL
  AND (deleted_at IS NOT NULL OR prize_ineligible_at IS NOT NULL);

-- name: IntakeDevpostMarkRestore :exec
UPDATE judging_entry
SET deleted_at = sqlc.narg(deleted_at)::pg_catalog.timestamptz, deleted_by_id = sqlc.narg(deleted_by_id),
    prize_ineligible_at = sqlc.narg(prize_ineligible_at)::pg_catalog.timestamptz, prize_ineligible_by_id = sqlc.narg(prize_ineligible_by_id)
WHERE hackathon_id = sqlc.arg(hackathon_id) AND source = 'devpost' AND submission_url = sqlc.arg(submission_url)::text;

-- name: IntakeKnownSubmissionURLs :many
-- Removed entries keep their URL, so an organiser's removal survives a re-import.
SELECT submission_url FROM judging_entry WHERE hackathon_id = $1 AND submission_url IS NOT NULL;

-- name: IntakePromotableProjects :many
SELECT id, team_id, submitted_by_id, name, description, technologies, tracks, challenges, is_create_x,
       github_url, demo_url, video_url, slides, submitted_at, created_at
FROM hackathon_project
WHERE hackathon_id = $1 AND status IN ('submitted', 'judging', 'winner') AND withdrawn_by_admin_at IS NULL
ORDER BY created_at, id;

-- name: IntakePromotedProjectIDs :many
SELECT source_project_id FROM judging_entry WHERE hackathon_id = $1 AND source_project_id IS NOT NULL;

-- name: IntakeTeamPeople :many
-- The people on some teams, and these submitters.
SELECT p.id, p.user_id, p.team_id, p.first_name, p.last_name, p.school, u.name AS account_name, u.email
FROM hackathon_participant p
JOIN "user" u ON u.id = p.user_id
WHERE p.hackathon_id = sqlc.arg(hackathon_id)
  AND (p.team_id = ANY(sqlc.arg(team_ids)::uuid[]) OR p.id = ANY(sqlc.arg(participant_ids)::uuid[]));

-- name: IntakeLinkedUserIDs :many
SELECT user_id FROM judging_entry_member WHERE hackathon_id = $1 AND user_id IS NOT NULL;

-- name: IntakeRepoGrace :one
SELECT repo_check_grace_minutes FROM judging_config WHERE hackathon_id = $1;

-- name: IntakeHackathonBase :one
-- The hackathon clock's zero: hacking starts, else the event does.
SELECT COALESCE(hacking_start_time, start_date)::pg_catalog.timestamptz AS base FROM hackathon WHERE id = $1;

-- name: IntakeRepoCheckEntries :many
SELECT e.id, e.deleted_at, e.demo_links, p.github_url
FROM judging_entry e
LEFT JOIN hackathon_project p ON p.id = e.source_project_id
WHERE e.hackathon_id = $1;

-- name: IntakeRepoChecks :many
SELECT * FROM judging_repo_check WHERE hackathon_id = $1;

-- name: IntakeRepoCheckByEntry :one
SELECT * FROM judging_repo_check WHERE entry_id = $1;

-- name: IntakeRepoCheckUpsert :exec
INSERT INTO judging_repo_check (
  entry_id, hackathon_id, repo_owner, repo_name, outcome, pushed_at, evidence, checked_at, decision,
  decided_by_id, decided_at, note, removed_entry, removed_deleted_at, repos, last_outcome
) VALUES (
  $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16
)
ON CONFLICT (entry_id) DO UPDATE SET
  repo_owner = EXCLUDED.repo_owner, repo_name = EXCLUDED.repo_name, outcome = EXCLUDED.outcome,
  pushed_at = EXCLUDED.pushed_at, evidence = EXCLUDED.evidence, checked_at = EXCLUDED.checked_at,
  decision = EXCLUDED.decision, decided_by_id = EXCLUDED.decided_by_id, decided_at = EXCLUDED.decided_at,
  note = EXCLUDED.note, removed_entry = EXCLUDED.removed_entry, removed_deleted_at = EXCLUDED.removed_deleted_at,
  repos = EXCLUDED.repos, last_outcome = EXCLUDED.last_outcome;

-- name: IntakeRepoCheckClaim :execrows
-- Starts a run: no row updated means it is off, judging is not open, or another
-- instance claimed the interval.
UPDATE judging_config
SET repo_check_last_run_at = sqlc.arg(now)::pg_catalog.timestamptz
WHERE hackathon_id = sqlc.arg(hackathon_id)
  AND repo_check_enabled
  AND state = 'open'
  AND (repo_check_last_run_at IS NULL OR repo_check_last_run_at < sqlc.arg(before)::pg_catalog.timestamptz);

-- name: IntakeRepoChecksDropPending :exec
-- Flags nobody decided were worked out with the old grace; decided ones, and ones
-- whose project is out, stay.
DELETE FROM judging_repo_check
WHERE hackathon_id = $1 AND decision = 'pending' AND NOT removed_entry;

-- name: IntakeRepoCheckConfigure :exec
-- A null argument leaves the setting as it is. The next poll runs the check at once.
UPDATE judging_config
SET repo_check_enabled = COALESCE(sqlc.narg(enabled)::boolean, repo_check_enabled),
    repo_check_grace_minutes = COALESCE(sqlc.narg(grace_minutes)::int, repo_check_grace_minutes),
    repo_check_last_run_at = NULL,
    updated_at = sqlc.arg(now)::pg_catalog.timestamptz
WHERE hackathon_id = sqlc.arg(hackathon_id);

-- name: IntakeRepoCheckDecide :exec
UPDATE judging_repo_check
SET decision = sqlc.arg(decision), decided_by_id = sqlc.arg(decided_by_id), decided_at = sqlc.arg(decided_at)::pg_catalog.timestamptz,
    note = sqlc.narg(note), removed_entry = sqlc.arg(removed_entry), removed_deleted_at = sqlc.narg(removed_deleted_at)::pg_catalog.timestamptz
WHERE entry_id = sqlc.arg(entry_id) AND hackathon_id = sqlc.arg(hackathon_id);

-- name: IntakeEntryHackathon :one
SELECT hackathon_id FROM judging_entry WHERE id = $1;

-- name: IntakeEntry :one
SELECT * FROM judging_entry WHERE id = $1;

-- name: IntakeEntryRemove :exec
UPDATE judging_entry
SET deleted_at = sqlc.arg(now)::pg_catalog.timestamptz, deleted_by_id = sqlc.arg(user_id), updated_at = sqlc.arg(now)::pg_catalog.timestamptz
WHERE id = sqlc.arg(id);

-- name: IntakeEntryRestore :exec
UPDATE judging_entry
SET deleted_at = NULL, deleted_by_id = NULL, updated_at = sqlc.arg(now)::pg_catalog.timestamptz
WHERE id = sqlc.arg(id);

-- name: IntakeProjectStanding :one
SELECT status, withdrawn_by_admin_at FROM hackathon_project WHERE id = $1;

-- name: IntakeRoomHackathon :one
SELECT hackathon_id FROM judging_room WHERE id = $1;

-- name: IntakeRoom :one
SELECT * FROM judging_room WHERE id = $1;

-- name: IntakeRoomsByID :many
SELECT * FROM judging_room WHERE hackathon_id = sqlc.arg(hackathon_id) AND id = ANY(sqlc.arg(room_ids)::uuid[]) ORDER BY id;

-- name: IntakeAnnouncementsClear :exec
UPDATE judging_announcement SET cleared_at = sqlc.arg(now)::pg_catalog.timestamptz
WHERE room_id = sqlc.arg(room_id) AND cleared_at IS NULL;

-- name: IntakeRoomArchive :one
UPDATE judging_room SET archived_at = sqlc.arg(now)::pg_catalog.timestamptz WHERE id = sqlc.arg(id) RETURNING *;

-- name: IntakeHasRooms :one
SELECT EXISTS (SELECT 1 FROM judging_room WHERE hackathon_id = $1);

-- name: IntakeDropEvaluationDrafts :execrows
DELETE FROM judging_evaluation_draft WHERE hackathon_id = $1;

-- name: IntakeDropEvaluations :execrows
DELETE FROM judging_evaluation WHERE hackathon_id = $1;

-- name: IntakeDropPlacements :execrows
DELETE FROM judging_placement WHERE hackathon_id = $1;

-- name: IntakeClearFirstResult :exec
UPDATE judging_schedule SET first_result_at = NULL WHERE hackathon_id = $1;

-- name: IntakeDropSchedules :execrows
DELETE FROM judging_schedule WHERE hackathon_id = $1;

-- name: IntakeDropEntries :execrows
DELETE FROM judging_entry WHERE hackathon_id = $1;

-- name: IntakeDropPlainChallenges :execrows
DELETE FROM judging_challenge WHERE hackathon_id = $1 AND NOT is_group;

-- name: IntakeDropGroups :execrows
DELETE FROM judging_challenge WHERE hackathon_id = $1 AND is_group;

-- name: IntakeDropChallenges :execrows
DELETE FROM judging_challenge WHERE hackathon_id = $1;

-- name: IntakeFlattenChallenges :exec
-- Every plain challenge to the top level, scheduled, with no import match.
UPDATE judging_challenge
SET parent_id = NULL, mode = 'scheduled', is_general = false, import_label_match = NULL
WHERE hackathon_id = $1 AND NOT is_group;

-- name: IntakeDropRubricItems :execrows
DELETE FROM judging_rubric_item WHERE hackathon_id = $1;

-- name: IntakeDropAnnouncements :execrows
DELETE FROM judging_announcement WHERE hackathon_id = $1;

-- name: IntakeDropRooms :execrows
DELETE FROM judging_room WHERE hackathon_id = $1;

-- name: IntakeDropBuildings :exec
DELETE FROM judging_building WHERE hackathon_id = $1;

-- name: IntakeDropJudges :execrows
DELETE FROM judging_judge WHERE hackathon_id = $1;

-- name: IntakeDropConfig :exec
DELETE FROM judging_config WHERE hackathon_id = $1;

-- name: IntakeDropClaimLinks :execrows
DELETE FROM judging_claim_link WHERE hackathon_id = $1;

-- name: IntakeUnclaimDevpostMembers :execrows
UPDATE judging_entry_member SET user_id = NULL, claimed_at = NULL
WHERE judging_entry_member.hackathon_id = sqlc.arg(hackathon_id)
  AND judging_entry_member.entry_id IN (
    SELECT e.id FROM judging_entry e WHERE e.hackathon_id = sqlc.arg(hackathon_id) AND e.source = 'devpost')
  AND (judging_entry_member.user_id IS NOT NULL OR judging_entry_member.claimed_at IS NOT NULL);

-- name: IntakeResetInventory :exec
UPDATE judging_config
SET inventory_locked_at = NULL, inventory_locked_by_id = NULL, claims_started_at = NULL, updated_at = sqlc.arg(now)::pg_catalog.timestamptz
WHERE hackathon_id = sqlc.arg(hackathon_id);

-- name: IntakeResetLaunch :exec
UPDATE judging_config
SET itinerary_published = false, emergency_mode = false, claims_started_at = NULL, updated_at = sqlc.arg(now)::pg_catalog.timestamptz
WHERE hackathon_id = sqlc.arg(hackathon_id);

-- name: IntakeRepoCheckStamp :exec
-- An organiser's run-now: the interval counts from here.
UPDATE judging_config SET repo_check_last_run_at = sqlc.arg(now)::pg_catalog.timestamptz WHERE hackathon_id = sqlc.arg(hackathon_id);
