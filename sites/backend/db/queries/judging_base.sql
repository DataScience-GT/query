-- name: JudgingHackathonByID :one
SELECT id, name, start_date, end_date FROM hackathon WHERE id = $1;

-- name: JudgingConfigByHackathon :one
SELECT * FROM judging_config WHERE hackathon_id = $1;

-- name: JudgingConfigForUpdate :one
-- The config row lock that every claim and invite write takes first.
SELECT * FROM judging_config WHERE hackathon_id = $1 FOR UPDATE;

-- name: JudgingConfigInsert :one
-- No row back means another caller's insert won.
INSERT INTO judging_config (hackathon_id) VALUES ($1)
ON CONFLICT (hackathon_id) DO NOTHING
RETURNING *;

-- name: JudgingConfigLockInventory :one
-- No row back means the inventory was already locked: the first lock keeps its
-- time and author.
UPDATE judging_config
SET inventory_locked_at = sqlc.arg(now)::pg_catalog.timestamptz, inventory_locked_by_id = sqlc.narg(user_id), updated_at = sqlc.arg(now)::pg_catalog.timestamptz
WHERE hackathon_id = sqlc.arg(hackathon_id) AND inventory_locked_at IS NULL
RETURNING *;

-- name: JudgingConfigMarkClaimsStarted :exec
UPDATE judging_config
SET claims_started_at = sqlc.arg(now)::pg_catalog.timestamptz, updated_at = sqlc.arg(now)::pg_catalog.timestamptz
WHERE hackathon_id = sqlc.arg(hackathon_id) AND claims_started_at IS NULL;

-- name: JudgingConfigFlags :one
SELECT itinerary_published, emergency_mode, claims_started_at
FROM judging_config WHERE hackathon_id = $1;

-- name: JudgingRevokeRoomLinks :execrows
-- A null room is every room of the edition.
UPDATE judging_room_link
SET revoked_at = sqlc.arg(now)::pg_catalog.timestamptz, revoked_by_id = sqlc.narg(user_id)
WHERE hackathon_id = sqlc.arg(hackathon_id)
  AND (sqlc.narg(room_id)::uuid IS NULL OR room_id = sqlc.narg(room_id))
  AND revoked_at IS NULL;

-- name: JudgingRevokeGuestSessions :many
-- Matched by room rather than by the links just retired, so a session that
-- outlived an earlier revocation is caught too.
UPDATE judging_guest_session
SET revoked_at = sqlc.arg(now)::pg_catalog.timestamptz
WHERE hackathon_id = sqlc.arg(hackathon_id)
  AND (sqlc.narg(room_id)::uuid IS NULL OR room_id = sqlc.narg(room_id))
  AND revoked_at IS NULL
RETURNING judge_id;

-- name: JudgingStandJudgesUp :execrows
UPDATE judging_presence SET left_at = sqlc.arg(now)::pg_catalog.timestamptz WHERE judge_id = ANY(sqlc.arg(judge_ids)::uuid[]) AND left_at IS NULL;

-- name: JudgingEmptyRoom :execrows
UPDATE judging_presence SET left_at = sqlc.arg(now)::pg_catalog.timestamptz WHERE room_id = sqlc.arg(room_id) AND left_at IS NULL;

-- name: JudgingRoomLinkInsert :one
INSERT INTO judging_room_link (room_id, hackathon_id, created_by_id)
VALUES ($1, $2, $3)
RETURNING id, created_at;

-- name: JudgingRoomAppointmentCount :one
SELECT count(*)::int FROM judging_appointment WHERE room_id = $1;

-- name: JudgingRosteredJudge :one
SELECT id, name, checked_in_at FROM judge
WHERE user_id = $1 AND hackathon_id = $2 AND is_active
LIMIT 1;

-- name: JudgingMemberJudge :one
SELECT id, display_name FROM judging_judge
WHERE hackathon_id = $1 AND user_id = $2 AND kind = 'member'
LIMIT 1;

-- name: JudgingMemberJudgeInsert :one
-- No row back means a parallel first request created it.
INSERT INTO judging_judge (hackathon_id, kind, user_id, display_name)
VALUES ($1, 'member', $2, $3)
ON CONFLICT (hackathon_id, user_id) WHERE kind = 'member' DO NOTHING
RETURNING id, display_name;

-- name: JudgingLiveGuestSession :one
-- The live session a token hash belongs to: not revoked, not lapsed, on a live
-- link in a room that is not archived.
SELECT s.id AS session_id, s.hackathon_id, s.link_id, s.room_id,
       r.challenge_id AS room_challenge_id,
       j.id AS judge_id, j.display_name,
       s.user_id, s.admitted_at
