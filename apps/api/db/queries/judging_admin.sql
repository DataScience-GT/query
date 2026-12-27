-- The judging console: its header, projects, challenges, rooms, links, rubric, switches,
-- announcements and regrading. Every name starts with JudgingAdmin so it never meets
-- another file's.

-- name: JudgingAdminCounts :one
-- The header's counts, in one read. The seat window is a parameter so the caller's clock
-- decides it.
SELECT
  (SELECT count(*) FROM judging_entry e WHERE e.hackathon_id = sqlc.arg(hackathon_id) AND e.deleted_at IS NULL AND e.source = 'devpost')::int AS devpost,
  (SELECT count(*) FROM judging_entry e WHERE e.hackathon_id = sqlc.arg(hackathon_id) AND e.deleted_at IS NULL AND e.source = 'portal')::int AS portal,
  (SELECT count(*) FROM judging_entry e WHERE e.hackathon_id = sqlc.arg(hackathon_id) AND e.deleted_at IS NOT NULL)::int AS removed,
  (SELECT count(*) FROM judging_entry_member m JOIN judging_entry e ON e.id = m.entry_id
    WHERE m.hackathon_id = sqlc.arg(hackathon_id) AND e.deleted_at IS NULL)::int AS members_total,
  (SELECT count(m.user_id) FROM judging_entry_member m JOIN judging_entry e ON e.id = m.entry_id
    WHERE m.hackathon_id = sqlc.arg(hackathon_id) AND e.deleted_at IS NULL)::int AS members_linked,
  (SELECT count(*) FROM judging_challenge c WHERE c.hackathon_id = sqlc.arg(hackathon_id))::int AS challenges_total,
  (SELECT count(*) FROM judging_challenge c WHERE c.hackathon_id = sqlc.arg(hackathon_id) AND c.is_group)::int AS challenges_groups,
  (SELECT count(*) FROM judging_room r WHERE r.hackathon_id = sqlc.arg(hackathon_id) AND r.archived_at IS NULL)::int AS rooms_active,
  (SELECT count(*) FROM judging_room r WHERE r.hackathon_id = sqlc.arg(hackathon_id) AND r.archived_at IS NULL AND r.kind = 'table')::int AS rooms_tables,
  (SELECT count(*) FROM judging_room r WHERE r.hackathon_id = sqlc.arg(hackathon_id) AND r.archived_at IS NOT NULL)::int AS rooms_archived,
  (SELECT count(*) FROM judging_room r WHERE r.hackathon_id = sqlc.arg(hackathon_id) AND r.archived_at IS NULL
    AND EXISTS (SELECT 1 FROM judging_room_link l WHERE l.room_id = r.id AND l.revoked_at IS NULL))::int AS rooms_linked,
  (SELECT count(*) FROM judging_rubric_item i WHERE i.hackathon_id = sqlc.arg(hackathon_id) AND i.kind = 'rating')::int AS rubric_ratings,
  (SELECT count(*) FROM judging_rubric_item i WHERE i.hackathon_id = sqlc.arg(hackathon_id) AND i.kind = 'response')::int AS rubric_responses,
  (SELECT count(*) FROM judging_evaluation_draft d WHERE d.hackathon_id = sqlc.arg(hackathon_id))::int AS drafts,
  (SELECT count(*) FROM judging_announcement a WHERE a.hackathon_id = sqlc.arg(hackathon_id) AND a.cleared_at IS NULL)::int AS announcements,
  (SELECT count(*) FROM judging_presence p WHERE p.hackathon_id = sqlc.arg(hackathon_id) AND p.left_at IS NULL
    AND p.last_seen_at >= sqlc.arg(seated_since)::pg_catalog.timestamptz)::int AS judges_seated;

