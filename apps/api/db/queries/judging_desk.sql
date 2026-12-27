-- name: DeskHackathon :one
SELECT id, name FROM hackathon WHERE id = $1 LIMIT 1;

-- name: DeskRoom :one
-- A room with its building's name, archived or not.
SELECT r.id, r.name, r.kind, b.name AS building_name, r.challenge_id
FROM judging_room r
LEFT JOIN judging_building b ON b.id = r.building_id
WHERE r.id = $1
LIMIT 1;

-- name: DeskRooms :many
-- The edition's open rooms and tables. only_room narrows it to one: a guest's own.
SELECT r.id, r.name, r.kind, b.name AS building_name, r.challenge_id
FROM judging_room r
LEFT JOIN judging_building b ON b.id = r.building_id
WHERE r.hackathon_id = sqlc.arg(hackathon_id)
  AND r.archived_at IS NULL
  AND (sqlc.narg(only_room)::uuid IS NULL OR r.id = sqlc.narg(only_room)::uuid)
ORDER BY r.display_order, r.name;

-- name: DeskOpenRoom :one
SELECT id FROM judging_room
WHERE id = $1 AND hackathon_id = $2 AND archived_at IS NULL
LIMIT 1;

-- name: DeskPreferredTrack :one
-- The track a member judge asked for when they applied.
SELECT a.track
FROM judge_assignment a
JOIN judge j ON j.id = a.judge_id
WHERE j.user_id = $1 AND a.hackathon_id = $2
LIMIT 1;

-- name: DeskLeaveRoom :execrows
UPDATE judging_presence SET left_at = sqlc.arg(at)::pg_catalog.timestamptz
WHERE judge_id = sqlc.arg(judge_id) AND left_at IS NULL;

-- name: DeskKeepSeat :one
UPDATE judging_presence SET last_seen_at = sqlc.arg(at)::pg_catalog.timestamptz
WHERE judge_id = sqlc.arg(judge_id) AND left_at IS NULL
RETURNING room_id;

-- name: DeskEndSeat :one
UPDATE judging_presence SET left_at = sqlc.arg(at)::pg_catalog.timestamptz
WHERE judge_id = sqlc.arg(judge_id) AND left_at IS NULL
RETURNING room_id;

-- name: DeskSeatRoom :one
-- The room a judge's open presence is in, archived or not.
SELECT room_id FROM judging_presence WHERE judge_id = $1 AND left_at IS NULL LIMIT 1;

-- name: DeskAnnouncements :many
-- The edition's message and the room's. guests_only keeps what organisers marked
-- for guests.
SELECT a.id, a.message, a.is_urgent, a.room_id, r.name AS room_name, a.created_at
FROM judging_announcement a
LEFT JOIN judging_room r ON r.id = a.room_id
WHERE a.hackathon_id = sqlc.arg(hackathon_id)
  AND a.cleared_at IS NULL
  AND (a.room_id IS NULL OR a.room_id = sqlc.narg(room_id)::uuid)
  AND (NOT sqlc.arg(guests_only)::boolean OR a.include_guests)
ORDER BY a.created_at;

-- name: DeskEntries :many
-- The live projects entered in a challenge. search is already escaped for LIKE.
SELECT e.id, e.title, e.participant_count
FROM judging_entry e
JOIN judging_entry_challenge ec ON ec.entry_id = e.id AND ec.challenge_id = sqlc.arg(challenge_id)
WHERE e.hackathon_id = sqlc.arg(hackathon_id)
  AND e.deleted_at IS NULL
  AND (sqlc.narg(search)::text IS NULL OR e.title ILIKE '%' || sqlc.narg(search)::text || '%');

-- name: DeskPresentations :many
SELECT a.id, a.entry_id, a.room_id, r.name AS room_name, b.name AS building_name,
       a.starts_at, a.deadline_at, a.ends_at, a.assigned_judge_id
FROM judging_appointment a
JOIN judging_room r ON r.id = a.room_id
LEFT JOIN judging_building b ON b.id = r.building_id
WHERE a.schedule_id = sqlc.arg(schedule_id)
  AND a.challenge_id = sqlc.arg(challenge_id)
  AND a.entry_id = ANY(sqlc.arg(entry_ids)::uuid[]);

-- name: DeskEvaluations :many
-- Every judge's evaluation of the projects. counted is the placings rule: every
-- rating in (grade.HoldsEveryRating).
SELECT entry_id, judge_id, revision, (
  (
    select count(*) from judging_evaluation_rating as r
    where r.evaluation_id = judging_evaluation.id
  ) >= (
    select count(*) from judging_rubric_item as i
    where i.hackathon_id = sqlc.arg(hackathon_id) and i.kind = 'rating'
  )
) AS counted
FROM judging_evaluation
WHERE challenge_id = sqlc.arg(challenge_id) AND entry_id = ANY(sqlc.arg(entry_ids)::uuid[]);

-- name: DeskTags :many
-- The challenges each project opted into.
SELECT entry_id, challenge_id FROM judging_entry_challenge
WHERE entry_id = ANY(sqlc.arg(entry_ids)::uuid[]) AND is_opt_in;