FROM judging_guest_session s
JOIN judging_room_link l ON l.id = s.link_id
JOIN judging_room r ON r.id = s.room_id
LEFT JOIN judging_judge j ON j.id = s.judge_id
WHERE s.token_hash = sqlc.arg(token_hash)
  AND s.revoked_at IS NULL
  AND s.expires_at > sqlc.arg(now)::pg_catalog.timestamptz
  AND l.revoked_at IS NULL
  AND r.archived_at IS NULL
LIMIT 1;

-- name: JudgingJudgeLock :one
-- Locking the judge first makes two seatings at once take turns instead of
-- tripping the unique index on open presences.
SELECT id FROM judging_judge WHERE id = $1 FOR UPDATE;

-- name: JudgingPresenceOpen :one
SELECT id, room_id FROM judging_presence WHERE judge_id = $1 AND left_at IS NULL LIMIT 1;

-- name: JudgingPresenceTouch :exec
UPDATE judging_presence SET last_seen_at = $2 WHERE id = $1;

-- name: JudgingPresenceLeave :exec
UPDATE judging_presence SET left_at = sqlc.arg(now)::pg_catalog.timestamptz WHERE id = sqlc.arg(id);

-- name: JudgingPresenceJoin :exec
INSERT INTO judging_presence (judge_id, room_id, hackathon_id, joined_at, last_seen_at)
VALUES ($1, $2, $3, $4, $4);

-- name: JudgingGuestSessionForNaming :one
SELECT judge_id, room_id, admitted_at FROM judging_guest_session
WHERE id = $1 AND revoked_at IS NULL AND expires_at > $2
LIMIT 1
FOR UPDATE;

-- name: JudgingJudgeByID :one
SELECT id, display_name FROM judging_judge WHERE id = $1 LIMIT 1;

-- name: JudgingGuestJudgeInsert :one
INSERT INTO judging_judge (hackathon_id, kind, display_name)
VALUES ($1, 'guest', $2)
RETURNING id, display_name;

-- name: JudgingGuestSessionName :exec
UPDATE judging_guest_session SET judge_id = sqlc.arg(judge_id), completed_at = sqlc.arg(now)::pg_catalog.timestamptz WHERE id = sqlc.arg(id);

-- name: JudgingOpenRoomLink :one
-- A link scans only while it is live and its room is not archived.
SELECT l.hackathon_id, l.room_id
FROM judging_room_link l
JOIN judging_room r ON r.id = l.room_id
WHERE l.id = $1 AND l.revoked_at IS NULL AND r.archived_at IS NULL
LIMIT 1;

-- name: JudgingOpenRoomLinkLock :one
SELECT l.id
FROM judging_room_link l
JOIN judging_room r ON r.id = l.room_id
WHERE l.id = $1 AND l.revoked_at IS NULL AND r.archived_at IS NULL
LIMIT 1
FOR UPDATE OF l;

-- name: JudgingGuestSessionByToken :one
-- Live or not: the caller judges whether it lapsed.
SELECT id, hackathon_id, judge_id, user_id, admitted_at, admitted_by_id, expires_at, revoked_at
FROM judging_guest_session WHERE token_hash = $1 LIMIT 1;

-- name: JudgingGuestSessionLock :one
SELECT id FROM judging_guest_session WHERE id = $1 AND revoked_at IS NULL LIMIT 1 FOR UPDATE;

-- name: JudgingGuestSessionInsert :exec
INSERT INTO judging_guest_session
  (token_hash, link_id, room_id, hackathon_id, judge_id, completed_at, user_id, admitted_at, admitted_by_id, expires_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10);

-- name: JudgingGuestSessionEnd :exec
UPDATE judging_guest_session SET expires_at = $2 WHERE id = $1 AND expires_at > $2;

-- name: JudgingParticipantStatus :one
SELECT registration_status FROM hackathon_participant
WHERE hackathon_id = $1 AND user_id = $2
LIMIT 1;

-- name: JudgingHeldPlace :one
-- The place a user holds in an edition. A project an organiser pulled still
-- holds the row, so the caller decides what a pulled project means.
SELECT m.id AS member_id, e.id AS entry_id, e.title, e.participant_count, e.deleted_at
FROM judging_entry_member m
JOIN judging_entry e ON e.id = m.entry_id
WHERE m.hackathon_id = $1 AND m.user_id = sqlc.arg(user_id)::text
LIMIT 1;

-- name: JudgingRoster :many
-- Carries emails: never send it to hackers as is.
SELECT id, name, email, user_id, invited_by_id, display_order
FROM judging_entry_member
WHERE entry_id = $1
ORDER BY display_order, created_at;

-- name: JudgingRosterSize :one
SELECT count(*)::int FROM judging_entry_member WHERE entry_id = $1;