-- name: JudgingAdminEvaluationCounts :one
-- How many evaluations there are, and how many hold a rating for every rating item (the
-- ones placings count). Keep the condition equal to grade.HoldsEveryRating.
SELECT
  count(*)::int AS total,
  (count(*) FILTER (WHERE (
    SELECT count(*) FROM judging_evaluation_rating AS r WHERE r.evaluation_id = judging_evaluation.id
  ) >= (
    SELECT count(*) FROM judging_rubric_item AS i WHERE i.hackathon_id = $1 AND i.kind = 'rating'
  )))::int AS complete
FROM judging_evaluation
WHERE hackathon_id = $1;

-- name: JudgingAdminSchedule :one
SELECT s.id, s.window_start, s.window_end, s.first_result_at, s.created_at,
  (SELECT count(*) FROM judging_appointment a WHERE a.schedule_id = s.id)::int AS appointments
FROM judging_schedule s
WHERE s.hackathon_id = $1
LIMIT 1;

-- name: JudgingAdminLiveEntryIDs :many
SELECT id FROM judging_entry WHERE hackathon_id = $1 AND deleted_at IS NULL;

-- name: JudgingAdminEntriesCount :one
-- The projects a list filter keeps. source is all, devpost or portal, status is live,
-- removed or all. With hide_email the pattern does not match members' addresses. A null only_ids, challenge_id or pattern is no filter; an empty
-- only_ids keeps nothing.
SELECT count(*)::int
FROM judging_entry e
WHERE e.hackathon_id = sqlc.arg(hackathon_id)
  AND (sqlc.arg(source)::text = 'all' OR e.source = sqlc.arg(source)::text)
  AND (sqlc.arg(status)::text = 'all' OR (sqlc.arg(status)::text = 'live') = (e.deleted_at IS NULL))
  AND (sqlc.narg(only_ids)::uuid[] IS NULL OR e.id = ANY(sqlc.narg(only_ids)::uuid[]))
  AND (sqlc.narg(challenge_id)::uuid IS NULL OR EXISTS (
    SELECT 1 FROM judging_entry_challenge ec WHERE ec.entry_id = e.id AND ec.challenge_id = sqlc.narg(challenge_id)::uuid))
  AND (sqlc.narg(pattern)::text IS NULL OR e.title ILIKE sqlc.narg(pattern)::text OR EXISTS (
    SELECT 1 FROM judging_entry_member m
    WHERE m.entry_id = e.id AND ((m.name ILIKE sqlc.narg(pattern)::text AND (NOT sqlc.arg(hide_email)::bool OR m.name NOT LIKE '%@%'))
      OR (NOT sqlc.arg(hide_email)::bool AND m.email ILIKE sqlc.narg(pattern)::text))));

-- name: JudgingAdminEntriesPage :many
-- One page of the projects JudgingAdminEntriesCount counts, by title.
SELECT e.id, e.source, e.source_project_id, e.title, e.submission_url, e.description, e.demo_links,
  e.video_url, e.technologies, e.universities, e.prize_categories, e.participant_count, e.submitted_at,
  e.deleted_at, (e.prize_ineligible_at IS NOT NULL)::bool AS prize_ineligible, e.created_at
FROM judging_entry e
WHERE e.hackathon_id = sqlc.arg(hackathon_id)
  AND (sqlc.arg(source)::text = 'all' OR e.source = sqlc.arg(source)::text)
  AND (sqlc.arg(status)::text = 'all' OR (sqlc.arg(status)::text = 'live') = (e.deleted_at IS NULL))
  AND (sqlc.narg(only_ids)::uuid[] IS NULL OR e.id = ANY(sqlc.narg(only_ids)::uuid[]))
  AND (sqlc.narg(challenge_id)::uuid IS NULL OR EXISTS (
    SELECT 1 FROM judging_entry_challenge ec WHERE ec.entry_id = e.id AND ec.challenge_id = sqlc.narg(challenge_id)::uuid))
  AND (sqlc.narg(pattern)::text IS NULL OR e.title ILIKE sqlc.narg(pattern)::text OR EXISTS (
    SELECT 1 FROM judging_entry_member m
    WHERE m.entry_id = e.id AND ((m.name ILIKE sqlc.narg(pattern)::text AND (NOT sqlc.arg(hide_email)::bool OR m.name NOT LIKE '%@%'))
      OR (NOT sqlc.arg(hide_email)::bool AND m.email ILIKE sqlc.narg(pattern)::text))))
