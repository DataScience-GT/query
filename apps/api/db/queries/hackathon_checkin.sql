-- name: CheckInEventInHackathon :one
-- Scoped through the event's own hackathon, so an event of another edition answers
-- like one that does not exist.
SELECT id FROM hackathon_event WHERE id = $1 AND hackathon_id = $2;

-- name: CheckInEvent :one
SELECT * FROM hackathon_event WHERE id = $1 AND hackathon_id = $2;

-- name: CheckInEventByID :one
SELECT * FROM hackathon_event WHERE id = $1;

-- name: CheckInEventAttendees :many
SELECT a.id, a.event_id, a.participant_id, a.checked_in_at, a.points_awarded, a.method, a.checked_in_by_id,
  p.first_name, p.last_name, u.name AS account_name, u.email
FROM hackathon_event_attendee a
JOIN hackathon_participant p ON p.id = a.participant_id
JOIN "user" u ON u.id = p.user_id
WHERE a.event_id = sqlc.arg(event_id)
ORDER BY a.checked_in_at DESC, a.id DESC
LIMIT sqlc.arg(row_limit) OFFSET sqlc.arg(row_offset);

-- name: CheckInEventAttendeeCount :one
SELECT count(*)::int FROM hackathon_event_attendee WHERE event_id = $1;

-- name: CheckInLockParticipant :one
-- Locked as a sale and a recorded scan lock it, so a purchase that sums this
-- person's points cannot spend from an attendance row that is being removed.
SELECT id FROM hackathon_participant WHERE id = $1 FOR UPDATE;

-- name: CheckInDeleteAttendance :many
-- RETURNING rather than a preceding existence check: it names the row this
-- statement removed, so a scan already undone reads as nothing to undo.
DELETE FROM hackathon_event_attendee WHERE event_id = $1 AND participant_id = $2
RETURNING id, points_awarded;

-- name: CheckInParticipant :one
SELECT p.id, p.user_id, p.registration_status, p.checked_in_at, p.first_name, p.last_name, u.name AS account_name, u.email
FROM hackathon_participant p
JOIN "user" u ON u.id = p.user_id
WHERE p.id = $1 AND p.hackathon_id = $2;

-- name: CheckInHasAttended :one
SELECT EXISTS (SELECT 1 FROM hackathon_event_attendee WHERE event_id = $1 AND participant_id = $2);

-- name: CheckInPromoteParticipant :one
-- The status is in the WHERE and not only in the earlier read: a rejection landing
-- between the two would otherwise be overwritten. The arrival time is stamped
-- once.
UPDATE hackathon_participant
SET registration_status = 'checked_in', checked_in_at = coalesce(checked_in_at, sqlc.arg(at)::pg_catalog.timestamptz), updated_at = sqlc.arg(at)::pg_catalog.timestamptz
WHERE id = sqlc.arg(id) AND registration_status = 'approved'
RETURNING id;

-- name: CheckInAttended :many
-- Which of these participants are already in the event.
SELECT participant_id FROM hackathon_event_attendee WHERE event_id = $1 AND participant_id = ANY(sqlc.arg(participant_ids)::uuid[]);

-- name: CheckInHackathonStatus :one
SELECT status FROM hackathon WHERE id = $1;

-- name: CheckInInsertEvent :one
INSERT INTO hackathon_event (hackathon_id, name, description, type, location, start_time, end_time, points, self_check_in)
VALUES (sqlc.arg(hackathon_id), sqlc.arg(name), sqlc.narg(description), sqlc.arg(type), sqlc.arg(location), sqlc.arg(start_time), sqlc.arg(end_time), sqlc.arg(points), sqlc.arg(self_check_in))
RETURNING *;

-- name: CheckInUpdateEvent :one
-- A field left out stays as it was.
UPDATE hackathon_event SET
  name = coalesce(sqlc.narg(name)::text, name),
  description = coalesce(sqlc.narg(description)::text, description),
  type = coalesce(sqlc.narg(type)::text, type),
  location = coalesce(sqlc.narg(location)::text, location),
  start_time = coalesce(sqlc.narg(start_time)::pg_catalog.timestamptz, start_time),
  end_time = coalesce(sqlc.narg(end_time)::pg_catalog.timestamptz, end_time),
  points = coalesce(sqlc.narg(points)::int, points),
  self_check_in = coalesce(sqlc.narg(self_check_in)::boolean, self_check_in),
  updated_at = sqlc.arg(updated_at)::pg_catalog.timestamptz
WHERE id = sqlc.arg(id)
RETURNING *;

-- name: CheckInDeleteEvent :exec
-- hackathon_event_attendee cascades off this row.
DELETE FROM hackathon_event WHERE id = $1;

-- name: CheckInClearCode :exec
UPDATE hackathon_event SET check_in_code = NULL, updated_at = sqlc.arg(updated_at)::pg_catalog.timestamptz WHERE id = sqlc.arg(id);

-- name: CheckInPublicEvents :many
-- The public schedule. Never the check-in code: a code anyone can read is points
-- for anyone who never came.
SELECT id, hackathon_id, name, description, type, location, start_time, end_time, points, self_check_in, created_at, updated_at
FROM hackathon_event
WHERE hackathon_id = $1
ORDER BY start_time ASC, id ASC;

-- name: CheckInEventsWithCodes :many
SELECT * FROM hackathon_event WHERE hackathon_id = $1 ORDER BY start_time ASC, id ASC;

-- name: CheckInAttendeeCounts :many
-- Counted in the database rather than by loading rows: every attendee's phone
-- polls the schedule. An event nobody has scanned into has no row here.
SELECT a.event_id, count(*)::int AS count
FROM hackathon_event_attendee a
JOIN hackathon_event e ON e.id = a.event_id
WHERE e.hackathon_id = $1
GROUP BY a.event_id;
