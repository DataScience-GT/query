-- name: InsertCheckInFlag :exec
-- The same person trying the same pair of events again counts as one more
-- attempt, not a second row. A dismissal stays as it is.
INSERT INTO hackathon_check_in_flag (hackathon_id, participant_id, event_id, conflict_event_id, rule, method, attempted_by_id, attempts, created_at, last_attempt_at)
VALUES (sqlc.arg(hackathon_id), sqlc.arg(participant_id), sqlc.arg(event_id), sqlc.arg(conflict_event_id), sqlc.arg(rule), sqlc.arg(method), sqlc.narg(attempted_by_id), 1, sqlc.arg(at)::pg_catalog.timestamptz, sqlc.arg(at)::pg_catalog.timestamptz)
ON CONFLICT (participant_id, event_id, conflict_event_id)
DO UPDATE SET attempts = hackathon_check_in_flag.attempts + 1, last_attempt_at = sqlc.arg(at)::pg_catalog.timestamptz;

-- name: CheckInFlagsOfHackathon :many
-- A deleted event leaves its id, and so its name, null on the flag.
SELECT f.id, f.participant_id, ev.name AS event_name, cev.name AS conflict_event_name, f.rule, f.method, f.attempts, f.created_at, f.last_attempt_at, f.dismissed_at,
  p.team_id, p.user_id, p.first_name, p.last_name, u.name AS account_name, u.email
FROM hackathon_check_in_flag f
JOIN hackathon_participant p ON p.id = f.participant_id
JOIN "user" u ON u.id = p.user_id
LEFT JOIN hackathon_event ev ON ev.id = f.event_id
LEFT JOIN hackathon_event cev ON cev.id = f.conflict_event_id
WHERE f.hackathon_id = $1;

-- name: OpenCheckInFlagTargets :many
SELECT f.id, f.participant_id, p.team_id, p.user_id
FROM hackathon_check_in_flag f
JOIN hackathon_participant p ON p.id = f.participant_id
WHERE f.hackathon_id = $1 AND f.dismissed_at IS NULL;

-- name: EntryLinksOf :many
-- The live entries that the flagged people may be on, in one read. A portal row is
-- an entry filed by one of the teams, or by one of the people alone when its
-- project has no team. A member row is an entry that one of the accounts is a
-- member of, claimed or not.
SELECT 'portal'::text AS kind, e.id AS entry_id, h.team_id, h.submitted_by_id, NULL::text AS user_id
FROM judging_entry e
JOIN hackathon_project h ON h.id = e.source_project_id
WHERE e.hackathon_id = sqlc.arg(hackathon_id)
  AND e.source = 'portal'
  AND e.deleted_at IS NULL
  AND (
    h.team_id = ANY(sqlc.arg(team_ids)::uuid[])
    OR (h.team_id IS NULL AND h.submitted_by_id = ANY(sqlc.arg(participant_ids)::uuid[]))
  )
UNION ALL
SELECT 'member', m.entry_id, NULL::uuid, NULL::uuid, m.user_id
FROM judging_entry_member m
JOIN judging_entry e ON e.id = m.entry_id
WHERE m.hackathon_id = sqlc.arg(hackathon_id)
  AND e.deleted_at IS NULL
  AND m.user_id = ANY(sqlc.arg(user_ids)::text[]);

-- name: JudgeForCheckIn :one
SELECT j.user_id, j.name, u.name AS account_name, j.is_active, j.checked_in_at, j.checked_in_by_id
FROM judge j
LEFT JOIN "user" u ON u.id = j.user_id
WHERE j.id = $1 AND j.hackathon_id = $2;

-- name: StampJudgeCheckIn :one
-- No row back means someone else got there first, or the judge was taken off the roster.
UPDATE judge SET checked_in_at = sqlc.arg(at)::pg_catalog.timestamptz, checked_in_by_id = sqlc.arg(actor_id)
WHERE id = sqlc.arg(id) AND is_active AND checked_in_at IS NULL
RETURNING id;

-- name: ClearJudgeCheckIn :one
UPDATE judge SET checked_in_at = NULL, checked_in_by_id = NULL
WHERE id = $1 AND checked_in_at IS NOT NULL
RETURNING id;

-- name: CloseJudgeSeats :exec
-- Ends a member judge's open seats for one edition.
UPDATE judging_presence SET left_at = sqlc.arg(at)::pg_catalog.timestamptz
WHERE left_at IS NULL
  AND judge_id IN (
    SELECT g.id FROM judging_judge g WHERE g.hackathon_id = sqlc.arg(hackathon_id) AND g.user_id = sqlc.arg(user_id)::text AND g.kind = 'member'
  );

