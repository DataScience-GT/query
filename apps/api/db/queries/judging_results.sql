-- Computing and publishing placings, and the organiser's view of what each judge
-- submitted. Every name starts with JudgingResults so it never meets another file's.

-- name: JudgingResultsRankedEntryIDs :many
-- The projects compute ranks: live and still eligible for prizes.
SELECT id FROM judging_entry
WHERE hackathon_id = $1 AND deleted_at IS NULL AND prize_ineligible_at IS NULL;

-- name: JudgingResultsMemberships :many
SELECT entry_id, challenge_id FROM judging_entry_challenge WHERE hackathon_id = $1;

-- name: JudgingResultsEvaluations :many
-- Every evaluation of the edition with the rating values it holds, in no order: what
-- compute ranks and the calibration summary reads.
SELECT e.id, e.entry_id, e.challenge_id, e.judge_id, e.submitted_at,
  array(SELECT r.value FROM judging_evaluation_rating AS r WHERE r.evaluation_id = e.id)::int[] AS ratings
FROM judging_evaluation AS e
WHERE e.hackathon_id = $1;

-- name: JudgingResultsPlacementCount :one
SELECT count(*)::int FROM judging_placement WHERE hackathon_id = $1;

-- name: JudgingResultsPlacementsInsert :exec
-- The placings of one compute. The scores arrive already rounded to hundredths.
INSERT INTO judging_placement (hackathon_id, entry_id, scope, scope_label, placement, score, raw_score, evaluation_count, computed_at)
SELECT sqlc.arg(hackathon_id), e.entry_id, s.scope, l.scope_label, p.placement, c.score::numeric(4,2), w.raw_score::numeric(4,2), n.evaluation_count, sqlc.arg(computed_at)::pg_catalog.timestamptz
FROM unnest(sqlc.arg(entry_ids)::uuid[]) WITH ORDINALITY AS e(entry_id, i)
JOIN unnest(sqlc.arg(scopes)::text[]) WITH ORDINALITY AS s(scope, i) USING (i)
JOIN unnest(sqlc.arg(scope_labels)::text[]) WITH ORDINALITY AS l(scope_label, i) USING (i)
JOIN unnest(sqlc.arg(placements)::int[]) WITH ORDINALITY AS p(placement, i) USING (i)
JOIN unnest(sqlc.arg(scores)::float8[]) WITH ORDINALITY AS c(score, i) USING (i)
JOIN unnest(sqlc.arg(raw_scores)::float8[]) WITH ORDINALITY AS w(raw_score, i) USING (i)
JOIN unnest(sqlc.arg(evaluation_counts)::int[]) WITH ORDINALITY AS n(evaluation_count, i) USING (i);

-- name: JudgingResultsPublish :execrows
UPDATE judging_placement SET published_at = sqlc.arg(now)::pg_catalog.timestamptz
WHERE hackathon_id = sqlc.arg(hackathon_id) AND published_at IS NULL;

-- name: JudgingResultsUnpublish :execrows
UPDATE judging_placement SET published_at = NULL
WHERE hackathon_id = $1 AND published_at IS NOT NULL;

-- name: JudgingResultsPlacements :many
-- The placings with their projects, by scope label, then place, then title.
SELECT p.id, p.scope, p.scope_label, p.placement, p.score, p.raw_score, p.evaluation_count, p.published_at, p.computed_at,
  e.id AS entry_id, e.title, e.deleted_at, e.prize_ineligible_at
FROM judging_placement p
JOIN judging_entry e ON e.id = p.entry_id
WHERE p.hackathon_id = $1
ORDER BY p.scope_label, p.placement, e.title;

-- name: JudgingResultsChangesSince :one
-- Evaluations saved and projects changed after a compute.
SELECT (
  (SELECT count(*) FROM judging_evaluation v WHERE v.hackathon_id = sqlc.arg(hackathon_id) AND v.updated_at > sqlc.arg(since)::pg_catalog.timestamptz)
  + (SELECT count(*) FROM judging_entry n WHERE n.hackathon_id = sqlc.arg(hackathon_id) AND n.updated_at > sqlc.arg(since)::pg_catalog.timestamptz)
)::int AS changes;

-- name: JudgingResultsEvaluationFingerprint :one
-- How many evaluations the edition has and when one was last saved (the epoch for none).
SELECT count(*)::int AS n, coalesce(max(updated_at), 'epoch')::pg_catalog.timestamptz AS latest
FROM judging_evaluation WHERE hackathon_id = $1;

-- name: JudgingResultsEntryFingerprint :one
-- The same two for the projects compute ranks.
SELECT count(*)::int AS n, coalesce(max(updated_at), 'epoch')::pg_catalog.timestamptz AS latest
FROM judging_entry
WHERE hackathon_id = $1 AND deleted_at IS NULL AND prize_ineligible_at IS NULL;

