-- name: EventByQR :one
SELECT * FROM event WHERE qr_code = $1;

-- name: EventByID :one
SELECT * FROM event WHERE id = $1;

-- name: DoorState :one
-- What the door asks of a user besides the event: their member row, and whether
-- they are already in. A user with neither still gets one row.
SELECT
  m.id AS member_id, m.bootcamp_term AS member_bootcamp_term,
  EXISTS (SELECT 1 FROM event_check_in c WHERE c.event_id = $1 AND c.user_id = $2) AS checked_in
FROM (SELECT 1) AS one
LEFT JOIN member m ON m.user_id = $2;

-- name: LockEvent :exec
-- Serialises the capacity check of a capped event.
SELECT id FROM event WHERE id = $1 FOR UPDATE;

-- name: CountEventCheckIns :one
SELECT count(*)::int FROM event_check_in WHERE event_id = $1;

-- name: InsertEventCheckIn :exec
INSERT INTO event_check_in (event_id, user_id, member_id, check_in_method)
VALUES ($1, $2, $3, $4);

-- name: CreateEvent :one
INSERT INTO event (title, description, location, event_date, qr_code, created_by_id, max_check_ins, bootcamp_week, bootcamp_term, bootcamp_only)
VALUES ($1, sqlc.narg('description'), sqlc.narg('location'), $2, gen_random_uuid()::text, $3, sqlc.narg('max_check_ins'), sqlc.narg('bootcamp_week'), sqlc.narg('bootcamp_term'), COALESCE(sqlc.narg('bootcamp_only')::bool, false))
RETURNING *;

-- name: UpdateEvent :one
-- A field left NULL is left as it was, except those with a set_ flag: the flag
-- says the caller named it, and NULL then clears it.
UPDATE event SET
  title = COALESCE(sqlc.narg('title'), title),
  description = CASE WHEN sqlc.arg('set_description')::bool THEN sqlc.narg('description')::text ELSE description END,
  location = CASE WHEN sqlc.arg('set_location')::bool THEN sqlc.narg('location')::text ELSE location END,
  event_date = COALESCE(sqlc.narg('event_date'), event_date),
  max_check_ins = CASE WHEN sqlc.arg('set_max_check_ins')::bool THEN sqlc.narg('max_check_ins')::int ELSE max_check_ins END,
  bootcamp_week = CASE WHEN sqlc.arg('set_bootcamp')::bool THEN sqlc.narg('bootcamp_week')::int ELSE bootcamp_week END,
  bootcamp_term = CASE WHEN sqlc.arg('set_bootcamp')::bool THEN sqlc.narg('bootcamp_term')::text ELSE bootcamp_term END,
  bootcamp_only = COALESCE(sqlc.narg('bootcamp_only')::bool, bootcamp_only),
  updated_at = sqlc.arg('now')
WHERE id = sqlc.arg('id')
RETURNING *;

-- name: RegenerateEventQR :one
UPDATE event SET qr_code = gen_random_uuid()::text, updated_at = $2 WHERE id = $1 RETURNING *;

-- name: ToggleEventCheckIn :one
UPDATE event SET check_in_enabled = $2, updated_at = $3 WHERE id = $1 RETURNING *;

-- name: DeleteEvent :exec
-- The check-ins go with it, by their foreign key.
DELETE FROM event WHERE id = $1;

-- name: ListAllEvents :many
SELECT sqlc.embed(e), u.name AS creator_name, u.email AS creator_email,
  (SELECT count(*) FROM event_check_in c WHERE c.event_id = e.id)::int AS current_check_ins
FROM event e
JOIN "user" u ON u.id = e.created_by_id
ORDER BY e.event_date DESC
LIMIT 100;

-- name: ListPublicEvents :many
-- The fifty newest, counted in the same read. The id breaks ties, so the page
-- and its counts are the same fifty. Staff prepare next_term ahead; its sessions
-- are not public yet.
SELECT e.id, e.title, e.description, e.location, e.event_date, e.check_in_enabled,
  e.max_check_ins, e.bootcamp_week, e.kind,
  (SELECT count(*) FROM event_check_in c WHERE c.event_id = e.id)::int AS current_check_ins