ORDER BY e.title, e.id
LIMIT sqlc.arg(page_size) OFFSET sqlc.arg(skip);

-- name: JudgingAdminEntryMembers :many
SELECT id, entry_id, name, email, (user_id IS NOT NULL)::bool AS linked, claimed_at,
  (invited_by_id IS NOT NULL)::bool AS invited
FROM judging_entry_member
WHERE entry_id = ANY(sqlc.arg(entry_ids)::uuid[])
ORDER BY display_order;

-- name: JudgingAdminEntryMemberships :many
SELECT ec.entry_id, ec.challenge_id, ec.is_opt_in, c.label, c.is_group, c.is_general
FROM judging_entry_challenge ec
JOIN judging_challenge c ON c.id = ec.challenge_id
WHERE ec.entry_id = ANY(sqlc.arg(entry_ids)::uuid[])
ORDER BY c.label;

-- name: JudgingAdminEntryAppointments :many
SELECT entry_id, count(*)::int AS total
FROM judging_appointment
WHERE entry_id = ANY(sqlc.arg(entry_ids)::uuid[])
GROUP BY entry_id;

-- name: JudgingAdminEntryEvaluations :many
-- Per project, the evaluations that hold every rating (grade.HoldsEveryRating).
SELECT entry_id, count(*)::int AS total
FROM judging_evaluation
WHERE entry_id = ANY(sqlc.arg(entry_ids)::uuid[])
  AND (
    SELECT count(*) FROM judging_evaluation_rating AS r WHERE r.evaluation_id = judging_evaluation.id
  ) >= (
    SELECT count(*) FROM judging_rubric_item AS i WHERE i.hackathon_id = sqlc.arg(hackathon_id) AND i.kind = 'rating'
  )
GROUP BY entry_id;

-- name: JudgingAdminEntryChallengeIDs :many
SELECT challenge_id FROM judging_entry_challenge WHERE entry_id = $1;

-- name: JudgingAdminUsedChallenge :one
-- A challenge among challenge_ids that the project already presented in, was scored in
-- or has a draft for, a presentation first.
SELECT challenge_id FROM (
  SELECT 1 AS rank, a.challenge_id FROM judging_appointment a
    WHERE a.entry_id = sqlc.arg(for_entry) AND a.challenge_id = ANY(sqlc.arg(challenge_ids)::uuid[])
  UNION ALL
  SELECT 2, e.challenge_id FROM judging_evaluation e
    WHERE e.entry_id = sqlc.arg(for_entry) AND e.challenge_id = ANY(sqlc.arg(challenge_ids)::uuid[])
  UNION ALL
  SELECT 3, d.challenge_id FROM judging_evaluation_draft d
    WHERE d.entry_id = sqlc.arg(for_entry) AND d.challenge_id = ANY(sqlc.arg(challenge_ids)::uuid[])
) used
ORDER BY rank
LIMIT 1;

-- name: JudgingAdminEntryChallengesDelete :exec
DELETE FROM judging_entry_challenge WHERE entry_id = $1;

-- name: JudgingAdminEntryPrizeCategories :exec
UPDATE judging_entry
SET prize_categories = sqlc.arg(prize_categories)::text[], updated_at = sqlc.arg(now)::pg_catalog.timestamptz
WHERE id = sqlc.arg(id);

-- name: JudgingAdminEntryAppointmentCount :one
SELECT count(*)::int FROM judging_appointment WHERE entry_id = $1;

