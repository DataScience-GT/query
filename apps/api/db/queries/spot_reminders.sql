-- Reminders to accept a spot (internal/reminders/accept.go). Each claim takes the
-- right to mail one person in one statement, the longest waiting first. A row
-- another claim holds is skipped, and one stamped since the statement began fails
-- the conditions when they are read again, so no two runs take the same reminder.
-- A stamp older than approved_at belongs to an approval since taken back, so it
-- counts for nothing. Bans are keyed by trimmed, lowercased address.

-- name: SpotReminderClaimJudge :one
-- An approved judge who has neither accepted nor said they can't come, in a public
-- edition: /judge offers the answer for no other.
WITH due AS (
  SELECT j.id, j.spot_reminded_at, j.spot_reminder_count, btrim(j.email)::text AS email, h.name AS hackathon_name
  FROM judge j
  JOIN hackathon h ON h.id = j.hackathon_id
  JOIN "user" u ON u.id = j.user_id
  WHERE j.is_active AND j.spot_accepted_at IS NULL AND j.can_attend_in_person IS DISTINCT FROM false
    AND j.checked_in_at IS NULL
    AND btrim(coalesce(j.email, '')) <> ''
    AND coalesce(j.approved_at, j.created_at) <= @approved_by::pg_catalog.timestamptz
    AND (j.spot_reminded_at IS NULL OR j.spot_reminded_at < j.approved_at
      OR (j.spot_reminded_at <= @reminded_by::pg_catalog.timestamptz AND j.spot_reminder_count < @most::int))
    AND h.is_public
    AND h.status IN ('announced', 'open', 'closed', 'in_progress') AND h.start_date > @now::pg_catalog.timestamptz
    AND NOT EXISTS (SELECT 1 FROM hackathon_ban b WHERE b.email = lower(btrim(u.email)))
  ORDER BY coalesce(j.spot_reminded_at, j.approved_at, j.created_at), j.id
  LIMIT 1
  FOR UPDATE OF j SKIP LOCKED
)
UPDATE judge
SET spot_reminded_at = @now::pg_catalog.timestamptz,
    spot_reminder_count = CASE WHEN due.spot_reminded_at < judge.approved_at THEN 1 ELSE judge.spot_reminder_count + 1 END
FROM due
WHERE judge.id = due.id
RETURNING judge.id, due.email, due.hackathon_name, due.spot_reminded_at AS was_at, due.spot_reminder_count AS was_count;

-- name: SpotReminderReleaseJudge :exec
-- Only our own stamp, put back as it was.
UPDATE judge
SET spot_reminded_at = sqlc.narg(was_at), spot_reminder_count = @was_count
WHERE id = @id AND spot_reminded_at = @now::pg_catalog.timestamptz;

-- name: SpotReminderClaimHacker :one
-- An accepted hacker who was sent the acceptance email and has not confirmed.
WITH due AS (
  SELECT p.id, p.spot_reminded_at, p.spot_reminder_count, u.email::text AS email, p.hackathon_id, h.name AS hackathon_name
  FROM hackathon_participant p
  JOIN hackathon h ON h.id = p.hackathon_id
  JOIN "user" u ON u.id = p.user_id
  WHERE p.registration_status = 'approved' AND p.attendance_confirmed_at IS NULL AND p.checked_in_at IS NULL
    AND p.acceptance_email_sent_at IS NOT NULL
    AND btrim(coalesce(u.email, '')) <> ''
    AND greatest(p.acceptance_email_sent_at, p.approved_at) <= @approved_by::pg_catalog.timestamptz
    AND (p.spot_reminded_at IS NULL OR p.spot_reminded_at < p.approved_at
      OR (p.spot_reminded_at <= @reminded_by::pg_catalog.timestamptz AND p.spot_reminder_count < @most::int))
    AND h.status IN ('announced', 'open', 'closed', 'in_progress') AND h.start_date > @now::pg_catalog.timestamptz
    AND NOT EXISTS (SELECT 1 FROM hackathon_ban b WHERE b.email = lower(btrim(u.email)))
  ORDER BY coalesce(p.spot_reminded_at, p.approved_at, p.acceptance_email_sent_at), p.id
  LIMIT 1
  FOR UPDATE OF p SKIP LOCKED
)
UPDATE hackathon_participant
SET spot_reminded_at = @now::pg_catalog.timestamptz,
    spot_reminder_count = CASE WHEN due.spot_reminded_at < hackathon_participant.approved_at THEN 1
      ELSE hackathon_participant.spot_reminder_count + 1 END
FROM due
WHERE hackathon_participant.id = due.id
RETURNING hackathon_participant.id, due.email, due.hackathon_id, due.hackathon_name,
  due.spot_reminded_at AS was_at, due.spot_reminder_count AS was_count;

-- name: SpotReminderReleaseHacker :exec
UPDATE hackathon_participant
SET spot_reminded_at = sqlc.narg(was_at), spot_reminder_count = @was_count
WHERE id = @id AND spot_reminded_at = @now::pg_catalog.timestamptz;