FROM (SELECT * FROM event WHERE bootcamp_term IS DISTINCT FROM sqlc.arg('next_term')::text
  ORDER BY event_date DESC, id DESC LIMIT 50) e
ORDER BY e.event_date DESC, e.id DESC;

-- name: EventCheckInsWithPeople :many
-- Every check-in of an event, newest first, with who and which member row.
SELECT c.id, c.event_id, c.user_id, c.member_id, c.check_in_method, c.checked_in_at,
  u.name AS user_name, u.email AS user_email, u.image AS user_image,
  m.first_name AS member_first_name, m.last_name AS member_last_name
FROM event_check_in c
JOIN "user" u ON u.id = c.user_id
LEFT JOIN member m ON m.id = c.member_id
WHERE c.event_id = $1
ORDER BY c.checked_in_at DESC, c.id DESC;

-- name: EventAttendees :many
SELECT c.id, c.event_id, c.user_id, c.member_id, c.check_in_method, c.checked_in_at,
  u.name AS user_name, u.email AS user_email
FROM event_check_in c
JOIN "user" u ON u.id = c.user_id
WHERE c.event_id = $1
ORDER BY c.checked_in_at DESC, c.id DESC
LIMIT $2 OFFSET $3;

-- name: UserByLowerEmail :one
-- Served by user_email_lower_unique_idx.
SELECT id, name, email FROM "user" WHERE lower(email) = $1;

-- name: MemberIDByUser :one
SELECT id FROM member WHERE user_id = $1;

-- name: MemberByPass :one
SELECT id, user_id, first_name, last_name, is_active, membership_end_date
FROM member WHERE pass_code = $1;

-- name: RemoveEventCheckIn :one
DELETE FROM event_check_in WHERE event_id = $1 AND user_id = $2 RETURNING id;

-- name: HeldClubEvents :many
-- Club meetings that have happened since from (NULL is all of them), with their turnout.
SELECT e.id, e.title, e.location, e.event_date, e.max_check_ins, count(c.id)::int AS check_ins
FROM event e
LEFT JOIN event_check_in c ON c.event_id = e.id
WHERE e.kind = 'club' AND e.event_date <= sqlc.arg('now') AND (sqlc.narg('from')::timestamptz IS NULL OR e.event_date >= sqlc.narg('from')::timestamptz)
GROUP BY e.id
ORDER BY e.event_date DESC;

-- name: ClubAttendees :many
-- One row per person who came to a held meeting. Grouped on the two primary
-- keys, so their other columns can be selected as they are: a user holds at most
-- one member row.
SELECT u.id AS user_id, u.name AS user_name, u.email, m.first_name, m.last_name,
  coalesce(bool_or(m.is_active = true AND m.membership_end_date > sqlc.arg('now')), false)::bool AS is_member,
  count(c.id)::int AS events_attended, max(e.event_date)::timestamptz AS last_attended
FROM event_check_in c
JOIN event e ON e.id = c.event_id
JOIN "user" u ON u.id = c.user_id
LEFT JOIN member m ON m.user_id = c.user_id
WHERE e.kind = 'club' AND e.event_date <= sqlc.arg('now') AND (sqlc.narg('from')::timestamptz IS NULL OR e.event_date >= sqlc.narg('from')::timestamptz)
GROUP BY u.id, m.id
ORDER BY count(c.id) DESC, max(e.event_date) DESC;

-- name: ActiveMemberCount :one
SELECT count(*)::int FROM member WHERE is_active = true AND membership_end_date > $1;

-- name: MyEventCheckIns :many
SELECT c.id, c.event_id, c.user_id, c.member_id, c.check_in_method, c.checked_in_at,
  e.id AS event_row_id, e.title, e.description, e.location, e.event_date, e.kind
FROM event_check_in c
JOIN event e ON e.id = c.event_id
WHERE c.user_id = $1
ORDER BY c.checked_in_at DESC
LIMIT 50;

-- name: MyEventCount :one
SELECT count(*)::int FROM event_check_in WHERE user_id = $1;