-- name: JudgingPlaceForUpdate :one
SELECT m.id, m.name, m.email, m.user_id,
       e.id AS entry_id, e.title, e.participant_count, e.deleted_at
FROM judging_entry_member m
JOIN judging_entry e ON e.id = m.entry_id
WHERE m.id = $1 AND m.hackathon_id = $2
FOR UPDATE OF m;

-- name: JudgingPlaceRelease :exec
UPDATE judging_entry_member SET user_id = NULL, claimed_at = NULL WHERE id = $1;

-- name: JudgingPlaceClaim :exec
UPDATE judging_entry_member SET user_id = sqlc.arg(user_id), claimed_at = sqlc.arg(now)::pg_catalog.timestamptz WHERE id = sqlc.arg(id);

-- name: JudgingClaimLinkConsume :exec
UPDATE judging_claim_link
SET token = NULL, consumed_at = sqlc.arg(now)::pg_catalog.timestamptz, consumed_by_id = sqlc.arg(user_id)
WHERE member_id = sqlc.arg(member_id) AND consumed_at IS NULL;

-- name: JudgingClaimLinkInsert :exec
INSERT INTO judging_claim_link (member_id, hackathon_id, token, expires_at)
VALUES ($1, $2, $3, $4)
ON CONFLICT (member_id) DO NOTHING;

-- name: JudgingClaimLinkForUpdate :one
SELECT * FROM judging_claim_link WHERE member_id = $1 FOR UPDATE;

-- name: JudgingClaimLinkExpiry :exec
UPDATE judging_claim_link SET expires_at = $2 WHERE id = $1;

-- name: JudgingClaimLinkReissue :exec
UPDATE judging_claim_link
SET token = $2, expires_at = $3, consumed_at = NULL, consumed_by_id = NULL, sent_at = NULL
WHERE member_id = $1;

-- name: JudgingEntryCountsBySource :many
SELECT source, count(*)::int AS n
FROM judging_entry
WHERE hackathon_id = $1 AND deleted_at IS NULL
GROUP BY source;

-- name: JudgingRatingItemCount :one
SELECT count(*)::int FROM judging_rubric_item WHERE hackathon_id = $1 AND kind = 'rating';

-- name: JudgingScheduleSaved :one
SELECT EXISTS (SELECT 1 FROM judging_schedule WHERE hackathon_id = $1);

-- name: JudgingScheduledRoots :many
-- A root's projects arrive as opt-ins (plain challenges) or derived rows
-- (groups), so a membership row on the root is enough.
SELECT c.id, c.label
FROM judging_challenge c
JOIN judging_entry_challenge ec ON ec.challenge_id = c.id
JOIN judging_entry e ON e.id = ec.entry_id AND e.deleted_at IS NULL
WHERE c.hackathon_id = $1 AND c.parent_id IS NULL AND c.mode = 'scheduled'
GROUP BY c.id, c.label;

-- name: JudgingLiveRooms :many
SELECT r.name, r.kind, r.challenge_id,
       (r.building_id IS NOT NULL)::boolean AS has_building,
       EXISTS (SELECT 1 FROM judging_room_link l WHERE l.room_id = r.id AND l.revoked_at IS NULL) AS has_link
FROM judging_room r
WHERE r.hackathon_id = $1 AND r.archived_at IS NULL
ORDER BY r.display_order, r.name;

-- name: JudgingAppointmentTeamAddresses :many
-- Members of every project with an appointment, Devpost members who never made
-- an account included.
SELECT m.email AS listed_email, u.email AS account_email
FROM judging_entry_member m
JOIN judging_entry e ON e.id = m.entry_id
LEFT JOIN "user" u ON u.id = m.user_id
WHERE m.hackathon_id = $1
  AND e.deleted_at IS NULL
  AND e.id IN (SELECT entry_id FROM judging_appointment WHERE hackathon_id = $1);

-- name: JudgingTeamAddresses :many
SELECT m.email AS listed_email, u.email AS account_email
FROM judging_entry_member m
JOIN judging_entry e ON e.id = m.entry_id
LEFT JOIN "user" u ON u.id = m.user_id
WHERE m.hackathon_id = $1 AND e.deleted_at IS NULL;

-- name: JudgingAcceptedHackerEmails :many
SELECT u.email
FROM hackathon_participant p
JOIN "user" u ON u.id = p.user_id
WHERE p.hackathon_id = $1 AND p.registration_status IN ('approved', 'checked_in');

-- name: JudgingResultsPublishedBefore :one
SELECT EXISTS (
  SELECT 1 FROM audit_logs WHERE action = 'judging.results.publish' AND resource_id = sqlc.arg(hackathon_id)::text
);