-- name: JudgingAdminPrizeStanding :one
SELECT prize_ineligible_at FROM judging_entry WHERE id = $1 AND hackathon_id = $2;

-- name: JudgingAdminPrizeSet :exec
-- A null at puts the project back in the running.
UPDATE judging_entry
SET prize_ineligible_at = sqlc.narg(at)::pg_catalog.timestamptz, prize_ineligible_by_id = sqlc.narg(by),
    updated_at = sqlc.arg(now)::pg_catalog.timestamptz
WHERE id = sqlc.arg(id);

-- name: JudgingAdminFlagDismiss :one
-- A null at opens the flag again.
UPDATE hackathon_check_in_flag
SET dismissed_at = sqlc.narg(at)::pg_catalog.timestamptz, dismissed_by_id = sqlc.narg(by)
WHERE id = sqlc.arg(id) AND hackathon_id = sqlc.arg(hackathon_id)
RETURNING id;

-- name: JudgingAdminChallengeEntryCounts :many
SELECT ec.challenge_id, (count(*) FILTER (WHERE ec.is_opt_in))::int AS opt_ins, count(*)::int AS total
FROM judging_entry_challenge ec
JOIN judging_entry e ON e.id = ec.entry_id
WHERE ec.hackathon_id = $1 AND e.deleted_at IS NULL
GROUP BY ec.challenge_id;

-- name: JudgingAdminChallengeRoomCounts :many
SELECT challenge_id, count(*)::int AS total, (count(*) FILTER (WHERE kind = 'table'))::int AS tables
FROM judging_room
WHERE hackathon_id = $1 AND archived_at IS NULL
GROUP BY challenge_id;

-- name: JudgingAdminChallengeInsert :one
-- Last in the edition's order. The caller holds the edition lock.
INSERT INTO judging_challenge (hackathon_id, label, is_group, parent_id, mode, import_label_match, is_general, display_order)
SELECT sqlc.arg(hackathon_id), sqlc.arg(label), sqlc.arg(is_group), sqlc.narg(parent_id), sqlc.arg(mode),
  sqlc.narg(import_label_match), sqlc.arg(is_general), coalesce(max(display_order), -1) + 1
FROM judging_challenge
WHERE hackathon_id = sqlc.arg(hackathon_id)
RETURNING *;

-- name: JudgingAdminChallengeScope :one
SELECT hackathon_id FROM judging_challenge WHERE id = $1;

-- name: JudgingAdminChallengeActiveRoom :one
-- The name of an active room that judges the challenge itself.
SELECT name FROM judging_room WHERE challenge_id = $1 AND archived_at IS NULL LIMIT 1;

-- name: JudgingAdminChallengeUpdate :one
UPDATE judging_challenge
SET label = sqlc.arg(label), parent_id = sqlc.narg(parent_id), mode = sqlc.arg(mode),
    import_label_match = sqlc.narg(import_label_match), is_general = sqlc.arg(is_general)
WHERE id = sqlc.arg(id)
RETURNING *;

-- name: JudgingAdminChallengeUse :one
-- What still hangs on a challenge: opted-in projects, rooms (archived too),
-- presentations, and evaluations with drafts.
SELECT
  (SELECT count(*) FROM judging_entry_challenge ec WHERE ec.challenge_id = $1 AND ec.is_opt_in)::int AS opt_ins,
  (SELECT count(*) FROM judging_room r WHERE r.challenge_id = $1)::int AS rooms,
  (SELECT count(*) FROM judging_appointment a WHERE a.challenge_id = $1)::int AS appointments,
  ((SELECT count(*) FROM judging_evaluation e WHERE e.challenge_id = $1)
    + (SELECT count(*) FROM judging_evaluation_draft d WHERE d.challenge_id = $1))::int AS evaluations;

-- name: JudgingAdminChallengeDelete :exec
DELETE FROM judging_challenge WHERE id = $1;

