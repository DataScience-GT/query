-- The roster family shares one filter, written out in each query because sqlc has
-- no shared fragment: hackathon, status, "accepted and silent", college and a
-- search. TestEveryRosterEndpointFiltersTheSame holds them together. @edge is a
-- regular expression that matches the whitespace JavaScript's trim() strips at
-- either end of a string; a college is compared by its lowercased, edge-trimmed
-- key, and a missing one is "". @pattern is a LIKE pattern with its own
-- metacharacters already escaped.

-- name: RosterPage :many
SELECT sqlc.embed(p),
       a.name AS account_name, a.email AS account_email, a.image AS account_image,
       EXISTS (SELECT 1 FROM member_resume r WHERE r.user_id = p.user_id) AS has_stored_resume,
       t.name AS team_name
FROM hackathon_participant p
JOIN "user" a ON a.id = p.user_id
LEFT JOIN hackathon_team t ON t.id = p.team_id
WHERE p.hackathon_id = @hackathon_id::uuid
  AND (sqlc.narg('status')::text IS NULL OR p.registration_status = sqlc.narg('status')::text)
  AND (NOT @unconfirmed_only::bool OR (p.registration_status = 'approved' AND p.attendance_confirmed_at IS NULL))
  AND (sqlc.narg('school')::text IS NULL
       OR lower(regexp_replace(coalesce(p.school, ''), @edge::text, '', 'g'))
        = lower(regexp_replace(sqlc.narg('school')::text, @edge::text, '', 'g')))
  AND (sqlc.narg('pattern')::text IS NULL OR (
       p.first_name ILIKE sqlc.narg('pattern')::text
    OR p.last_name ILIKE sqlc.narg('pattern')::text
    OR p.school ILIKE sqlc.narg('pattern')::text
    OR p.major ILIKE sqlc.narg('pattern')::text
    OR p.why_attend ILIKE sqlc.narg('pattern')::text
    OR a.name ILIKE sqlc.narg('pattern')::text
    OR a.email ILIKE sqlc.narg('pattern')::text))
ORDER BY p.registered_at DESC, p.id
LIMIT @page_limit::int OFFSET @page_offset::int;

-- name: RosterCount :one
SELECT count(*)::int
FROM hackathon_participant p
JOIN "user" a ON a.id = p.user_id
WHERE p.hackathon_id = @hackathon_id::uuid
  AND (sqlc.narg('status')::text IS NULL OR p.registration_status = sqlc.narg('status')::text)
  AND (NOT @unconfirmed_only::bool OR (p.registration_status = 'approved' AND p.attendance_confirmed_at IS NULL))
  AND (sqlc.narg('school')::text IS NULL
       OR lower(regexp_replace(coalesce(p.school, ''), @edge::text, '', 'g'))
        = lower(regexp_replace(sqlc.narg('school')::text, @edge::text, '', 'g')))
  AND (sqlc.narg('pattern')::text IS NULL OR (
       p.first_name ILIKE sqlc.narg('pattern')::text
    OR p.last_name ILIKE sqlc.narg('pattern')::text
    OR p.school ILIKE sqlc.narg('pattern')::text
    OR p.major ILIKE sqlc.narg('pattern')::text
    OR p.why_attend ILIKE sqlc.narg('pattern')::text
    OR a.name ILIKE sqlc.narg('pattern')::text
    OR a.email ILIKE sqlc.narg('pattern')::text));

-- name: RosterIDs :many
-- At most 2500, which is what the batch status call takes, so a selection can
-- always be acted on in one call.
SELECT p.id
FROM hackathon_participant p
JOIN "user" a ON a.id = p.user_id
WHERE p.hackathon_id = @hackathon_id::uuid
  AND (sqlc.narg('status')::text IS NULL OR p.registration_status = sqlc.narg('status')::text)
  AND (NOT @unconfirmed_only::bool OR (p.registration_status = 'approved' AND p.attendance_confirmed_at IS NULL))
  AND (sqlc.narg('school')::text IS NULL
       OR lower(regexp_replace(coalesce(p.school, ''), @edge::text, '', 'g'))
        = lower(regexp_replace(sqlc.narg('school')::text, @edge::text, '', 'g')))
  AND (sqlc.narg('pattern')::text IS NULL OR (
       p.first_name ILIKE sqlc.narg('pattern')::text
    OR p.last_name ILIKE sqlc.narg('pattern')::text
    OR p.school ILIKE sqlc.narg('pattern')::text
    OR p.major ILIKE sqlc.narg('pattern')::text
    OR p.why_attend ILIKE sqlc.narg('pattern')::text
    OR a.name ILIKE sqlc.narg('pattern')::text
    OR a.email ILIKE sqlc.narg('pattern')::text))
  AND (coalesce(cardinality(@only_ids::uuid[]), 0) = 0 OR p.id = ANY(@only_ids::uuid[]))