-- name: DeskItinerary :many
-- The presentations assigned to a judge that have not ended, soonest first.
SELECT a.id, a.entry_id, a.challenge_id, e.title, r.id AS room_id, r.name AS room_name, r.kind AS room_kind,
       b.name AS building_name, a.starts_at, a.deadline_at
FROM judging_appointment a
JOIN judging_entry e ON e.id = a.entry_id
JOIN judging_room r ON r.id = a.room_id
LEFT JOIN judging_building b ON b.id = r.building_id
WHERE a.schedule_id = sqlc.arg(schedule_id)
  AND a.assigned_judge_id = sqlc.arg(judge_id)
  AND a.deadline_at > sqlc.arg(now)::pg_catalog.timestamptz
  AND e.deleted_at IS NULL
ORDER BY a.starts_at;

-- name: DeskItineraryEvaluations :many
SELECT entry_id, challenge_id, judge_id FROM judging_evaluation
WHERE entry_id = ANY(sqlc.arg(entry_ids)::uuid[]);

-- name: DeskItineraryDrafts :many
SELECT entry_id, challenge_id, judge_id, updated_at, deadline_at FROM judging_evaluation_draft
WHERE entry_id = ANY(sqlc.arg(entry_ids)::uuid[])
  AND (appointment_id IS NULL OR deadline_at IS NOT NULL);

-- name: DeskEntryMembers :many
SELECT name FROM judging_entry_member WHERE entry_id = $1 ORDER BY display_order, created_at;

-- name: DeskEvaluationOf :one
-- A judge's submitted evaluation of a project for a challenge.
SELECT id, revision, is_complete, appointment_id, submitted_at, auto_submitted_at, updated_at
FROM judging_evaluation
WHERE judge_id = sqlc.arg(judge_id) AND entry_id = sqlc.arg(entry_id) AND challenge_id = sqlc.arg(challenge_id)
LIMIT 1;

-- name: DeskEvaluationForUpdate :one
SELECT id, revision, appointment_id, auto_submitted_at
FROM judging_evaluation
WHERE judge_id = sqlc.arg(judge_id) AND entry_id = sqlc.arg(entry_id) AND challenge_id = sqlc.arg(challenge_id)
LIMIT 1
FOR UPDATE;

-- name: DeskDraftOf :one
SELECT ratings, responses, revision, deadline_at, updated_at
FROM judging_evaluation_draft
WHERE judge_id = sqlc.arg(judge_id) AND entry_id = sqlc.arg(entry_id) AND challenge_id = sqlc.arg(challenge_id)
LIMIT 1;

-- name: DeskDraftForUpdate :one
SELECT id, revision, deadline_at
FROM judging_evaluation_draft
WHERE judge_id = sqlc.arg(judge_id) AND entry_id = sqlc.arg(entry_id) AND challenge_id = sqlc.arg(challenge_id)
LIMIT 1
FOR UPDATE;

-- name: DeskGraders :many
-- The judges who submitted an evaluation of the project for the challenge.
SELECT judge_id FROM judging_evaluation WHERE entry_id = $1 AND challenge_id = $2;

-- name: DeskHolders :many
-- Every judge's draft of the project for the challenge.
SELECT judge_id, updated_at, deadline_at FROM judging_evaluation_draft WHERE entry_id = $1 AND challenge_id = $2
  AND (appointment_id IS NULL OR deadline_at IS NOT NULL);

-- name: DeskEntryEvaluations :many
SELECT id, challenge_id FROM judging_evaluation WHERE entry_id = $1;

-- name: DeskRatings :many
SELECT evaluation_id, item_id, value FROM judging_evaluation_rating
WHERE evaluation_id = ANY(sqlc.arg(evaluation_ids)::uuid[]);

-- name: DeskResponses :many
SELECT evaluation_id, item_id, value, is_public FROM judging_evaluation_response
WHERE evaluation_id = ANY(sqlc.arg(evaluation_ids)::uuid[]);

-- name: DeskDraftInsert :exec
INSERT INTO judging_evaluation_draft (hackathon_id, judge_id, entry_id, challenge_id, appointment_id, ratings, responses, deadline_at, revision, updated_at)
VALUES (sqlc.arg(hackathon_id), sqlc.arg(judge_id), sqlc.arg(entry_id), sqlc.arg(challenge_id), sqlc.narg(appointment_id),
        sqlc.arg(ratings)::jsonb, sqlc.arg(responses)::jsonb, sqlc.narg(deadline_at)::pg_catalog.timestamptz,
        sqlc.arg(revision), sqlc.arg(updated_at)::pg_catalog.timestamptz);

-- name: DeskDraftOpen :exec
-- Opening a project touches the draft and keeps its answers and revision.
UPDATE judging_evaluation_draft
SET appointment_id = sqlc.narg(appointment_id), deadline_at = sqlc.narg(deadline_at)::pg_catalog.timestamptz,
    updated_at = sqlc.arg(updated_at)::pg_catalog.timestamptz
WHERE id = sqlc.arg(id);

