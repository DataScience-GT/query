-- name: JudgeApproved :one
-- The caller's approved judge row for an edition.
SELECT id, name FROM judge WHERE user_id = $1 AND hackathon_id = $2 AND is_active;

-- name: JudgesOfUser :many
SELECT id, hackathon_id, is_active, created_at, can_attend_in_person, spot_accepted_at
FROM judge
WHERE user_id = $1
ORDER BY created_at, id;

-- name: JudgeAssignmentsOf :many
SELECT judge_id, hackathon_id, track, assigned_at
FROM judge_assignment
WHERE judge_id = ANY(@judge_ids::uuid[])
ORDER BY assigned_at, id;

-- name: JudgeEdition :one
-- What decides whether an edition takes judge applications and lets them be
-- edited, and the labels a judge may name as the preferred track.
SELECT is_public, status, end_date, tracks, challenges, judge_applications_closed FROM hackathon WHERE id = $1;

-- name: JudgeIsParticipant :one
SELECT EXISTS (SELECT 1 FROM hackathon_participant WHERE hackathon_id = $1 AND user_id = $2);

-- name: JudgeOfUser :one
SELECT * FROM judge WHERE user_id = $1 AND hackathon_id = $2;

-- name: JudgeApply :one
INSERT INTO judge (user_id, hackathon_id, name, email, phone, company, title, specialty, linkedin_url, github_url,
                   previous_experience, dietary_restrictions, shirt_size, can_attend_in_person, why_judge, is_active)
VALUES (@user_id, @hackathon_id, @name, @email, @phone, @company, @title, @specialty, @linkedin_url, @github_url,
        @previous_experience, @dietary_restrictions, @shirt_size, @can_attend_in_person, @why_judge, false)
RETURNING id;

-- name: JudgeReapply :exec
-- Applying again on an existing row: a field the form left out stays as it was.
UPDATE judge
SET name = @name, email = @email,
    phone = COALESCE(sqlc.narg(phone), phone),
    company = COALESCE(sqlc.narg(company), company),
    title = COALESCE(sqlc.narg(title), title),
    specialty = COALESCE(sqlc.narg(specialty), specialty),
    linkedin_url = COALESCE(sqlc.narg(linkedin_url), linkedin_url),
    github_url = COALESCE(sqlc.narg(github_url), github_url),
    previous_experience = @previous_experience, dietary_restrictions = @dietary_restrictions,
    shirt_size = COALESCE(sqlc.narg(shirt_size), shirt_size),
    can_attend_in_person = @can_attend_in_person, why_judge = @why_judge,
    spot_accepted_at = CASE WHEN @can_attend_in_person THEN spot_accepted_at END
WHERE id = @id;

-- name: JudgeAssignmentOf :one
SELECT id FROM judge_assignment WHERE judge_id = $1 AND hackathon_id = $2;

-- name: JudgeAssignmentInsert :exec
INSERT INTO judge_assignment (judge_id, hackathon_id, track, status) VALUES ($1, $2, $3, 'pending');

-- name: JudgeAssignmentTrack :one
SELECT track FROM judge_assignment WHERE judge_id = $1 AND hackathon_id = $2;

-- name: JudgeIDOfUser :one
SELECT id FROM judge WHERE user_id = $1 AND hackathon_id = $2;

-- name: JudgeEdit :exec
-- The form resubmits every field, so a blank optional one clears it.
UPDATE judge
SET name = @name, email = @email, phone = @phone, company = @company, title = @title, specialty = @specialty,
    linkedin_url = @linkedin_url, github_url = @github_url, previous_experience = @previous_experience,
    dietary_restrictions = @dietary_restrictions, can_attend_in_person = @can_attend_in_person, why_judge = @why_judge,
    spot_accepted_at = CASE WHEN @can_attend_in_person THEN spot_accepted_at END
WHERE id = @id;

-- name: JudgeAssignmentSetTrack :exec
UPDATE judge_assignment SET track = $3 WHERE judge_id = $1 AND hackathon_id = $2;

-- name: JudgeSetOwnAttendance :one
-- A yes from an approved judge accepts the spot, and saying it again keeps the first
-- time. From one still waiting it is only their attendance.
UPDATE judge
SET can_attend_in_person = sqlc.narg(can_attend_in_person),
    spot_accepted_at = CASE WHEN sqlc.narg(can_attend_in_person) AND is_active THEN COALESCE(spot_accepted_at, sqlc.arg(now)::pg_catalog.timestamptz) END