ORDER BY p.registered_at DESC, p.id
LIMIT 2500;

-- name: RosterExport :many
SELECT sqlc.embed(p),
       a.name AS account_name, a.email AS account_email,
       EXISTS (SELECT 1 FROM member_resume r WHERE r.user_id = p.user_id) AS has_stored_resume,
       t.id AS team_id, t.name AS team_name
FROM hackathon_participant p
JOIN "user" a ON a.id = p.user_id
LEFT JOIN hackathon_team t ON t.id = p.team_id
WHERE p.hackathon_id = @hackathon_id::uuid
  AND (sqlc.narg('status')::text IS NULL OR p.registration_status = sqlc.narg('status')::text)
  AND (NOT @unconfirmed_only::bool OR (p.registration_status = 'approved' AND p.attendance_confirmed_at IS NULL))
  AND (sqlc.narg('school')::text IS NULL
       OR lower(regexp_replace(coalesce(p.school, ''), @edge::text, '', 'g'))
        = lower(regexp_replace(sqlc.narg('school')::text, @edge::text, '', 'g')))
  AND (sqlc.narg('pattern')::text IS NULL OR (
       p.first_name ILIKE sqlc.narg('pattern')::text
    OR p.last_name ILIKE sqlc.narg('pattern')::text
    OR p.school ILIKE sqlc.narg('pattern')::text
    OR p.major ILIKE sqlc.narg('pattern')::text
    OR p.why_attend ILIKE sqlc.narg('pattern')::text
    OR a.name ILIKE sqlc.narg('pattern')::text
    OR a.email ILIKE sqlc.narg('pattern')::text))
ORDER BY p.registered_at DESC, p.id;

-- name: RosterSchools :many
-- One row per college key, labelled with its most common spelling as the
-- applicants wrote it (a tie lands on whichever Postgres picks, which is stable
-- for the same rows). Every roster filter but the college.
SELECT coalesce(mode() WITHIN GROUP (ORDER BY regexp_replace(p.school, @edge::text, '', 'g')), '')::text AS school,
       count(*)::int AS count
FROM hackathon_participant p
JOIN "user" a ON a.id = p.user_id
WHERE p.hackathon_id = @hackathon_id::uuid
  AND (sqlc.narg('status')::text IS NULL OR p.registration_status = sqlc.narg('status')::text)
  AND (NOT @unconfirmed_only::bool OR (p.registration_status = 'approved' AND p.attendance_confirmed_at IS NULL))
  AND (sqlc.narg('pattern')::text IS NULL OR (
       p.first_name ILIKE sqlc.narg('pattern')::text
    OR p.last_name ILIKE sqlc.narg('pattern')::text
    OR p.school ILIKE sqlc.narg('pattern')::text
    OR p.major ILIKE sqlc.narg('pattern')::text
    OR p.why_attend ILIKE sqlc.narg('pattern')::text
    OR a.name ILIKE sqlc.narg('pattern')::text
    OR a.email ILIKE sqlc.narg('pattern')::text))
GROUP BY lower(regexp_replace(coalesce(p.school, ''), @edge::text, '', 'g'))
ORDER BY 2 DESC, 1;

-- name: EditionName :one
SELECT name FROM hackathon WHERE id = $1;

-- name: SeatsLimitForUpdate :one
-- Locks the edition, so two organisers accepting at once are counted one after
-- the other.
SELECT max_participants FROM hackathon WHERE id = $1 FOR UPDATE;

-- name: SeatsTaken :one
-- A seat belongs to somebody accepted.
SELECT count(*)::int FROM hackathon_participant
WHERE hackathon_id = $1 AND registration_status IN ('approved', 'checked_in');

