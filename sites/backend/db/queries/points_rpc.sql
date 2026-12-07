-- name: PointsLockParticipant :one
-- Locked as a purchase locks it, so a deduction and a purchase for the same
-- person are decided one after the other.
SELECT id FROM hackathon_participant WHERE id = $1 AND hackathon_id = $2 FOR UPDATE;

-- name: PointsInsertAdjustment :one
INSERT INTO hackathon_point_adjustment (hackathon_id, participant_id, delta, reason, actor_id)
VALUES ($1, $2, $3, $4, $5)
RETURNING *;

-- name: PointsParticipant :one
-- A person of one edition as the staff screens name them.
SELECT p.id, p.first_name, p.last_name, p.registration_status, u.name AS account_name, u.email
FROM hackathon_participant p
JOIN "user" u ON u.id = p.user_id
WHERE p.id = $1 AND p.hackathon_id = $2;

-- name: PointsUserNames :many
SELECT id, name, email FROM "user" WHERE id = ANY(sqlc.arg(ids)::text[]);

-- name: PointsEventAttendanceReport :many
-- How each event's check-ins arrived. An event with nobody in it still gets a row.
SELECT e.id AS event_id, e.name, e.type, e.start_time, e.end_time, e.points, e.self_check_in,
  (e.check_in_code IS NOT NULL)::bool AS has_code,
  count(a.id)::int AS total,
  (count(*) FILTER (WHERE a.method = 'scan'))::int AS by_scan,
  (count(*) FILTER (WHERE a.method = 'code'))::int AS by_code,
  (count(*) FILTER (WHERE a.method = 'manual'))::int AS by_manual,
  coalesce(sum(a.points_awarded), 0)::int AS points_awarded
FROM hackathon_event e
LEFT JOIN hackathon_event_attendee a ON a.event_id = e.id
WHERE e.hackathon_id = $1
GROUP BY e.id
ORDER BY e.start_time ASC, e.id ASC;

-- name: PointsStoreSettings :one
SELECT store_catalog_visible, store_open, store_location FROM hackathon WHERE id = $1;

-- name: PointsUpdateStoreSettings :one
-- A column the request left out keeps its value. The location is set when the
-- request names it, blank or not.
UPDATE hackathon SET
  store_catalog_visible = coalesce(sqlc.narg(catalog_visible)::bool, store_catalog_visible),
  store_open = coalesce(sqlc.narg(open)::bool, store_open),
  store_location = CASE WHEN sqlc.arg(set_location)::bool THEN sqlc.narg(location)::text ELSE store_location END,
  updated_at = sqlc.arg(updated_at)::pg_catalog.timestamptz
WHERE id = sqlc.arg(id)
RETURNING store_catalog_visible, store_open, store_location;

-- name: PointsHackathonExists :one
SELECT id FROM hackathon WHERE id = $1;

-- name: PointsStoreItems :many
SELECT * FROM hackathon_store_item
WHERE hackathon_id = sqlc.arg(hackathon_id) AND (sqlc.arg(include_archived)::bool OR NOT archived)
ORDER BY archived ASC, display_order ASC, name ASC, id ASC;

-- name: PointsInsertStoreItem :one
INSERT INTO hackathon_store_item (hackathon_id, name, description, price, stock, sold_out, display_order)
VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING *;

-- name: PointsStoreItem :one
SELECT * FROM hackathon_store_item WHERE id = $1 AND hackathon_id = $2;

-- name: PointsUpdateStoreItem :one
-- Guarded by the revision the form was opened at. A column the request left out
-- keeps its value; the stock and the sold-out switch are decided by the caller.
UPDATE hackathon_store_item SET
  name = coalesce(sqlc.narg(name)::text, name),
  description = CASE WHEN sqlc.arg(set_description)::bool THEN sqlc.narg(description)::text ELSE description END,
  price = coalesce(sqlc.narg(price)::int, price),
  stock = sqlc.narg(stock)::int,
  sold_out = sqlc.arg(sold_out)::bool,
  archived = coalesce(sqlc.narg(archived)::bool, archived),
  display_order = coalesce(sqlc.narg(display_order)::int, display_order),
  revision = revision + 1,
  updated_at = sqlc.arg(updated_at)::pg_catalog.timestamptz
