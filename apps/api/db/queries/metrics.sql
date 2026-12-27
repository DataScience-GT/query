-- name: MembersActive :one
SELECT count(*) FROM member WHERE is_active AND membership_end_date > sqlc.arg(now);

-- name: MembersLapsed :one
SELECT count(*) FROM member WHERE membership_end_date IS NOT NULL AND membership_end_date <= sqlc.arg(now);

-- name: BootcampEnrolled :one
SELECT count(*) FROM member WHERE bootcamp_term = $1;

-- name: ResumeTotals :one
SELECT count(*)::bigint AS files, coalesce(sum(size_bytes), 0)::bigint AS bytes FROM member_resume;

-- name: LiveHackathons :many
-- Open (registration), closed (registration shut, event not finished) and in
-- progress (the weekend). A completed edition drops off on the next refresh.
SELECT id, name, status FROM hackathon WHERE status IN ('open', 'closed', 'in_progress');

-- name: ParticipantsByStatus :many
SELECT hackathon_id, registration_status, count(*) AS total
FROM hackathon_participant
WHERE hackathon_id = ANY(sqlc.arg(hackathon_ids)::uuid[])
GROUP BY hackathon_id, registration_status;

-- name: SubmittedProjects :many
SELECT hackathon_id, count(*) AS total
FROM hackathon_project
WHERE hackathon_id = ANY(sqlc.arg(hackathon_ids)::uuid[]) AND status <> 'draft' AND withdrawn_by_admin_at IS NULL
GROUP BY hackathon_id;

-- name: BadgeScansSince :many
SELECT e.hackathon_id, count(*) AS total
FROM hackathon_event_attendee a
JOIN hackathon_event e ON e.id = a.event_id
WHERE e.hackathon_id = ANY(sqlc.arg(hackathon_ids)::uuid[]) AND a.checked_in_at >= sqlc.arg(since)
GROUP BY e.hackathon_id;

-- name: JudgingProjects :many
SELECT hackathon_id, count(*) AS total
FROM judging_entry
WHERE hackathon_id = ANY(sqlc.arg(hackathon_ids)::uuid[]) AND deleted_at IS NULL
GROUP BY hackathon_id;

-- name: JudgeVotes :many
-- A score is an evaluation that holds a rating for every rating item, the ones
-- placings count, whether or not a written response was left empty. Keep the
-- condition equal to grade.HoldsEveryRating.
SELECT judging_evaluation.hackathon_id, count(*) AS total
FROM judging_evaluation
JOIN judging_entry e ON e.id = judging_evaluation.entry_id
WHERE judging_evaluation.hackathon_id = ANY(sqlc.arg(hackathon_ids)::uuid[]) AND e.deleted_at IS NULL
  AND (
    SELECT count(*) FROM judging_evaluation_rating AS r WHERE r.evaluation_id = judging_evaluation.id
  ) >= (
    SELECT count(*) FROM judging_rubric_item AS i WHERE i.hackathon_id = judging_evaluation.hackathon_id AND i.kind = 'rating'
  )
GROUP BY judging_evaluation.hackathon_id;

-- name: JudgingScorable :many
-- The editions where judging is open and, where a schedule is saved, its first
-- presentation has started. A scheduled project cannot be scored before its
-- presentation, and judging may be opened long before the first one.
SELECT c.hackathon_id
FROM judging_config c
WHERE c.hackathon_id = ANY(sqlc.arg(hackathon_ids)::uuid[]) AND c.state = 'open'
  AND NOT EXISTS (
    SELECT 1 FROM judging_schedule s
    WHERE s.hackathon_id = c.hackathon_id
      AND (SELECT min(a.starts_at)
           FROM judging_appointment a
           JOIN judging_entry e ON e.id = a.entry_id
           WHERE a.schedule_id = s.id AND e.deleted_at IS NULL) > sqlc.arg(now)::pg_catalog.timestamptz);