-- name: SeatsWanted :one
-- Of these people, how many do not hold a seat yet. Banned accounts are never
-- given one.
SELECT count(*)::int FROM hackathon_participant
WHERE hackathon_id = @hackathon_id::uuid
  AND id = ANY(@ids::uuid[])
  AND registration_status NOT IN ('approved', 'checked_in')
  AND NOT EXISTS (
    SELECT 1 FROM "user" u JOIN hackathon_ban b ON b.email = lower(btrim(u.email)) WHERE u.id = hackathon_participant.user_id);

-- name: ParticipantForStatus :one
SELECT p.id, p.user_id, p.registration_status, p.checked_in_at,
       EXISTS (
         SELECT 1 FROM "user" u JOIN hackathon_ban b ON b.email = lower(btrim(u.email)) WHERE u.id = p.user_id) AS banned
FROM hackathon_participant p
WHERE p.id = $1 AND p.hackathon_id = $2;

-- name: ParticipantSetStatus :many
-- Checking in only reaches somebody seated, whatever the read before saw. The
-- arrival is stamped the first time only, when checked_in_at is given.
-- approved_at is when a seat was last given, which the reminders count from.
UPDATE hackathon_participant
SET registration_status = @status::text,
    checked_in_at = coalesce(sqlc.narg('checked_in_at'), checked_in_at),
    approved_at = CASE WHEN @status::text = 'approved' AND registration_status NOT IN ('approved', 'checked_in')
      THEN sqlc.arg(now)::pg_catalog.timestamptz ELSE approved_at END
WHERE id = @id::uuid
  AND (@status::text <> 'checked_in' OR registration_status IN ('approved', 'checked_in'))
  AND (@status::text NOT IN ('approved', 'checked_in') OR NOT EXISTS (
    SELECT 1 FROM "user" u JOIN hackathon_ban b ON b.email = lower(btrim(u.email)) WHERE u.id = hackathon_participant.user_id))
RETURNING id;

-- name: BatchSetStatus :many
-- One statement for the whole selection. checked_in_at keeps the original time
-- of somebody who already arrived, and approving leaves them checked in, as
-- MassAccept does. Banned accounts are not accepted or checked in.
UPDATE hackathon_participant
SET registration_status = @status::text,
    updated_at = @now,
    approved_at = CASE WHEN @status::text = 'approved' AND registration_status NOT IN ('approved', 'checked_in') THEN @now ELSE approved_at END,
    checked_in_at = CASE WHEN @status::text = 'checked_in' THEN coalesce(checked_in_at, @now) ELSE checked_in_at END
WHERE id = ANY(@ids::uuid[])
  AND hackathon_id = @hackathon_id::uuid
  AND (@status::text <> 'checked_in' OR registration_status IN ('approved', 'checked_in'))
  AND (@status::text <> 'approved' OR registration_status <> 'checked_in')
  AND (@status::text NOT IN ('approved', 'checked_in') OR NOT EXISTS (
    SELECT 1 FROM "user" u JOIN hackathon_ban b ON b.email = lower(btrim(u.email)) WHERE u.id = hackathon_participant.user_id))
RETURNING id, user_id;

-- name: WaveTotals :one
SELECT count(*) FILTER (WHERE registration_status = 'pending')::int AS pending,
       count(*) FILTER (WHERE registration_status IN ('approved', 'checked_in'))::int AS accepted
FROM hackathon_participant
WHERE hackathon_id = $1;

-- name: WaveRows :many
SELECT acceptance_wave::int AS wave, count(*)::int AS accepted, count(acceptance_email_sent_at)::int AS emailed
FROM hackathon_participant
WHERE hackathon_id = $1 AND acceptance_wave IS NOT NULL
GROUP BY acceptance_wave
ORDER BY acceptance_wave;

-- name: WaveHighest :one
SELECT coalesce(max(acceptance_wave), 0)::int FROM hackathon_participant WHERE hackathon_id = $1;

