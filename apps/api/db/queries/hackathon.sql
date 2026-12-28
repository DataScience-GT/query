-- name: GetHackathon :one
SELECT * FROM hackathon WHERE id = $1;

-- name: HackathonStatusForUpdate :one
-- The status as it stands, locked until the change that reads it commits. NO KEY
-- UPDATE is the lock the update itself takes: it holds off another status change
-- but not a child row's foreign key check (FOR KEY SHARE), so a check-in that
-- inserts under this edition neither waits on it nor deadlocks with it.
SELECT status FROM hackathon WHERE id = $1 FOR NO KEY UPDATE;

-- name: ListSeatedHackathons :many
-- The page and the seats taken in one statement. A seat belongs to somebody
-- accepted: approved or checked in. public_only is the public's view: public
-- editions that are not staff-only (a draft).
SELECT sqlc.embed(h),
  (SELECT count(*) FROM hackathon_participant p
   WHERE p.hackathon_id = h.id AND p.registration_status IN ('approved', 'checked_in'))::int AS current_participants
FROM hackathon h
WHERE (NOT @public_only::bool OR (h.is_public AND h.status <> 'draft'))
  AND (sqlc.narg('status')::text IS NULL OR h.status = sqlc.narg('status')::text)
  AND (sqlc.narg('starts_after')::pg_catalog.timestamptz IS NULL OR h.start_date >= sqlc.narg('starts_after')::pg_catalog.timestamptz)
-- The id breaks ties, so a page boundary never splits editions that share a start.
ORDER BY h.start_date DESC, h.id DESC
LIMIT @page_limit OFFSET @page_offset;

-- name: ListAllSeatedHackathons :many
SELECT sqlc.embed(h),
  (SELECT count(*) FROM hackathon_participant p
   WHERE p.hackathon_id = h.id AND p.registration_status IN ('approved', 'checked_in'))::int AS current_participants
FROM hackathon h
ORDER BY h.start_date DESC, h.id DESC;

-- name: SeatedHackathonByID :one
SELECT sqlc.embed(h),
  (SELECT count(*) FROM hackathon_participant p
   WHERE p.hackathon_id = h.id AND p.registration_status IN ('approved', 'checked_in'))::int AS current_participants
FROM hackathon h
WHERE h.id = $1;

-- name: SeatedHackathonByName :one
SELECT sqlc.embed(h),
  (SELECT count(*) FROM hackathon_participant p
   WHERE p.hackathon_id = h.id AND p.registration_status IN ('approved', 'checked_in'))::int AS current_participants
FROM hackathon h
WHERE h.name = $1;

-- name: HackathonNames :many
-- Every edition's name, for the slug a portal link carries.
SELECT id, name FROM hackathon ORDER BY created_at, id;

-- name: InsertHackathon :one
INSERT INTO hackathon (
  name, description, location, start_date, end_date, registration_deadline, hacking_start_time,
  max_participants, prizes, rules, theme, tracks, challenges, website_url, status
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)
RETURNING *;

-- name: UpdateHackathon :one
-- A field left NULL is left as it was. The clear_ switches empty the fields
-- that may be empty: NULL is how they are cleared.
UPDATE hackathon SET
  name = COALESCE(sqlc.narg('name'), name),
  description = COALESCE(sqlc.narg('description'), description),
  location = COALESCE(sqlc.narg('location'), location),
  start_date = COALESCE(sqlc.narg('start_date'), start_date),
  end_date = COALESCE(sqlc.narg('end_date'), end_date),
  registration_deadline = CASE WHEN @clear_registration_deadline::bool THEN NULL ELSE COALESCE(sqlc.narg('registration_deadline'), registration_deadline) END,
  hacking_start_time = CASE WHEN @clear_hacking_start_time::bool THEN NULL ELSE COALESCE(sqlc.narg('hacking_start_time'), hacking_start_time) END,
  max_participants = CASE WHEN @clear_max_participants::bool THEN NULL ELSE COALESCE(sqlc.narg('max_participants'), max_participants) END,
  status = COALESCE(sqlc.narg('status'), status),
  prizes = CASE WHEN @clear_prizes::bool THEN NULL ELSE COALESCE(sqlc.narg('prizes')::json, prizes) END,
  rules = CASE WHEN @clear_rules::bool THEN NULL ELSE COALESCE(sqlc.narg('rules'), rules) END,
  theme = COALESCE(sqlc.narg('theme'), theme),
  tracks = CASE WHEN @clear_tracks::bool THEN NULL ELSE COALESCE(sqlc.narg('tracks')::text[], tracks) END,
  challenges = CASE WHEN @clear_challenges::bool THEN NULL ELSE COALESCE(sqlc.narg('challenges')::text[], challenges) END,
  website_url = CASE WHEN @clear_website_url::bool THEN NULL ELSE COALESCE(sqlc.narg('website_url'), website_url) END,
  is_public = COALESCE(sqlc.narg('is_public'), is_public),
  judge_applications_closed = COALESCE(sqlc.narg('judge_applications_closed'), judge_applications_closed),
  updated_at = @updated_at
