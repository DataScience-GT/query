-- Each cleanup rule is a removal of one batch and a count with the same WHERE.
-- FOR UPDATE judges the newest version of a row. SKIP LOCKED leaves a row in use
-- to the next run, so no run waits and two at once do not collide.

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
-- Lockouts and rate limits are not read from here: see CleanupThrottles.
DELETE FROM "verificationToken" WHERE ctid = ANY(ARRAY(
  SELECT v.ctid FROM "verificationToken" v
  WHERE v.expires < @before::timestamp with time zone
  LIMIT @batch::int
  FOR UPDATE SKIP LOCKED));

-- name: CleanupCodesDue :one
SELECT count(*) FROM "verificationToken" v
WHERE v.expires < @before::timestamp with time zone;

-- name: CleanupThrottles :execrows
-- Only a row that reads the same as no row. lockouts never decays and doubles
-- the address's next lock until a sign-in clears it, so such a row is kept.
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

-- name: CleanupResumes :many
-- The row stays; only the PDF goes. The initiative is locked so that one being
-- restored is judged as it now is. Returns the key of each object to delete,
-- null for a resume that was in the row. Without a bucket an object cannot be
-- deleted, so its row is left. MATERIALIZED, so the limit holds.
-- shortcut: scans the table, add a partial index if this takes seconds.
WITH due AS MATERIALIZED (
  SELECT a.id, a.resume_key FROM initiative_application a
  JOIN initiative i ON i.id = a.initiative_id
  WHERE (a.resume_data IS NOT NULL OR a.resume_key IS NOT NULL)
    AND (a.resume_key IS NULL OR @bucket::bool)
    AND ((a.status IN ('accepted', 'rejected') AND a.decided_at < @before::timestamp with time zone)
      OR (a.status = 'withdrawn' AND a.withdrawn_at < @before::timestamp with time zone)
      OR i.archived_at < @before::timestamp with time zone)
  LIMIT @batch::int
  FOR UPDATE OF a SKIP LOCKED
  FOR SHARE OF i SKIP LOCKED)
UPDATE initiative_application u
SET resume_data = NULL, resume_key = NULL, resume_file_name = NULL, resume_uploaded_at = NULL
FROM due
WHERE u.id = due.id
RETURNING due.resume_key;

-- name: CleanupResumesDue :one
SELECT count(*) FROM initiative_application a
JOIN initiative i ON i.id = a.initiative_id
WHERE (a.resume_data IS NOT NULL OR a.resume_key IS NOT NULL)
  AND ((a.status IN ('accepted', 'rejected') AND a.decided_at < @before::timestamp with time zone)
    OR (a.status = 'withdrawn' AND a.withdrawn_at < @before::timestamp with time zone)
    OR i.archived_at < @before::timestamp with time zone);

-- name: CleanupDrafts :execrows
-- end_date is typed by hand, and an edition reopened with old dates still takes
-- drafts, so the draft has to be old too.
DELETE FROM hackathon_application_draft WHERE id = ANY(ARRAY(
  SELECT d.id FROM hackathon_application_draft d
  JOIN hackathon h ON h.id = d.hackathon_id
  WHERE h.end_date < @before::timestamp with time zone
    AND d.updated_at < @before::timestamp with time zone
  LIMIT @batch::int
  FOR UPDATE OF d SKIP LOCKED
  FOR SHARE OF h SKIP LOCKED));

-- name: CleanupDraftsDue :one
SELECT count(*) FROM hackathon_application_draft d
JOIN hackathon h ON h.id = d.hackathon_id
WHERE h.end_date < @before::timestamp with time zone
  AND d.updated_at < @before::timestamp with time zone;