-- name: JudgingAdminBuildings :many
SELECT id, name FROM judging_building WHERE hackathon_id = $1 ORDER BY name;

-- name: JudgingAdminRooms :many
SELECT id, name, kind, building_id, challenge_id, display_order, archived_at
FROM judging_room
WHERE hackathon_id = $1
ORDER BY display_order, name;

-- name: JudgingAdminLiveLinks :many
SELECT id, room_id, created_at FROM judging_room_link WHERE hackathon_id = $1 AND revoked_at IS NULL;

-- name: JudgingAdminSeatedByRoom :many
SELECT room_id, count(*)::int AS total
FROM judging_presence
WHERE hackathon_id = sqlc.arg(hackathon_id) AND left_at IS NULL AND last_seen_at >= sqlc.arg(seated_since)::pg_catalog.timestamptz
GROUP BY room_id;

-- name: JudgingAdminGuestsByRoom :many
SELECT room_id, count(*)::int AS total
FROM judging_guest_session
WHERE hackathon_id = sqlc.arg(hackathon_id) AND revoked_at IS NULL AND expires_at >= sqlc.arg(now)::pg_catalog.timestamptz
GROUP BY room_id;

-- name: JudgingAdminGuestsWaiting :many
-- Guests who have given a name and are waiting to be let in, oldest first. One who has
-- only scanned has nothing an organiser could recognise yet.
SELECT s.id AS session_id, s.room_id, j.display_name AS name, s.created_at AS since,
  u.name AS account_name, u.email AS account_email
FROM judging_guest_session s
JOIN judging_judge j ON j.id = s.judge_id
LEFT JOIN "user" u ON u.id = s.user_id
WHERE s.hackathon_id = sqlc.arg(hackathon_id) AND s.revoked_at IS NULL AND s.admitted_at IS NULL
  AND s.expires_at >= sqlc.arg(now)::pg_catalog.timestamptz
ORDER BY s.created_at
LIMIT 200;

-- name: JudgingAdminAppointmentsByRoom :many
SELECT room_id, count(*)::int AS total FROM judging_appointment WHERE hackathon_id = $1 GROUP BY room_id;

-- name: JudgingAdminRoomNotices :many
SELECT id, room_id, message, is_urgent, include_guests, created_at
FROM judging_announcement
WHERE hackathon_id = $1 AND cleared_at IS NULL AND room_id IS NOT NULL;

-- name: JudgingAdminBuildingInsert :one
INSERT INTO judging_building (hackathon_id, name) VALUES ($1, $2) RETURNING *;

-- name: JudgingAdminBuildingRename :one
UPDATE judging_building SET name = $2 WHERE id = $1 RETURNING *;

-- name: JudgingAdminBuilding :one
SELECT * FROM judging_building WHERE id = $1;

-- name: JudgingAdminBuildingExists :one
SELECT EXISTS (SELECT 1 FROM judging_building WHERE id = $1 AND hackathon_id = $2);

-- name: JudgingAdminBuildingActiveRooms :one
SELECT count(*)::int FROM judging_room WHERE building_id = $1 AND archived_at IS NULL;

-- name: JudgingAdminBuildingDelete :exec
DELETE FROM judging_building WHERE id = $1;

-- name: JudgingAdminRoomChallenge :one
-- A challenge of the edition, and whether it sits in a group.
SELECT parent_id FROM judging_challenge WHERE id = $1 AND hackathon_id = $2;

-- name: JudgingAdminRoomInsert :one
-- Last in the edition's order. The caller holds the edition lock.
INSERT INTO judging_room (hackathon_id, name, kind, challenge_id, building_id, display_order)
SELECT sqlc.arg(hackathon_id), sqlc.arg(name), sqlc.arg(kind), sqlc.arg(challenge_id), sqlc.narg(building_id),
  coalesce(max(display_order), -1) + 1