WHERE id = @id
RETURNING *;

-- name: DeleteHackathon :execrows
DELETE FROM hackathon WHERE id = $1;

-- name: ParticipantOf :one
SELECT id, team_id, registration_status, attendance_confirmed_at
FROM hackathon_participant
WHERE hackathon_id = $1 AND user_id = $2;

-- name: JudgeIDOf :one
SELECT id FROM judge WHERE hackathon_id = $1 AND user_id = $2;

-- name: MemberIDOf :one
SELECT id FROM member WHERE user_id = $1;

-- name: HasResume :one
SELECT EXISTS (SELECT 1 FROM member_resume WHERE user_id = $1);

-- name: InsertParticipant :one
INSERT INTO hackathon_participant (
  hackathon_id, user_id, member_id,
  first_name, last_name, phone, age, gender, pronouns, race, underrepresented,
  school, major, graduation_year, level_of_study, country, first_generation,
  hackathons_attended, resume_url, linkedin_url, github_url, why_attend,
  shirt_size, dietary_restrictions, emergency_contact, emergency_phone, needs_hardware,
  is_gt_student, is_dsgt_member, attended_hacklytics_before, us_citizen,
  travel_reimbursement, travel_from_city, travel_from_state, travel_from_country,
  travel_distance, travel_method, tech_journey, helpful_feedback, track_interest,
  dream_build, referral_source, ramadan_fasting, anything_else, favorite_flower,
  favorite_snack, excitement, agree_to_code_of_conduct, mlh_code_of_conduct,
  mlh_data_sharing, mlh_informational_emails, registration_status
)
VALUES (
  $1, $2, $3,
  $4, $5, $6, $7, $8, $9, $10, $11,
  $12, $13, $14, $15, $16, $17,
  $18, $19, $20, $21, $22,
  $23, $24, $25, $26, $27,
  $28, $29, $30, $31,
  $32, $33, $34, $35,
  $36, $37, $38, $39, $40,
  $41, $42, $43, $44, $45,
  $46, $47, $48, $49,
  $50, $51, 'pending'
)
RETURNING id, hackathon_id, registration_status, registered_at;

-- name: UpdateMyRegistration :execrows
-- The answers are replaced whole, as the form resubmits every field. The status
-- is in the WHERE too: a decision landing after the read must not be edited under.
UPDATE hackathon_participant SET
  first_name = $2, last_name = $3, phone = $4, age = $5, gender = $6, pronouns = $7, race = $8,
  underrepresented = $9, school = $10, major = $11, graduation_year = $12, level_of_study = $13,
  country = $14, first_generation = $15, hackathons_attended = $16, resume_url = $17,
  linkedin_url = $18, github_url = $19, why_attend = $20, shirt_size = $21,
  dietary_restrictions = $22, emergency_contact = $23, emergency_phone = $24, needs_hardware = $25,
  is_gt_student = $26, is_dsgt_member = $27, attended_hacklytics_before = $28, us_citizen = $29,
  travel_reimbursement = $30, travel_from_city = $31, travel_from_state = $32,
  travel_from_country = $33, travel_distance = $34, travel_method = $35, tech_journey = $36,
  helpful_feedback = $37, track_interest = $38, dream_build = $39, referral_source = $40,
  ramadan_fasting = $41, anything_else = $42, favorite_flower = $43, favorite_snack = $44,
  excitement = $45, mlh_informational_emails = $46, updated_at = $47