-- name: DeskDraftSave :exec
UPDATE judging_evaluation_draft
SET ratings = sqlc.arg(ratings)::jsonb, responses = sqlc.arg(responses)::jsonb, appointment_id = sqlc.narg(appointment_id),
    deadline_at = sqlc.narg(deadline_at)::pg_catalog.timestamptz, revision = sqlc.arg(revision),
    updated_at = sqlc.arg(updated_at)::pg_catalog.timestamptz
WHERE id = sqlc.arg(id);

-- name: DeskDraftDelete :exec
DELETE FROM judging_evaluation_draft WHERE id = $1;

-- name: DeskDraftDeleteOf :exec
DELETE FROM judging_evaluation_draft WHERE judge_id = $1 AND entry_id = $2 AND challenge_id = $3;

-- name: DeskMyEvaluations :many
-- Everything a judge submitted in the edition, newest first.
SELECT ev.id, ev.entry_id, ev.challenge_id, c.label AS challenge_label, e.title, e.deleted_at,
       ev.revision, ev.is_complete, ev.submitted_at, ev.auto_submitted_at, ev.updated_at
FROM judging_evaluation ev
JOIN judging_entry e ON e.id = ev.entry_id
JOIN judging_challenge c ON c.id = ev.challenge_id
WHERE ev.judge_id = sqlc.arg(judge_id) AND ev.hackathon_id = sqlc.arg(hackathon_id)
ORDER BY ev.updated_at DESC;

-- name: DeskSections :many
SELECT id, title, display_order FROM judging_deliberation_section
WHERE judge_id = $1
ORDER BY display_order, created_at;

-- name: DeskSectionRows :many
SELECT de.id, de.section_id, de.entry_id, de.note, de.display_order, e.title, e.deleted_at
FROM judging_deliberation_entry de
JOIN judging_entry e ON e.id = de.entry_id
WHERE de.section_id = ANY(sqlc.arg(section_ids)::uuid[]);

-- name: DeskSectionOrders :many
SELECT display_order FROM judging_deliberation_section WHERE judge_id = $1;

-- name: DeskSectionInsert :one
INSERT INTO judging_deliberation_section (judge_id, title, display_order)
VALUES ($1, $2, $3)
RETURNING id, title;

-- name: DeskSectionOwned :one
-- A section of the judge's, locked.
SELECT id FROM judging_deliberation_section WHERE id = $1 AND judge_id = $2 LIMIT 1 FOR UPDATE;

-- name: DeskSectionRename :exec
UPDATE judging_deliberation_section SET title = $2 WHERE id = $1;

-- name: DeskSectionDelete :exec
DELETE FROM judging_deliberation_section WHERE id = $1;

-- name: DeskSectionsLock :many
SELECT id FROM judging_deliberation_section WHERE judge_id = $1 FOR UPDATE;

-- name: DeskSectionPlace :exec
UPDATE judging_deliberation_section SET display_order = $2 WHERE id = $1;

-- name: DeskRowOwned :one
-- A shortlist row of the judge's, locked.
SELECT de.id, de.section_id, de.entry_id
FROM judging_deliberation_entry de
JOIN judging_deliberation_section s ON s.id = de.section_id
WHERE de.id = $1 AND s.judge_id = $2
LIMIT 1
FOR UPDATE OF de;

-- name: DeskRowOrders :many
SELECT display_order FROM judging_deliberation_entry WHERE section_id = $1;

-- name: DeskRowInsert :one
-- No row back means the project is already in the section.
INSERT INTO judging_deliberation_entry (section_id, entry_id, note, display_order)
VALUES ($1, $2, $3, $4)
ON CONFLICT (section_id, entry_id) DO NOTHING
RETURNING id;

-- name: DeskRowDelete :exec
DELETE FROM judging_deliberation_entry WHERE id = $1;

-- name: DeskRowListed :one
SELECT id FROM judging_deliberation_entry WHERE section_id = $1 AND entry_id = $2 LIMIT 1;

-- name: DeskRowMove :exec
UPDATE judging_deliberation_entry SET section_id = $2, display_order = $3 WHERE id = $1;

-- name: DeskRowsLock :many
SELECT id FROM judging_deliberation_entry WHERE section_id = $1 FOR UPDATE;

-- name: DeskRowPlace :exec
UPDATE judging_deliberation_entry SET display_order = $2 WHERE id = $1;

-- name: DeskRowNote :exec
UPDATE judging_deliberation_entry SET note = $2 WHERE id = $1;

-- name: DeskFinished :one
-- The judge's evaluation of a live project that counts, as placings count it.
SELECT judging_evaluation.id
FROM judging_evaluation
JOIN judging_entry e ON e.id = judging_evaluation.entry_id
WHERE judging_evaluation.judge_id = sqlc.arg(judge_id)
  AND judging_evaluation.entry_id = sqlc.arg(entry_id)
  AND (
    (
      select count(*) from judging_evaluation_rating as r
      where r.evaluation_id = judging_evaluation.id
    ) >= (
      select count(*) from judging_rubric_item as i
      where i.hackathon_id = sqlc.arg(hackathon_id) and i.kind = 'rating'
    )
  )
  AND e.deleted_at IS NULL
LIMIT 1;