-- name: JudgingResultsJudges :many
SELECT id, display_name, kind FROM judging_judge WHERE hackathon_id = $1;

-- name: JudgingResultsAppointment :one
SELECT a.id, a.entry_id, a.challenge_id, a.starts_at, a.ends_at,
  e.title, c.label AS challenge, r.name AS room, b.name AS building
FROM judging_appointment a
JOIN judging_entry e ON e.id = a.entry_id
JOIN judging_challenge c ON c.id = a.challenge_id
JOIN judging_room r ON r.id = a.room_id
LEFT JOIN judging_building b ON b.id = r.building_id
WHERE a.id = sqlc.arg(id) AND a.hackathon_id = sqlc.arg(hackathon_id);

-- name: JudgingResultsAppointmentEvaluations :many
SELECT e.id, j.id AS judge_id, j.display_name AS judge_name, j.kind, e.is_complete, e.auto_submitted_at, e.updated_at
FROM judging_evaluation e
JOIN judging_judge j ON j.id = e.judge_id
WHERE e.hackathon_id = sqlc.arg(hackathon_id) AND e.appointment_id = sqlc.arg(appointment_id);

-- name: JudgingResultsAppointmentDrafts :many
SELECT j.id AS judge_id, j.display_name AS judge_name, j.kind, d.updated_at
FROM judging_evaluation_draft d
JOIN judging_judge j ON j.id = d.judge_id
WHERE d.hackathon_id = sqlc.arg(hackathon_id) AND d.appointment_id = sqlc.arg(appointment_id);

-- name: JudgingResultsEvaluatedElsewhere :one
-- Whether the project and challenge have an evaluation outside this slot: an untimed
-- visit, or a slot it was moved from.
SELECT EXISTS (
  SELECT 1 FROM judging_evaluation
  WHERE hackathon_id = sqlc.arg(hackathon_id) AND entry_id = sqlc.arg(entry_id) AND challenge_id = sqlc.arg(challenge_id)
    AND (appointment_id IS NULL OR appointment_id <> sqlc.arg(appointment_id))
);

-- name: JudgingResultsRatings :many
SELECT r.evaluation_id, i.id AS item_id, i.label, r.value
FROM judging_evaluation_rating r
JOIN judging_rubric_item i ON i.id = r.item_id
WHERE r.evaluation_id = ANY(sqlc.arg(evaluation_ids)::uuid[])
ORDER BY i.display_order;

-- name: JudgingResultsResponses :many
SELECT r.evaluation_id, i.id AS item_id, i.label, r.value, r.is_public
FROM judging_evaluation_response r
JOIN judging_rubric_item i ON i.id = r.item_id
WHERE r.evaluation_id = ANY(sqlc.arg(evaluation_ids)::uuid[])
ORDER BY i.display_order;

-- name: JudgingResultsAudit :many
-- The edition's evaluations, newest first, of one project when entry_id is given.
SELECT e.id, en.id AS entry_id, en.title, c.id AS challenge_id, c.label AS challenge,
  j.id AS judge_id, j.display_name AS judge_name, j.kind,
  e.appointment_id, e.is_complete, e.revision, e.submitted_at, e.auto_submitted_at, e.updated_at
FROM judging_evaluation e
JOIN judging_entry en ON en.id = e.entry_id
JOIN judging_challenge c ON c.id = e.challenge_id
JOIN judging_judge j ON j.id = e.judge_id
WHERE e.hackathon_id = sqlc.arg(hackathon_id)
  AND (sqlc.narg(entry_id)::uuid IS NULL OR e.entry_id = sqlc.narg(entry_id)::uuid)
ORDER BY e.updated_at DESC
LIMIT 500;

-- name: JudgingResultsRatingValues :many
-- The rating values of the evaluations given, for the audit's scores.
SELECT evaluation_id, value FROM judging_evaluation_rating
WHERE evaluation_id = ANY(sqlc.arg(evaluation_ids)::uuid[]);

-- name: JudgingResultsRevisedEvaluation :one
SELECT e.id, en.title, c.label AS challenge, j.display_name AS judge_name, j.kind,
  e.revision, e.is_complete, e.auto_submitted_at, e.updated_at
FROM judging_evaluation e
JOIN judging_entry en ON en.id = e.entry_id
JOIN judging_challenge c ON c.id = e.challenge_id
JOIN judging_judge j ON j.id = e.judge_id
WHERE e.id = sqlc.arg(id) AND e.hackathon_id = sqlc.arg(hackathon_id);

-- name: JudgingResultsRevisions :many
SELECT id, revision, snapshot, created_at FROM judging_evaluation_revision
WHERE evaluation_id = $1
ORDER BY revision DESC;

-- name: JudgingResultsRubric :many
SELECT id, kind, label FROM judging_rubric_item
WHERE hackathon_id = $1
ORDER BY display_order;