WHERE id = $1 AND registration_status = 'pending';

-- name: ConfirmAttendance :execrows
UPDATE hackathon_participant SET attendance_confirmed_at = $2, updated_at = $2
WHERE id = $1
  AND registration_status IN ('approved', 'checked_in')
  AND attendance_confirmed_at IS NULL;

-- name: ProjectOfSubmitter :one
SELECT id FROM hackathon_project WHERE hackathon_id = $1 AND submitted_by_id = $2 LIMIT 1;

-- name: DeleteWithdrawnParticipant :execrows
-- The conditions of the checks the caller made are repeated: a badge scan or a
-- team join can land between the read and this delete, and then nothing is lost.
DELETE FROM hackathon_participant
WHERE id = $1
  AND registration_status NOT IN ('checked_in', 'rejected', 'waitlisted')
  AND team_id IS NULL;

-- name: DeleteDraft :exec
DELETE FROM hackathon_application_draft WHERE user_id = $1 AND hackathon_id = $2;

-- name: DraftOf :one
SELECT data, updated_at FROM hackathon_application_draft WHERE user_id = $1 AND hackathon_id = $2;

-- name: UpsertDraft :exec
-- Replaced whole. The reminder stamp stays, so an edit after a reminder does not
-- earn another.
INSERT INTO hackathon_application_draft (user_id, hackathon_id, data, updated_at)
VALUES ($1, $2, $3, $4)
ON CONFLICT (user_id, hackathon_id) DO UPDATE SET data = EXCLUDED.data, updated_at = EXCLUDED.updated_at;

-- name: MyRegistrations :many
-- Each registration with its edition and team, and the team's size, in one
-- statement. What the portal draws from a registration: the application itself is
-- the viewer's own data, but no screen reads it from here.
SELECT
  hp.id, hp.hackathon_id, hp.registration_status, hp.team_id, hp.attendance_confirmed_at, hp.has_submitted_project,
  h.name AS hackathon_name, h.description AS hackathon_description, h.theme AS hackathon_theme,
  h.status AS hackathon_status, h.start_date, h.end_date, h.registration_deadline,
  t.name AS team_name, t.captain_id AS team_captain_id, t.max_members AS team_max_members,
  (SELECT count(*) FROM hackathon_participant m WHERE m.team_id = t.id)::int AS team_members
FROM hackathon_participant hp
JOIN hackathon h ON h.id = hp.hackathon_id
LEFT JOIN hackathon_team t ON t.id = hp.team_id
WHERE hp.user_id = $1
ORDER BY hp.registered_at DESC;

-- name: AheadHackathon :one
-- The edition the landing page is about: announced, open or in progress, soonest first.
SELECT * FROM hackathon
WHERE status IN ('announced', 'open', 'closed', 'in_progress') AND is_public
ORDER BY start_date ASC, id ASC
LIMIT 1;

-- name: LatestFinishedHackathon :one
-- Between editions: the one that just finished, not the oldest on record.
SELECT * FROM hackathon
WHERE status = 'completed' AND is_public
ORDER BY start_date DESC, id DESC
LIMIT 1;

-- name: InterestOf :one
SELECT * FROM hackathon_interest WHERE hackathon_id = $1 AND user_id = $2;

-- name: InterestTarget :one
SELECT id, status, is_public FROM hackathon WHERE id = $1;

-- name: UpsertInterest :exec
-- Upserted, so submitting twice edits one entry rather than failing on the
-- unique index or creating a second.
INSERT INTO hackathon_interest (hackathon_id, user_id, school, country, graduation_year, experience)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (hackathon_id, user_id) DO UPDATE SET
  school = EXCLUDED.school, country = EXCLUDED.country,
  graduation_year = EXCLUDED.graduation_year, experience = EXCLUDED.experience,
  updated_at = @updated_at;

