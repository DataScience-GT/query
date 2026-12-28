-- name: HackerOffers :many
-- Places on live projects listed under an email and not yet claimed, by title.
SELECT m.id AS member_id, m.name, e.id AS entry_id, e.title, e.participant_count
FROM judging_entry_member m
JOIN judging_entry e ON e.id = m.entry_id
WHERE m.hackathon_id = sqlc.arg(hackathon_id)
  AND m.user_id IS NULL
  AND e.deleted_at IS NULL
  AND lower(m.email) = lower(sqlc.arg(email)::text)
ORDER BY e.title;

-- name: HackerListedEmail :one
SELECT email FROM judging_entry_member WHERE id = $1 AND hackathon_id = $2 LIMIT 1;

-- name: HackerClaimLinkPreview :one
-- A claim link with the place it names, found by its token.
SELECT l.token, l.consumed_at, l.expires_at,
       m.id AS member_id, m.name, m.user_id,
       e.id AS entry_id, e.title, e.participant_count, e.deleted_at
FROM judging_claim_link l
JOIN judging_entry_member m ON m.id = l.member_id
JOIN judging_entry e ON e.id = m.entry_id
WHERE l.token = sqlc.arg(token) AND l.hackathon_id = sqlc.arg(hackathon_id)
LIMIT 1;

-- name: HackerClaimLinkByToken :one
-- Locked, so two taps on one link take turns.
SELECT member_id, token, consumed_at, expires_at
FROM judging_claim_link
WHERE token = sqlc.arg(token) AND hackathon_id = sqlc.arg(hackathon_id)
FOR UPDATE;

-- name: HackerAccountsByEmail :many
-- Two rows are enough to tell one account from several.
SELECT id, name, email FROM "user" WHERE lower(email) = $1 LIMIT 2;

-- name: HackerMemberInsert :one
INSERT INTO judging_entry_member (entry_id, hackathon_id, name, email, display_order, invited_by_id)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING id;

-- name: HackerEntryParticipants :exec
-- updated_at is left alone: results read it as a change to what was ranked.
UPDATE judging_entry
SET participant_count = sqlc.arg(participant_count)
WHERE id = sqlc.arg(id);

-- name: HackerClaimLinkSent :exec
UPDATE judging_claim_link SET sent_at = sqlc.arg(now)::pg_catalog.timestamptz WHERE member_id = sqlc.arg(member_id);

-- name: HackerLiveEntry :one
SELECT id, title FROM judging_entry
WHERE id = $1 AND hackathon_id = $2 AND deleted_at IS NULL
LIMIT 1;

-- name: HackerAppointments :many
-- The project's presentations, in no order: the itinerary sorts them.
SELECT id, challenge_id, room_id, starts_at, deadline_at, ends_at
FROM judging_appointment
WHERE hackathon_id = $1 AND entry_id = $2;

-- name: HackerEvaluations :many
-- ratings_complete is grade.HoldsEveryRating("$1"), copied because sqlc cannot
-- splice it in: the rule placings rank on.
SELECT judge_id, challenge_id, appointment_id,
  (
    select count(*) from judging_evaluation_rating as r
    where r.evaluation_id = judging_evaluation.id
  ) >= (
    select count(*) from judging_rubric_item as i
    where i.hackathon_id = sqlc.arg(hackathon_id) and i.kind = 'rating'
  ) AS ratings_complete
FROM judging_evaluation
WHERE hackathon_id = sqlc.arg(hackathon_id) AND entry_id = sqlc.arg(entry_id);

-- name: HackerFeedbackEvaluations :many
-- The project's evaluations that hold every rating (grade.HoldsEveryRating), the
-- ones placings count.
SELECT judging_evaluation.id, judging_evaluation.challenge_id, judging_evaluation.submitted_at
FROM judging_evaluation
WHERE judging_evaluation.hackathon_id = sqlc.arg(hackathon_id)
  AND judging_evaluation.entry_id = sqlc.arg(entry_id)
  AND (
    select count(*) from judging_evaluation_rating as r
    where r.evaluation_id = judging_evaluation.id
  ) >= (
    select count(*) from judging_rubric_item as i
    where i.hackathon_id = sqlc.arg(hackathon_id) and i.kind = 'rating'
  );

-- name: HackerFeedbackResponses :many
-- The written answers a judge chose to share.
SELECT r.evaluation_id, i.label, i.display_order, r.value
FROM judging_evaluation_response r
JOIN judging_rubric_item i ON i.id = r.item_id
WHERE r.evaluation_id = ANY(sqlc.arg(evaluation_ids)::uuid[]) AND r.is_public
ORDER BY i.display_order, i.created_at;

-- name: HackerSearchProjects :many
-- pattern is the search with its LIKE characters escaped, wrapped in %.
SELECT id, title FROM judging_entry
WHERE hackathon_id = sqlc.arg(hackathon_id) AND deleted_at IS NULL AND title ILIKE sqlc.arg(pattern)::text
ORDER BY title
LIMIT 25;

-- name: HackerClaimRows :many
-- Every place of every live project, with its claim link and the account that
-- holds it.
SELECT m.id AS member_id, m.name, m.email, m.user_id, m.claimed_at, m.invited_by_id,
       e.id AS entry_id, e.title, e.source, e.participant_count,
       l.sent_at AS link_sent_at, l.consumed_at AS link_used_at,
       u.name AS claimed_by_name, u.email AS claimed_by_email
FROM judging_entry_member m
JOIN judging_entry e ON e.id = m.entry_id
LEFT JOIN judging_claim_link l ON l.member_id = m.id
LEFT JOIN "user" u ON u.id = m.user_id
WHERE m.hackathon_id = $1 AND e.deleted_at IS NULL
ORDER BY e.title, e.id, m.display_order, m.created_at;

-- name: HackerClaimCandidates :many
-- Unclaimed places that have not been sent a claim email, after the cursor.
SELECT m.id
FROM judging_entry_member m
JOIN judging_entry e ON e.id = m.entry_id
LEFT JOIN judging_claim_link l ON l.member_id = m.id
WHERE m.hackathon_id = sqlc.arg(hackathon_id)
  AND e.deleted_at IS NULL
  AND m.user_id IS NULL
  AND l.sent_at IS NULL
  AND (sqlc.narg(cursor)::uuid IS NULL OR m.id > sqlc.narg(cursor)::uuid)
ORDER BY m.id
LIMIT sqlc.arg(row_limit);
