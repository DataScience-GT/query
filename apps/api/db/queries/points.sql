-- name: LockParticipantForCheckIn :one
-- No key update: enough to queue one person's check-ins behind each other without
-- holding up other writes that reference the row.
SELECT id FROM hackathon_participant WHERE id = $1 FOR NO KEY UPDATE;

-- name: ParticipantAttendance :many
-- One participant's check-ins with the event each was for.
SELECT e.id AS event_id, e.name AS event_name, e.type AS event_type, e.start_time, e.end_time, a.checked_in_at
FROM hackathon_event_attendee a
JOIN hackathon_event e ON e.id = a.event_id
WHERE a.participant_id = $1;

-- name: InsertEventAttendance :exec
INSERT INTO hackathon_event_attendee (event_id, participant_id, points_awarded, method, checked_in_by_id, checked_in_at)
VALUES (sqlc.arg(event_id), sqlc.arg(participant_id), sqlc.arg(points_awarded), sqlc.arg(method), sqlc.narg(checked_in_by_id), sqlc.arg(checked_in_at)::pg_catalog.timestamptz);

-- name: SetEventCheckInCode :exec
UPDATE hackathon_event SET check_in_code = sqlc.arg(check_in_code)::text, updated_at = sqlc.arg(updated_at)::pg_catalog.timestamptz WHERE id = sqlc.arg(id);

-- name: ParticipantTotals :one
-- The three sums a balance is made of, in one statement.
SELECT
  (SELECT coalesce(sum(points_awarded), 0) FROM hackathon_event_attendee WHERE participant_id = p.id)::int AS awarded,
  (SELECT coalesce(sum(delta), 0) FROM hackathon_point_adjustment WHERE participant_id = p.id)::int AS adjusted,
  (SELECT coalesce(sum(total), 0) FROM hackathon_store_purchase WHERE participant_id = p.id AND voided_at IS NULL)::int AS spent
FROM hackathon_participant p
WHERE p.id = $1;

-- name: EditionTotals :many
-- The same sums for many participants of one edition, one row each. A null
-- participant_ids is everyone in the edition.
SELECT t.participant_id::uuid AS participant_id,
  coalesce(sum(t.awarded), 0)::int AS awarded,
  coalesce(sum(t.adjusted), 0)::int AS adjusted,
  coalesce(sum(t.spent), 0)::int AS spent
FROM (
  SELECT a.participant_id, coalesce(a.points_awarded, 0) AS awarded, 0 AS adjusted, 0 AS spent
  FROM hackathon_event_attendee a
  JOIN hackathon_event e ON e.id = a.event_id
  WHERE e.hackathon_id = sqlc.arg(hackathon_id)
    AND (sqlc.narg(participant_ids)::uuid[] IS NULL OR a.participant_id = ANY(sqlc.narg(participant_ids)::uuid[]))
  UNION ALL
  SELECT j.participant_id, 0, j.delta, 0
  FROM hackathon_point_adjustment j
  WHERE j.hackathon_id = sqlc.arg(hackathon_id)
    AND (sqlc.narg(participant_ids)::uuid[] IS NULL OR j.participant_id = ANY(sqlc.narg(participant_ids)::uuid[]))
  UNION ALL
  -- A purchase outlives a deleted registration with no participant.
  SELECT s.participant_id, 0, 0, s.total
  FROM hackathon_store_purchase s
  WHERE s.hackathon_id = sqlc.arg(hackathon_id)
    AND s.voided_at IS NULL
    AND s.participant_id IS NOT NULL
    AND (sqlc.narg(participant_ids)::uuid[] IS NULL OR s.participant_id = ANY(sqlc.narg(participant_ids)::uuid[]))
) t
GROUP BY t.participant_id;

-- name: CheckedInParticipants :many
SELECT p.id, p.user_id, p.first_name, p.last_name, u.name AS account_name, u.email
FROM hackathon_participant p
JOIN "user" u ON u.id = p.user_id
WHERE p.hackathon_id = $1 AND p.registration_status = 'checked_in';

-- name: LedgerAttendance :many
SELECT a.id, a.event_id, e.name AS event_name, e.start_time AS event_start_time, a.checked_in_at, a.points_awarded, a.method, a.checked_in_by_id
FROM hackathon_event_attendee a
JOIN hackathon_event e ON e.id = a.event_id
WHERE a.participant_id = $1
ORDER BY a.checked_in_at DESC;

-- name: LedgerAdjustments :many
SELECT id, delta, reason, actor_id, created_at
FROM hackathon_point_adjustment
WHERE participant_id = $1
ORDER BY created_at DESC;

-- name: LedgerPurchases :many
SELECT id, item_name, unit_price, quantity, total, actor_id, created_at, voided_at, voided_by_id, void_reason, restocked
FROM hackathon_store_purchase
WHERE participant_id = $1
ORDER BY created_at DESC;

-- name: SearchAcceptedParticipants :many
-- Accepted participants whose name or email contains the pattern, which the
-- caller has escaped. Pending, waitlisted and rejected people cannot attend or
-- spend, so they are not offered.
SELECT p.id, p.first_name, p.last_name, p.registration_status, u.name AS account_name, u.email
FROM hackathon_participant p
JOIN "user" u ON u.id = p.user_id
WHERE p.hackathon_id = sqlc.arg(hackathon_id)
  AND p.registration_status IN ('approved', 'checked_in')
  AND (
    p.first_name ILIKE sqlc.arg(pattern)::text
    OR p.last_name ILIKE sqlc.arg(pattern)::text
    OR concat_ws(' ', p.first_name, p.last_name) ILIKE sqlc.arg(pattern)::text
    OR u.name ILIKE sqlc.arg(pattern)::text
    OR u.email ILIKE sqlc.arg(pattern)::text
  )
ORDER BY p.first_name ASC, p.last_name ASC, p.id ASC
LIMIT sqlc.arg(row_limit);