-- name: WavePick :many
-- The oldest pending applicants, skipping the rows another organiser's wave holds
-- and anyone banned (a ban rejects existing applications, but one made before that
-- shipped, or by other means, must not be accepted).
SELECT p.id, p.user_id
FROM hackathon_participant p
WHERE p.hackathon_id = @hackathon_id::uuid
  AND p.registration_status = 'pending'
  AND NOT EXISTS (
    SELECT 1 FROM "user" u JOIN hackathon_ban b ON b.email = lower(btrim(u.email)) WHERE u.id = p.user_id)
ORDER BY p.registered_at
LIMIT @take::int
FOR UPDATE SKIP LOCKED;

-- name: WaveAccept :exec
UPDATE hackathon_participant
SET registration_status = 'approved', acceptance_wave = @wave::int, updated_at = @now, approved_at = @now
WHERE id = ANY(@ids::uuid[]);

-- name: MassRecipients :many
-- Scoped to this edition: an id pasted from another one matches no row, and must
-- not be mailed "you've been accepted".
SELECT p.id, p.user_id, p.registration_status, p.acceptance_email_sent_at, a.email,
       EXISTS (SELECT 1 FROM hackathon_ban b WHERE b.email = lower(btrim(a.email))) AS banned
FROM hackathon_participant p
JOIN "user" a ON a.id = p.user_id
WHERE p.id = ANY(@ids::uuid[]) AND p.hackathon_id = @hackathon_id::uuid
ORDER BY p.registered_at, p.id;

-- name: MassAccept :exec
-- Somebody already checked in stays checked in, which submitting a project needs.
UPDATE hackathon_participant
SET registration_status = 'approved', updated_at = @now,
    approved_at = CASE WHEN registration_status <> 'approved' THEN @now ELSE approved_at END
WHERE id = ANY(@ids::uuid[])
  AND hackathon_id = @hackathon_id::uuid
  AND registration_status <> 'checked_in'
  AND NOT EXISTS (
    SELECT 1 FROM "user" u JOIN hackathon_ban b ON b.email = lower(btrim(u.email)) WHERE u.id = hackathon_participant.user_id);

-- name: MassClaimMail :execrows
-- Marks one person as emailed before their mail goes, so overlapping sends and a
-- rerun of one that died partway do not mail them twice. It takes the row only
-- while the mark is still the one this send read (none, or the earlier send's
-- when resending).
UPDATE hackathon_participant SET acceptance_email_sent_at = @now::pg_catalog.timestamptz
WHERE id = @id::uuid
  AND acceptance_email_sent_at IS NOT DISTINCT FROM sqlc.narg('was')::pg_catalog.timestamptz
  AND registration_status <> 'rejected';

-- name: MassReleaseMail :exec
-- Puts the mark back after a mail that did not go.
UPDATE hackathon_participant SET acceptance_email_sent_at = sqlc.narg('was')::pg_catalog.timestamptz
WHERE id = @id::uuid AND acceptance_email_sent_at = @now::pg_catalog.timestamptz;

-- name: AnalyticsByStatus :many
SELECT registration_status AS status, count(*)::int AS count
FROM hackathon_participant WHERE hackathon_id = $1 GROUP BY registration_status;

-- name: AnalyticsByShirtSize :many
SELECT shirt_size AS size, count(*)::int AS count
FROM hackathon_participant WHERE hackathon_id = $1 GROUP BY shirt_size;

-- name: AnalyticsDietary :many
-- unnest, so each restriction counts once.
SELECT btrim(r)::text AS restriction, count(*)::int AS count
FROM hackathon_participant p, unnest(p.dietary_restrictions) AS r
WHERE p.hackathon_id = $1
GROUP BY 1;

-- name: BansList :many
-- Ban emails are lowercased and some older user rows are not.
SELECT b.id, b.email, b.reason, b.created_at,
       a.name AS account_name, (a.id IS NOT NULL)::bool AS has_account,
       s.name AS banned_by_name, s.email AS banned_by_email
FROM hackathon_ban b
LEFT JOIN LATERAL (SELECT u.id, u.name FROM "user" u WHERE lower(u.email) = b.email ORDER BY u.id LIMIT 1) a ON true
LEFT JOIN "user" s ON s.id = b.banned_by
ORDER BY b.created_at DESC, b.id;

-- name: BansUpsert :one
-- Banning again updates the reason instead of failing on the unique email.
INSERT INTO hackathon_ban (email, reason, banned_by)
VALUES (@email, @reason, @banned_by)
ON CONFLICT (email) DO UPDATE SET reason = excluded.reason, banned_by = excluded.banned_by
RETURNING id, email, reason, banned_by, created_at;

