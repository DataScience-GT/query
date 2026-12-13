-- name: ScheduleByHackathon :one
SELECT * FROM judging_schedule WHERE hackathon_id = $1;

-- name: ScheduleByHackathonForUpdate :one
-- The schedule row guards every booking in it: moves and judge assignments take
-- turns.
SELECT * FROM judging_schedule WHERE hackathon_id = $1 FOR UPDATE;

-- name: ScheduleRooms :many
-- Every room, archived ones too, for the buildings of old bookings.
SELECT sqlc.embed(r), b.name AS building_name
FROM judging_room r
LEFT JOIN judging_building b ON b.id = r.building_id
WHERE r.hackathon_id = $1
ORDER BY r.display_order, r.name;

-- name: ScheduleMemberships :many
-- The projects of each challenge, withdrawn ones left out.
SELECT ec.entry_id, ec.challenge_id, e.title
FROM judging_entry_challenge ec
JOIN judging_entry e ON e.id = ec.entry_id
WHERE ec.hackathon_id = $1 AND e.deleted_at IS NULL;

-- name: ScheduleJudges :many
SELECT * FROM judging_judge WHERE hackathon_id = $1;

-- name: ScheduleSeats :many
-- Where each guest sits: the sessions that are still good and that an organizer
-- has let in. A guest outside them is off the roster.
SELECT judge_id, room_id, created_at
FROM judging_guest_session
WHERE hackathon_id = $1 AND revoked_at IS NULL AND judge_id IS NOT NULL
  AND admitted_at IS NOT NULL AND expires_at > sqlc.arg(now);

-- name: ScheduleAppointments :many
SELECT a.id, a.entry_id, a.challenge_id, a.room_id, a.starts_at, a.deadline_at,
       a.ends_at, a.revision, a.assigned_judge_id,
       e.title AS entry_title, e.deleted_at AS entry_deleted_at
FROM judging_appointment a
JOIN judging_entry e ON e.id = a.entry_id
WHERE a.schedule_id = $1
ORDER BY a.starts_at, a.id;

-- name: ScheduleEvaluations :many
-- ratings_complete is grade.HoldsEveryRating("$1"), copied because sqlc cannot
-- splice it in: the rule placings rank on.
SELECT judge_id, entry_id, challenge_id, appointment_id,
  (
    select count(*) from judging_evaluation_rating as r
    where r.evaluation_id = judging_evaluation.id
  ) >= (
    select count(*) from judging_rubric_item as i
    where i.hackathon_id = $1 and i.kind = 'rating'
  ) AS ratings_complete
FROM judging_evaluation
WHERE hackathon_id = $1;

-- name: SchedulePresence :many
SELECT judge_id, room_id, joined_at, last_seen_at, left_at
FROM judging_presence WHERE hackathon_id = $1;

-- name: ScheduleDrafts :many
-- The drafts without their ratings and answers: only that a judge has begun counts.
SELECT judge_id, entry_id, challenge_id, appointment_id, updated_at, deadline_at
FROM judging_evaluation_draft WHERE hackathon_id = $1;

-- name: ScheduleAutoRebalance :one
SELECT auto_rebalance FROM judging_config WHERE hackathon_id = $1;

-- name: ScheduleAutoRebalanceSet :exec
UPDATE judging_config SET auto_rebalance = $2 WHERE hackathon_id = $1;

-- name: ScheduleInsert :one
INSERT INTO judging_schedule (
  hackathon_id, window_start, window_end, setup_minutes, judging_minutes,
  teardown_minutes, same_building_break_minutes, cross_building_break_minutes,
  reduced_breaks_acknowledged_at, created_by_id
) VALUES (
  sqlc.arg(hackathon_id), sqlc.arg(window_start), sqlc.arg(window_end), sqlc.arg(setup_minutes),
  sqlc.arg(judging_minutes), sqlc.arg(teardown_minutes), sqlc.arg(same_building_break_minutes),
  sqlc.arg(cross_building_break_minutes), sqlc.arg(reduced_breaks_acknowledged_at), sqlc.arg(created_by_id)
)
RETURNING id;

-- name: ScheduleAppointmentsInsert :exec
-- One row per presentation, in the arrays' order. judge_ids is '' where there is
-- no judge: a uuid[] cannot carry a null through the generated types.
INSERT INTO judging_appointment (
  schedule_id, hackathon_id, entry_id, challenge_id, room_id, assigned_judge_id,
  starts_at, deadline_at, ends_at
)
SELECT sqlc.arg(schedule_id), sqlc.arg(hackathon_id), e.entry_id, c.challenge_id, r.room_id,
       NULLIF(j.judge_id, '')::uuid, s.starts_at, d.deadline_at, n.ends_at
FROM unnest(sqlc.arg(entry_ids)::uuid[]) WITH ORDINALITY AS e(entry_id, i)
JOIN unnest(sqlc.arg(challenge_ids)::uuid[]) WITH ORDINALITY AS c(challenge_id, i) USING (i)
JOIN unnest(sqlc.arg(room_ids)::uuid[]) WITH ORDINALITY AS r(room_id, i) USING (i)
JOIN unnest(sqlc.arg(judge_ids)::text[]) WITH ORDINALITY AS j(judge_id, i) USING (i)
JOIN unnest(sqlc.arg(starts_at)::timestamptz[]) WITH ORDINALITY AS s(starts_at, i) USING (i)
JOIN unnest(sqlc.arg(deadline_at)::timestamptz[]) WITH ORDINALITY AS d(deadline_at, i) USING (i)
JOIN unnest(sqlc.arg(ends_at)::timestamptz[]) WITH ORDINALITY AS n(ends_at, i) USING (i);

-- name: ScheduleAppointmentInsert :one
INSERT INTO judging_appointment (
  schedule_id, hackathon_id, entry_id, challenge_id, room_id, starts_at, deadline_at, ends_at
) VALUES (
  sqlc.arg(schedule_id), sqlc.arg(hackathon_id), sqlc.arg(entry_id), sqlc.arg(challenge_id),
  sqlc.arg(room_id), sqlc.arg(starts_at), sqlc.arg(deadline_at), sqlc.arg(ends_at)
)
RETURNING id;

-- name: ScheduleAppointmentsDelete :execrows
DELETE FROM judging_appointment WHERE schedule_id = $1;

-- name: ScheduleDelete :exec
DELETE FROM judging_schedule WHERE id = $1;

-- name: ScheduleAppointmentMove :one
-- Moves one appointment from the revision the organiser saw, and takes its judge
-- off when clear_judge says the judge cannot keep it. No row back means somebody
-- moved it first.
UPDATE judging_appointment
SET room_id = sqlc.arg(room_id), starts_at = sqlc.arg(starts_at), deadline_at = sqlc.arg(deadline_at),
    ends_at = sqlc.arg(ends_at), revision = revision + 1,
    assigned_judge_id = CASE WHEN sqlc.arg(clear_judge)::boolean THEN NULL ELSE assigned_judge_id END
WHERE id = sqlc.arg(id) AND revision = sqlc.arg(revision)
RETURNING revision;

-- name: ScheduleAppointmentJudge :exec
UPDATE judging_appointment SET assigned_judge_id = $2 WHERE id = $1;

-- name: ScheduleAppointmentsJudge :exec
UPDATE judging_appointment SET assigned_judge_id = sqlc.arg(judge_id) WHERE id = ANY(sqlc.arg(ids)::uuid[]);

-- name: ScheduleRebalanced :exec
UPDATE judging_schedule
SET last_rebalanced_at = sqlc.arg(at), last_rebalance_changed = sqlc.arg(changed)
WHERE id = sqlc.arg(id);