FROM judging_room
WHERE hackathon_id = sqlc.arg(hackathon_id)
RETURNING *;

-- name: JudgingAdminRoomsListed :many
SELECT id, name, building_id, display_order, archived_at
FROM judging_room
WHERE hackathon_id = $1
ORDER BY display_order, name;

-- name: JudgingAdminRoomOrder :exec
UPDATE judging_room SET display_order = sqlc.arg(display_order) WHERE id = sqlc.arg(id);

-- name: JudgingAdminRoomOrderIn :exec
UPDATE judging_room SET display_order = sqlc.arg(display_order)
WHERE id = sqlc.arg(id) AND hackathon_id = sqlc.arg(hackathon_id);

-- name: JudgingAdminRoomOrders :many
SELECT id, display_order FROM judging_room WHERE hackathon_id = $1;

-- name: JudgingAdminRoomHasLiveLink :one
SELECT EXISTS (SELECT 1 FROM judging_room_link WHERE room_id = $1 AND revoked_at IS NULL);

-- name: JudgingAdminRoomUpdate :one
-- A field left out stays as it is. set_building says building_id was given, null or not.
UPDATE judging_room
SET name = coalesce(sqlc.narg(name), name), kind = coalesce(sqlc.narg(kind), kind),
    challenge_id = coalesce(sqlc.narg(new_challenge_id), challenge_id),
    building_id = CASE WHEN sqlc.arg(set_building)::bool THEN sqlc.narg(building_id) ELSE building_id END
WHERE id = sqlc.arg(id)
RETURNING *;

-- name: JudgingAdminRoomUnarchive :one
UPDATE judging_room SET archived_at = NULL WHERE id = $1 RETURNING *;

-- name: JudgingAdminRoomDelete :exec
DELETE FROM judging_room WHERE id = $1;

-- name: JudgingAdminRoomsWithoutLink :many
-- The listed rooms of the edition that are active and have no live link.
SELECT r.id, r.hackathon_id
FROM judging_room r
WHERE r.hackathon_id = sqlc.arg(hackathon_id) AND r.id = ANY(sqlc.arg(room_ids)::uuid[]) AND r.archived_at IS NULL
  AND NOT EXISTS (SELECT 1 FROM judging_room_link l WHERE l.room_id = r.id AND l.revoked_at IS NULL);

-- name: JudgingAdminGuestAdmit :one
-- Lets a guest in. Saying it twice changes nothing: the first admission stands.
UPDATE judging_guest_session
SET admitted_at = coalesce(admitted_at, sqlc.arg(now)::pg_catalog.timestamptz),
    admitted_by_id = coalesce(admitted_by_id, sqlc.arg(user_id))
WHERE id = sqlc.arg(id) AND revoked_at IS NULL AND expires_at > sqlc.arg(now)::pg_catalog.timestamptz
RETURNING id, hackathon_id, room_id, judge_id;

-- name: JudgingAdminRubric :many
SELECT * FROM judging_rubric_item
WHERE hackathon_id = $1
ORDER BY display_order;

-- name: JudgingAdminRubricClear :exec
DELETE FROM judging_rubric_item WHERE hackathon_id = $1;

-- name: JudgingAdminRubricInsert :one
INSERT INTO judging_rubric_item (hackathon_id, kind, label, description, display_order, required, member_visibility, guest_visibility)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
RETURNING *;

-- name: JudgingAdminStateSet :one
UPDATE judging_config
SET state = sqlc.arg(state), opened_at = sqlc.narg(opened_at)::pg_catalog.timestamptz,
    closed_at = sqlc.narg(closed_at)::pg_catalog.timestamptz, updated_at = sqlc.arg(now)::pg_catalog.timestamptz
WHERE hackathon_id = sqlc.arg(hackathon_id)
RETURNING *;

