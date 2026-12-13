-- name: MembersActive :one
SELECT count(*) FROM member WHERE is_active AND membership_end_date > sqlc.arg(now);

-- name: MembersLapsed :one
SELECT count(*) FROM member WHERE membership_end_date IS NOT NULL AND membership_end_date <= sqlc.arg(now);

-- name: BootcampEnrolled :one
SELECT count(*) FROM member WHERE bootcamp_term = $1;

-- name: PaymentsUnlinked :one
SELECT count(*) FROM stripe_payment WHERE payment_status = 'paid' AND linked_user_id IS NULL;

-- name: PaidPaymentMetadata :many
-- The plan rides on the payment's metadata text, which Go reads.
SELECT metadata FROM stripe_payment WHERE payment_status = 'paid';

-- name: ResumeTotals :one
SELECT count(*)::bigint AS files, coalesce(sum(size_bytes), 0)::bigint AS bytes FROM member_resume;

-- name: LiveHackathons :many
-- Open (registration), closed (registration shut, event not finished) and in
-- progress (the weekend). A completed edition drops off on the next refresh.
SELECT id, name, status, judging_active FROM hackathon WHERE status IN ('open', 'closed', 'in_progress');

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
FROM judging_project
WHERE hackathon_id = ANY(sqlc.arg(hackathon_ids)::uuid[]) AND withdrawn_at IS NULL
GROUP BY hackathon_id;

-- name: JudgeVotes :many
SELECT p.hackathon_id, count(*) AS total
FROM judge_vote v
JOIN judging_project p ON p.id = v.project_id
WHERE p.hackathon_id = ANY(sqlc.arg(hackathon_ids)::uuid[]) AND p.withdrawn_at IS NULL
GROUP BY p.hackathon_id;