-- name: VolunteerApplicationForCheckIn :one
SELECT a.status, u.name, a.checked_in_at, a.checked_in_by_id
FROM hackathon_volunteer_application a
JOIN "user" u ON u.id = a.user_id
WHERE a.id = $1 AND a.hackathon_id = $2;

-- name: StampVolunteerCheckIn :one
-- No row back means someone else got there first, or the application was
-- declined or withdrawn between the read and the write.
UPDATE hackathon_volunteer_application SET checked_in_at = sqlc.arg(at)::pg_catalog.timestamptz, checked_in_by_id = sqlc.arg(actor_id)
WHERE id = sqlc.arg(id) AND status = 'approved' AND checked_in_at IS NULL
RETURNING id;

-- name: ClearVolunteerCheckIn :one
UPDATE hackathon_volunteer_application SET checked_in_at = NULL, checked_in_by_id = NULL
WHERE id = $1 AND hackathon_id = $2 AND checked_in_at IS NOT NULL
RETURNING id;

-- name: VolunteerShiftOf :one
SELECT id, status, checked_in_at
FROM hackathon_volunteer_application
WHERE user_id = $1 AND hackathon_id = $2
LIMIT 1;

-- name: DeskPersonByUser :one
-- Who holds a role, for a check-in by name.
SELECT u.name, u.email, a.role, a.is_active, a.expires_at
FROM "user" u
JOIN admin a ON a.user_id = u.id
WHERE u.id = $1
LIMIT 1;

-- name: LockVolunteerApplicationOfUser :one
SELECT id, status, checked_in_at
FROM hackathon_volunteer_application
WHERE user_id = $1 AND hackathon_id = $2
LIMIT 1
FOR UPDATE;

-- name: ApproveAndStampVolunteerApplication :exec
UPDATE hackathon_volunteer_application
SET checked_in_at = sqlc.arg(at)::pg_catalog.timestamptz, checked_in_by_id = sqlc.arg(actor_id), status = 'approved', reviewed_by_id = sqlc.arg(actor_id), reviewed_at = sqlc.arg(at)::pg_catalog.timestamptz, updated_at = sqlc.arg(at)::pg_catalog.timestamptz
WHERE id = sqlc.arg(id);

-- name: InsertDeskVolunteerApplication :one
-- Nothing was asked of a volunteer added at the desk, so the answers are blanks.
INSERT INTO hackathon_volunteer_application (user_id, hackathon_id, status, mode, answers, reviewed_by_id, reviewed_at, checked_in_at, checked_in_by_id)
VALUES (sqlc.arg(user_id), sqlc.arg(hackathon_id), 'approved', 'in_person', sqlc.arg(answers)::jsonb, sqlc.arg(actor_id), sqlc.arg(at)::pg_catalog.timestamptz, sqlc.arg(at)::pg_catalog.timestamptz, sqlc.arg(actor_id))
RETURNING id;

-- name: SearchStaffJudges :many
SELECT j.id, j.name, u.name AS account_name, j.checked_in_at
FROM judge j
JOIN "user" u ON u.id = j.user_id
WHERE j.hackathon_id = sqlc.arg(hackathon_id) AND j.is_active AND (j.name ILIKE sqlc.arg(pattern)::text OR u.name ILIKE sqlc.arg(pattern)::text)
ORDER BY j.name ASC, j.id ASC
LIMIT 20;

-- name: SearchStaffVolunteers :many
SELECT a.id, u.name, a.checked_in_at
FROM hackathon_volunteer_application a
JOIN "user" u ON u.id = a.user_id
WHERE a.hackathon_id = sqlc.arg(hackathon_id) AND a.status = 'approved' AND u.name ILIKE sqlc.arg(pattern)::text
ORDER BY u.name ASC, a.id ASC
LIMIT 20;

-- name: SearchStaffRoleHolders :many
-- Holders of the volunteer role the application list cannot show: no application
-- at all, or one that is not approved.
SELECT u.id, u.name, a.status
FROM admin m
JOIN "user" u ON u.id = m.user_id
LEFT JOIN hackathon_volunteer_application a ON a.user_id = u.id AND a.hackathon_id = sqlc.arg(hackathon_id)
WHERE m.role = 'volunteer'
  AND m.is_active
  AND (m.expires_at IS NULL OR m.expires_at > sqlc.arg(now)::pg_catalog.timestamptz)
  AND (a.status IS NULL OR a.status <> 'approved')
  AND u.name ILIKE sqlc.arg(pattern)::text
ORDER BY u.name ASC, u.id ASC
LIMIT 20;