WHERE user_id = @user_id AND hackathon_id = @hackathon_id
RETURNING id;

-- name: JudgeRoster :many
-- The judges, newest first, optionally of one edition, with the account.
SELECT j.id, j.user_id, j.hackathon_id, j.name, j.email, j.phone, j.company, j.title, j.specialty,
       j.linkedin_url, j.github_url, j.previous_experience, j.dietary_restrictions, j.shirt_size,
       j.can_attend_in_person, j.why_judge, j.is_active, j.checked_in_at, j.checked_in_by_id,
       j.spot_accepted_at, j.approve_on,
       j.created_at, j.updated_at,
       u.name AS user_name, u.email AS user_email, u.image AS user_image
FROM judge j
JOIN "user" u ON u.id = j.user_id
WHERE sqlc.narg(hackathon_id)::uuid IS NULL OR j.hackathon_id = sqlc.narg(hackathon_id)::uuid
ORDER BY j.created_at DESC, j.id;

-- name: JudgeRosterAssignments :many
SELECT a.id, a.judge_id, a.hackathon_id, a.assigned_at, a.status, a.is_lead, a.track, h.name AS hackathon_name
FROM judge_assignment a
JOIN hackathon h ON h.id = a.hackathon_id
WHERE a.judge_id = ANY(@judge_ids::uuid[])
ORDER BY a.assigned_at, a.id;

-- name: JudgeAccountByID :one
SELECT id, name, email FROM "user" WHERE id = $1;

-- name: JudgeAccountByEmail :one
SELECT id, name, email FROM "user" WHERE lower(email) = lower($1) LIMIT 1;

-- name: JudgeExists :one
SELECT EXISTS (SELECT 1 FROM judge WHERE user_id = $1 AND hackathon_id = $2);

-- name: JudgeIsBanned :one
SELECT EXISTS (SELECT 1 FROM judge j JOIN "user" u ON u.id = j.user_id
  JOIN hackathon_ban b ON b.email = lower(btrim(u.email)) WHERE j.id = $1);

-- name: JudgeAdd :one
-- A judge added by an organizer is active by default.
INSERT INTO judge (user_id, hackathon_id, name, email, is_active, approved_at) VALUES ($1, $2, $3, $4, true, $5)
RETURNING *;

-- name: JudgeSetActive :one
-- Taking approval away takes the check-in and the accepted spot with it: a judge
-- approved again later has to be seen at the desk and accept again, and the stamps
-- would otherwise wait to be inherited. Either way an approval date is dropped,
-- so a judge approved by hand is not mailed again and one removed stays removed.
-- The row as it was comes back too, locked first, so that what follows is decided
-- on the change this call made.
WITH prev AS (
  SELECT p.id, p.is_active, p.checked_in_at, p.checked_in_by_id FROM judge p WHERE p.id = @id FOR UPDATE
)
UPDATE judge
SET is_active = @active,
    approve_on = NULL,
    approved_at = CASE WHEN NOT @active THEN NULL WHEN prev.is_active THEN judge.approved_at
      ELSE sqlc.arg(now)::pg_catalog.timestamptz END,
    checked_in_at = CASE WHEN @active THEN judge.checked_in_at ELSE NULL END,
    checked_in_by_id = CASE WHEN @active THEN judge.checked_in_by_id ELSE NULL END,
    spot_accepted_at = CASE WHEN @active THEN judge.spot_accepted_at ELSE NULL END
FROM prev
WHERE judge.id = prev.id
  AND (NOT @active OR NOT EXISTS (
    SELECT 1 FROM "user" u JOIN hackathon_ban b ON b.email = lower(btrim(u.email)) WHERE u.id = judge.user_id))
RETURNING judge.user_id, judge.hackathon_id, judge.email,
          prev.is_active AS was_active, prev.checked_in_at AS was_checked_in_at, prev.checked_in_by_id AS was_checked_in_by_id;