WHERE id = sqlc.arg(id) AND revision = sqlc.arg(revision)
RETURNING *;

-- name: PointsLockStoreItem :one
SELECT id, name FROM hackathon_store_item WHERE id = $1 AND hackathon_id = $2 FOR UPDATE;

-- name: PointsStoreItemSales :one
SELECT count(*)::int FROM hackathon_store_purchase WHERE item_id = $1;

-- name: PointsDeleteStoreItem :exec
DELETE FROM hackathon_store_item WHERE id = $1;

-- name: PointsBuyerForUpdate :one
SELECT p.id, p.registration_status, p.first_name, p.last_name, u.name AS account_name, u.email
FROM hackathon_participant p
JOIN "user" u ON u.id = p.user_id
WHERE p.id = $1 AND p.hackathon_id = $2
FOR UPDATE OF p;

-- name: PointsPurchase :one
SELECT * FROM hackathon_store_purchase WHERE id = $1;

-- name: PointsItemForUpdate :one
SELECT * FROM hackathon_store_item WHERE id = $1 AND hackathon_id = $2 FOR UPDATE;

-- name: PointsItemByID :one
SELECT * FROM hackathon_store_item WHERE id = $1 FOR UPDATE;

-- name: PointsInsertPurchase :one
INSERT INTO hackathon_store_purchase (id, hackathon_id, participant_id, participant_name, item_id, item_name, unit_price, quantity, total, stock_tracked, actor_id)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
RETURNING *;

-- name: PointsSetStock :exec
-- A sale or a restock changes the revision too, so a stale form cannot write its
-- old count over it.
UPDATE hackathon_store_item
SET stock = sqlc.arg(stock)::int, revision = revision + 1, updated_at = sqlc.arg(updated_at)::pg_catalog.timestamptz
WHERE id = sqlc.arg(id);

-- name: PointsPurchaseForUpdate :one
SELECT * FROM hackathon_store_purchase WHERE id = $1 AND hackathon_id = $2 FOR UPDATE;

-- name: PointsVoidPurchase :one
UPDATE hackathon_store_purchase
SET voided_at = sqlc.arg(voided_at)::pg_catalog.timestamptz, voided_by_id = sqlc.arg(voided_by_id), void_reason = sqlc.arg(void_reason), restocked = sqlc.arg(restocked)
WHERE id = sqlc.arg(id)
RETURNING *;

-- name: PointsPurchases :many
-- Sales, newest first, for the whole store or one buyer.
SELECT p.id, p.participant_id, p.participant_name, p.item_id, p.item_name, p.unit_price, p.quantity, p.total,
  p.stock_tracked, p.created_at, p.voided_at, p.void_reason, p.restocked, u.name AS actor_name, i.stock AS item_stock
FROM hackathon_store_purchase p
LEFT JOIN "user" u ON u.id = p.actor_id
LEFT JOIN hackathon_store_item i ON i.id = p.item_id
WHERE p.hackathon_id = sqlc.arg(hackathon_id)
  AND (sqlc.narg(participant_id)::uuid IS NULL OR p.participant_id = sqlc.narg(participant_id)::uuid)
ORDER BY p.created_at DESC, p.id DESC
LIMIT sqlc.arg(row_limit) OFFSET sqlc.arg(row_offset);

-- name: PointsPurchaseCount :one
SELECT count(*)::int FROM hackathon_store_purchase
WHERE hackathon_id = sqlc.arg(hackathon_id)
  AND (sqlc.narg(participant_id)::uuid IS NULL OR participant_id = sqlc.narg(participant_id)::uuid);

-- name: PointsParticipantOfUser :one
-- Points belong to a registration, so every read of a hacker's own starts here.
SELECT id, registration_status FROM hackathon_participant WHERE hackathon_id = $1 AND user_id = $2 LIMIT 1;

-- name: PointsCatalog :many
-- What a checked-in hacker may see of the catalog.
SELECT id, name, description, price, stock, sold_out
FROM hackathon_store_item
WHERE hackathon_id = $1 AND NOT archived
ORDER BY display_order ASC, name ASC, id ASC;

-- name: PointsEventByCode :one
SELECT id, name, type, points, start_time, end_time, self_check_in
FROM hackathon_event
WHERE hackathon_id = $1 AND check_in_code = $2;