-- name: DeleteInterest :exec
DELETE FROM hackathon_interest WHERE hackathon_id = $1 AND user_id = $2;

-- name: InterestEmailCounts :one
SELECT count(*)::int AS total,
  count(i.registration_open_email_sent_at)::int AS sent,
  count(i.registration_open_email_failed_at)::int AS failed
FROM hackathon_interest i
JOIN "user" u ON u.id = i.user_id
WHERE i.hackathon_id = $1;

-- name: ClaimInterestRecipients :many
-- Claim before sending. Reading the pending rows and marking them afterwards left
-- a window where two overlapping requests both selected the same people and both
-- mailed them. The claim is one atomic statement; a claim older than the cutoff is
-- reclaimable. The conditions are repeated in the outer WHERE because Postgres
-- re-checks only that one after waiting on a row lock, not the subquery.
UPDATE hackathon_interest SET registration_open_email_claimed_at = @now
WHERE id IN (
  SELECT i.id FROM hackathon_interest i
  JOIN "user" u ON u.id = i.user_id
  WHERE i.hackathon_id = @hackathon_id
    AND i.registration_open_email_sent_at IS NULL
    AND i.registration_open_email_failed_at IS NULL
    AND (i.registration_open_email_claimed_at IS NULL OR i.registration_open_email_claimed_at < @claim_cutoff)
    AND NOT EXISTS (SELECT 1 FROM hackathon_ban b WHERE b.email = lower(trim(u.email)))
    AND NOT EXISTS (SELECT 1 FROM hackathon_participant p WHERE p.hackathon_id = i.hackathon_id AND p.user_id = i.user_id)
  ORDER BY i.id
  LIMIT @recipient_limit
)
  AND registration_open_email_sent_at IS NULL
  AND registration_open_email_failed_at IS NULL
  AND (registration_open_email_claimed_at IS NULL OR registration_open_email_claimed_at < @claim_cutoff)
RETURNING id;

-- name: InterestRecipients :many
-- The address is read from the user, so somebody who changed it still gets the
-- mail; the claim is keyed on the interest row.
SELECT i.id, u.email
FROM hackathon_interest i
JOIN "user" u ON u.id = i.user_id
WHERE i.id = ANY(@ids::uuid[]);

-- name: MarkInterestMailed :exec
UPDATE hackathon_interest SET registration_open_email_sent_at = $2 WHERE id = $1;

-- name: MarkInterestMailFailed :exec
UPDATE hackathon_interest SET registration_open_email_failed_at = $2 WHERE id = $1;

-- name: ReleaseInterestClaims :exec
-- Hand back the claim on everyone a send never reached, or a retry within the
-- claim timeout finds nothing to send.
UPDATE hackathon_interest SET registration_open_email_claimed_at = NULL
WHERE id = ANY(@ids::uuid[])
  AND registration_open_email_sent_at IS NULL
  AND registration_open_email_failed_at IS NULL;

-- name: InterestMailRemaining :one
SELECT count(*)::int
FROM hackathon_interest i
JOIN "user" u ON u.id = i.user_id
WHERE i.hackathon_id = $1
  AND i.registration_open_email_sent_at IS NULL
  AND i.registration_open_email_failed_at IS NULL
  AND NOT EXISTS (SELECT 1 FROM hackathon_ban b WHERE b.email = lower(trim(u.email)))
  AND NOT EXISTS (SELECT 1 FROM hackathon_participant p WHERE p.hackathon_id = i.hackathon_id AND p.user_id = i.user_id);

-- name: ListInterest :many
-- Joined to the user rather than storing a copy of the email, so a person who
-- changes their address stays reachable.
SELECT i.user_id, u.name, u.email, i.school, i.country, i.graduation_year, i.experience, i.created_at
FROM hackathon_interest i
JOIN "user" u ON u.id = i.user_id
WHERE i.hackathon_id = $1
ORDER BY i.created_at DESC
LIMIT 5000;

-- name: InterestCount :one
SELECT count(*)::int FROM hackathon_interest WHERE hackathon_id = $1;