-- name: JudgeMirrorApproval :exec
-- Keeps the application's own status column honest. judge.is_active is what every
-- judging gate reads; this column only mirrors it.
UPDATE judge_assignment SET status = @status WHERE judge_id = @judge_id AND hackathon_id = @hackathon_id;

-- name: JudgeScheduleCandidates :many
-- The edition's judges that have one of the ids, or one of the addresses,
-- lowercased and trimmed, on the judge row or on the account.
SELECT j.id, j.name, j.is_active, j.can_attend_in_person,
       btrim(coalesce(j.email, ''))::text AS email, btrim(u.email)::text AS account_email,
       EXISTS (SELECT 1 FROM hackathon_ban b WHERE b.email = lower(btrim(u.email))) AS banned
FROM judge j
JOIN "user" u ON u.id = j.user_id
WHERE j.hackathon_id = @hackathon_id
  AND (j.id = ANY(@ids::uuid[]) OR lower(btrim(j.email)) = ANY(@emails::text[]) OR lower(btrim(u.email)) = ANY(@emails::text[]))
ORDER BY j.created_at, j.id;

-- name: JudgeSetApproveOn :execrows
-- Sets the approval date of the pending judges among ids, or clears it with none.
UPDATE judge SET approve_on = sqlc.narg(approve_on) WHERE id = ANY(@ids::uuid[]) AND NOT is_active;

-- name: JudgesDueForApproval :many
-- Pending judges whose date has come, in editions that are not over. One who said
-- they can't attend, or whose account is banned from hackathons, stays pending.
SELECT j.id, (btrim(coalesce(j.email, '')) <> '')::boolean AS has_email
FROM judge j
JOIN hackathon h ON h.id = j.hackathon_id
JOIN "user" u ON u.id = j.user_id
WHERE NOT j.is_active AND j.approve_on <= @today
  AND j.can_attend_in_person IS DISTINCT FROM false
  AND h.status IN ('announced', 'open', 'closed', 'in_progress') AND h.end_date >= @now
  AND NOT EXISTS (SELECT 1 FROM hackathon_ban b WHERE b.email = lower(btrim(u.email)))
ORDER BY j.approve_on, j.created_at, j.id;

-- name: JudgeClaimScheduled :one
-- Approves one due judge, once, in the caller's transaction. A run that overlaps
-- skips the locked row, and finds no date left once it is committed.
UPDATE judge
SET is_active = true, approve_on = NULL, approved_at = sqlc.arg(now)::pg_catalog.timestamptz
WHERE id = (
  SELECT j.id FROM judge j
  JOIN "user" u ON u.id = j.user_id
  WHERE j.id = @id AND NOT j.is_active AND j.approve_on <= @today
    AND j.can_attend_in_person IS DISTINCT FROM false
    AND btrim(coalesce(j.email, '')) <> ''
    AND NOT EXISTS (SELECT 1 FROM hackathon_ban b WHERE b.email = lower(btrim(u.email)))
  FOR UPDATE OF j SKIP LOCKED
)
RETURNING user_id, hackathon_id, email;

-- name: JudgeSetCanAttend :one
-- A yes an organizer records for an approved judge accepts the spot, or they would
-- still be reminded to.
UPDATE judge
SET can_attend_in_person = sqlc.narg(can_attend_in_person),
    spot_accepted_at = CASE WHEN sqlc.narg(can_attend_in_person) AND is_active THEN COALESCE(spot_accepted_at, sqlc.arg(now)::pg_catalog.timestamptz) END
WHERE id = @id
RETURNING id;

-- name: JudgeHasVotes :one
SELECT EXISTS (SELECT 1 FROM judge_vote WHERE judge_id = $1);

-- name: JudgeRemove :one
DELETE FROM judge WHERE id = $1 RETURNING user_id;

-- name: JudgeInterestRows :many
SELECT * FROM judge_interest ORDER BY created_at DESC, id LIMIT 2000;

-- name: JudgeInterestTotal :one
SELECT count(*)::int FROM judge_interest;

-- name: JudgeInterestRecord :exec
-- The first submission for an email on an edition wins: the form is public and
-- unauthenticated, so letting a later one overwrite the row would let anyone
-- rewrite what somebody else's address submitted.
INSERT INTO judge_interest (edition, name, email, company, title, expertise, linkedin_url, message)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
ON CONFLICT (edition, email) DO NOTHING;
