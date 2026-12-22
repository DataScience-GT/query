-- The daily cleanup (internal/cleanup). Each rule is a removal of one batch and a
-- count of what is due, with the same WHERE. FOR UPDATE makes the removal judge
-- the newest version of a row, and SKIP LOCKED leaves a row somebody is using to
-- the next run, so no run waits on a lock and two at once do not collide.

-- name: CleanupSessions :execrows
DELETE FROM session WHERE "sessionToken" = ANY(ARRAY(
  SELECT s."sessionToken" FROM session s
  WHERE s.expires < @before::timestamp with time zone
  LIMIT @batch::int
  FOR UPDATE SKIP LOCKED));

-- name: CleanupSessionsDue :one
SELECT count(*) FROM session s
WHERE s.expires < @before::timestamp with time zone;

-- name: CleanupCodes :execrows
-- Sign-in codes and links. No lock or rate limit is kept here: see
-- auth_code_throttle below.
DELETE FROM "verificationToken" WHERE ctid = ANY(ARRAY(
  SELECT v.ctid FROM "verificationToken" v
  WHERE v.expires < @before::timestamp with time zone
  LIMIT @batch::int
  FOR UPDATE SKIP LOCKED));

-- name: CleanupCodesDue :one
SELECT count(*) FROM "verificationToken" v
WHERE v.expires < @before::timestamp with time zone;

-- name: CleanupThrottles :execrows
-- Only a row that reads the same as no row. The issue window is at most a UTC day
-- and the failure window 24 hours, so both are long over. lockouts never decays:
-- it doubles the address's next lock until a sign-in clears it, so a row holding
-- one is kept.
DELETE FROM auth_code_throttle WHERE identifier = ANY(ARRAY(
  SELECT t.identifier FROM auth_code_throttle t
  WHERE t.lockouts = 0
    AND (t.locked_until IS NULL OR t.locked_until < @before::timestamp with time zone)
    AND t.issue_window_start < @before::timestamp with time zone
    AND t.failure_window_start < @before::timestamp with time zone
  LIMIT @batch::int
  FOR UPDATE SKIP LOCKED));

-- name: CleanupThrottlesDue :one
SELECT count(*) FROM auth_code_throttle t
WHERE t.lockouts = 0
  AND (t.locked_until IS NULL OR t.locked_until < @before::timestamp with time zone)
  AND t.issue_window_start < @before::timestamp with time zone
  AND t.failure_window_start < @before::timestamp with time zone;

-- name: CleanupResumes :execrows
-- The row stays; only the PDF goes. The initiative is locked too, so one being
-- restored from the archive is judged as it now is.
UPDATE initiative_application
SET resume_data = NULL, resume_file_name = NULL, resume_uploaded_at = NULL
WHERE id = ANY(ARRAY(
  SELECT a.id FROM initiative_application a
  JOIN initiative i ON i.id = a.initiative_id
  WHERE a.resume_data IS NOT NULL
    AND ((a.status IN ('accepted', 'rejected') AND a.decided_at < @before::timestamp with time zone)
      OR (a.status = 'withdrawn' AND a.withdrawn_at < @before::timestamp with time zone)
      OR i.archived_at < @before::timestamp with time zone)
  LIMIT @batch::int
  FOR UPDATE OF a SKIP LOCKED
  FOR SHARE OF i SKIP LOCKED));

-- name: CleanupResumesDue :one
SELECT count(*) FROM initiative_application a
JOIN initiative i ON i.id = a.initiative_id
WHERE a.resume_data IS NOT NULL
  AND ((a.status IN ('accepted', 'rejected') AND a.decided_at < @before::timestamp with time zone)
    OR (a.status = 'withdrawn' AND a.withdrawn_at < @before::timestamp with time zone)
    OR i.archived_at < @before::timestamp with time zone);

-- name: CleanupDrafts :execrows
DELETE FROM hackathon_application_draft WHERE id = ANY(ARRAY(
  SELECT d.id FROM hackathon_application_draft d
  JOIN hackathon h ON h.id = d.hackathon_id
  WHERE h.end_date < @before::timestamp with time zone
  LIMIT @batch::int
  FOR UPDATE OF d SKIP LOCKED
  FOR SHARE OF h SKIP LOCKED));

-- name: CleanupDraftsDue :one
SELECT count(*) FROM hackathon_application_draft d
JOIN hackathon h ON h.id = d.hackathon_id
WHERE h.end_date < @before::timestamp with time zone;