-- name: JudgingAdminShowAllScores :exec
UPDATE judging_config
SET show_all_scores = $2, updated_at = sqlc.arg(now)::pg_catalog.timestamptz
WHERE hackathon_id = $1;

-- name: JudgingAdminItineraryOn :execrows
-- Off to on is decided by the row, not a read before it: of two clicks racing to
-- publish, only one still finds it off.
UPDATE judging_config SET itinerary_published = true WHERE hackathon_id = $1 AND itinerary_published = false;

-- name: JudgingAdminLaunchSet :one
-- A switch left out stays as it is.
UPDATE judging_config
SET itinerary_published = coalesce(sqlc.narg(itinerary_published), itinerary_published),
    emergency_mode = coalesce(sqlc.narg(emergency_mode), emergency_mode),
    updated_at = sqlc.arg(now)::pg_catalog.timestamptz
WHERE hackathon_id = sqlc.arg(hackathon_id)
RETURNING *;

-- name: JudgingAdminAnnouncements :many
SELECT a.id, a.room_id, r.name AS room_name, a.message, a.include_guests, a.is_urgent, a.created_at
FROM judging_announcement a
LEFT JOIN judging_room r ON r.id = a.room_id
WHERE a.hackathon_id = $1 AND a.cleared_at IS NULL
ORDER BY (a.room_id IS NOT NULL), r.name;

-- name: JudgingAdminActiveRoom :one
SELECT EXISTS (SELECT 1 FROM judging_room WHERE id = $1 AND hackathon_id = $2 AND archived_at IS NULL);

-- name: JudgingAdminAnnouncementsReplace :exec
-- Clears the live message for everyone (a null room) or for one room.
UPDATE judging_announcement SET cleared_at = sqlc.arg(now)::pg_catalog.timestamptz
WHERE hackathon_id = sqlc.arg(hackathon_id) AND room_id IS NOT DISTINCT FROM sqlc.narg(room_id)::uuid AND cleared_at IS NULL;

-- name: JudgingAdminAnnouncementInsert :one
INSERT INTO judging_announcement (hackathon_id, room_id, message, include_guests, is_urgent, created_by_id)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING *;

-- name: JudgingAdminAnnouncementClear :one
UPDATE judging_announcement SET cleared_at = sqlc.arg(now)::pg_catalog.timestamptz
WHERE id = sqlc.arg(id) AND cleared_at IS NULL
RETURNING id, hackathon_id;

-- name: JudgingAdminPublished :one
SELECT count(*)::int FROM judging_placement WHERE hackathon_id = $1 AND published_at IS NOT NULL;

-- name: JudgingAdminEvaluationToReopen :one
SELECT entry_id, challenge_id, judge_id, revision, is_complete
FROM judging_evaluation
WHERE id = $1 AND hackathon_id = $2;

-- name: JudgingAdminDraftsLock :many
SELECT id FROM judging_evaluation_draft WHERE entry_id = $1 AND challenge_id = $2 FOR UPDATE;

-- name: JudgingAdminDraftsDelete :exec
DELETE FROM judging_evaluation_draft WHERE id = ANY(sqlc.arg(ids)::uuid[]);

-- name: JudgingAdminEvaluationDelete :exec
DELETE FROM judging_evaluation WHERE id = $1;

-- name: JudgingAdminDraftPlacingsDelete :execrows
DELETE FROM judging_placement WHERE hackathon_id = $1 AND published_at IS NULL;

-- name: JudgingAdminRepoChecks :many
SELECT rc.entry_id, e.title, e.deleted_at AS removed, rc.repo_owner, rc.repo_name, rc.outcome, rc.pushed_at,
  rc.evidence, rc.checked_at, rc.decision, rc.decided_at, rc.note, rc.removed_entry, rc.repos, rc.last_outcome
FROM judging_repo_check rc
JOIN judging_entry e ON e.id = rc.entry_id
WHERE rc.hackathon_id = $1
ORDER BY e.title, e.id;