-- name: BansRejectParticipants :many
-- The ban covers every hackathon, so it rejects in every one that is still
-- running; finished ones stay as the record of who took part.
UPDATE hackathon_participant
SET registration_status = 'rejected', updated_at = @now
WHERE registration_status <> 'rejected'
  AND user_id IN (SELECT id FROM "user" WHERE lower(btrim(email)) = @email::text)
  AND hackathon_id IN (SELECT id FROM hackathon WHERE status NOT IN ('completed', 'cancelled'))
RETURNING id, user_id, hackathon_id;

-- name: BansDeclineVolunteers :many
-- Or an approved application would keep the volunteer role.
UPDATE hackathon_volunteer_application
SET status = 'declined', reviewed_by_id = @reviewer::text, reviewed_at = @now, updated_at = @now,
    checked_in_at = NULL, checked_in_by_id = NULL
WHERE status IN ('pending', 'approved')
  AND user_id IN (SELECT id FROM "user" WHERE lower(email) = @email::text)
  AND hackathon_id IN (SELECT id FROM hackathon WHERE status NOT IN ('completed', 'cancelled'))
RETURNING user_id;

-- name: BansDeactivateJudges :many
-- Or an approved judge could still be checked in and grade. Pending rows too: it
-- drops their approval date, and waits out an approval in flight. Grades stay.
UPDATE judge
SET is_active = false, approve_on = NULL, approved_at = NULL, checked_in_at = NULL, checked_in_by_id = NULL, spot_accepted_at = NULL
WHERE user_id IN (SELECT id FROM "user" WHERE lower(btrim(email)) = @email::text)
  AND hackathon_id IN (SELECT id FROM hackathon WHERE status NOT IN ('completed', 'cancelled'))
RETURNING id, user_id, hackathon_id;

-- name: BansLift :many
DELETE FROM hackathon_ban WHERE email = $1 RETURNING id;

-- name: RemindersClaim :many
-- Takes the right to mail a batch of drafts: the oldest that were last saved at or
-- before the cutoff, never mailed, on an open edition with its deadline ahead,
-- whose owner has no application, no judge row for it and no ban. Every condition
-- that can change under us is repeated in the outer WHERE: Postgres re-checks only
-- that after waiting on a row lock, not the subquery, so a draft saved or mailed
-- in between fails it there. Bans are keyed by trimmed, lowercased address.
UPDATE hackathon_application_draft
SET reminder_sent_at = @now
WHERE id IN (
    SELECT d.id
    FROM hackathon_application_draft d
    JOIN hackathon h ON h.id = d.hackathon_id
    JOIN "user" u ON u.id = d.user_id
    WHERE d.reminder_sent_at IS NULL
      AND d.updated_at <= @cutoff
      AND h.status = 'open'
      AND (h.registration_deadline IS NULL OR h.registration_deadline > @now)
      AND NOT EXISTS (SELECT 1 FROM hackathon_participant p WHERE p.hackathon_id = d.hackathon_id AND p.user_id = d.user_id)
      AND NOT EXISTS (SELECT 1 FROM judge j WHERE j.hackathon_id = d.hackathon_id AND j.user_id = d.user_id)
      AND NOT EXISTS (SELECT 1 FROM hackathon_ban b WHERE b.email = lower(trim(u.email)))
    ORDER BY d.updated_at ASC
    LIMIT @batch::int)
  AND reminder_sent_at IS NULL
  AND updated_at <= @cutoff
RETURNING id;

-- name: RemindersRecipients :many
SELECT d.id, d.hackathon_id, h.name AS hackathon_name, h.registration_deadline AS deadline, u.email
FROM hackathon_application_draft d
JOIN hackathon h ON h.id = d.hackathon_id
JOIN "user" u ON u.id = d.user_id
WHERE d.id = ANY(@ids::uuid[]);

-- name: RemindersRelease :exec
-- Only our own stamp: a run that has since claimed one of these keeps its.
UPDATE hackathon_application_draft
SET reminder_sent_at = NULL
WHERE id = ANY(@ids::uuid[]) AND reminder_sent_at = @now;
