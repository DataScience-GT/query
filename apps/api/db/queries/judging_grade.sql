-- name: GradeChallenges :many
SELECT * FROM judging_challenge WHERE hackathon_id = $1 ORDER BY display_order, label;

-- name: GradeRubric :many
SELECT * FROM judging_rubric_item WHERE hackathon_id = $1 ORDER BY display_order, created_at;

-- name: GradeSeat :one
-- The open room a judge sits in, if it is not archived.
SELECT r.id AS room_id, r.name AS room_name, r.challenge_id
FROM judging_presence p
JOIN judging_room r ON r.id = p.room_id
WHERE p.judge_id = $1 AND p.left_at IS NULL AND r.archived_at IS NULL
LIMIT 1;

-- name: GradeSwitches :one
SELECT state, show_all_scores, closed_at FROM judging_config WHERE hackathon_id = $1 LIMIT 1;

-- name: GradeConfigState :one
-- Share-locked: an organiser closing judging waits for writes already under way.
SELECT state FROM judging_config WHERE hackathon_id = $1 LIMIT 1 FOR SHARE;

-- name: GradeGuestSession :one
-- Share-locked: an organiser revoking the room's link waits for this write.
SELECT s.id, s.admitted_at
FROM judging_guest_session s
JOIN judging_room_link l ON l.id = s.link_id
JOIN judging_room r ON r.id = s.room_id
WHERE s.id = sqlc.arg(id)
  AND s.revoked_at IS NULL
  AND s.expires_at > sqlc.arg(now)::pg_catalog.timestamptz
  AND l.revoked_at IS NULL
  AND r.archived_at IS NULL
LIMIT 1
FOR SHARE OF s;

-- name: GradeOwnTeamEntries :many
-- The entries that have one of the users on their team: linked by account, listed by
-- the email on the account or the judge application (in lower case), or on the portal
-- team that submitted it.
SELECT e.id
FROM judging_entry e
WHERE e.id = ANY(sqlc.arg(entry_ids)::uuid[])
  AND (
    EXISTS (
      SELECT 1 FROM judging_entry_member m
      WHERE m.entry_id = e.id
        AND (
          m.user_id = ANY(sqlc.arg(user_ids)::text[])
          OR lower(m.email) IN (
            SELECT lower(u.email) FROM "user" u WHERE u.id = ANY(sqlc.arg(user_ids)::text[])
            UNION
            SELECT lower(j.email) FROM judge j
            WHERE j.user_id = ANY(sqlc.arg(user_ids)::text[]) AND j.hackathon_id = e.hackathon_id AND j.email IS NOT NULL
          )
        )
    )
    OR EXISTS (
      SELECT 1 FROM hackathon_project hp
      JOIN hackathon_participant pa ON pa.team_id = hp.team_id OR pa.id = hp.submitted_by_id
      WHERE hp.id = e.source_project_id AND pa.user_id = ANY(sqlc.arg(user_ids)::text[])
    )
  );

-- name: GradeEntryInChallenge :one
SELECT e.id, e.source_project_id, e.title, e.description, e.submission_url, e.demo_links,
       e.video_url, e.technologies, e.participant_count
FROM judging_entry e
JOIN judging_entry_challenge ec ON ec.entry_id = e.id AND ec.challenge_id = sqlc.arg(challenge_id)
WHERE e.id = sqlc.arg(entry_id) AND e.hackathon_id = sqlc.arg(hackathon_id) AND e.deleted_at IS NULL
LIMIT 1;

-- name: GradeSchedule :one
SELECT id, setup_minutes, judging_minutes FROM judging_schedule WHERE hackathon_id = $1 LIMIT 1;

-- name: GradeAppointment :one
SELECT id, room_id, starts_at, deadline_at, ends_at, assigned_judge_id
FROM judging_appointment
WHERE schedule_id = $1 AND entry_id = $2 AND challenge_id = $3
LIMIT 1;

-- name: GradeLockGrading :exec
-- Serialises the writers of one project's grade for one challenge until the
-- transaction ends. Transaction level, so it is safe behind a pooler.
SELECT pg_advisory_xact_lock(hashtextextended(sqlc.arg(key)::text, 0));

-- name: GradeOtherEvaluators :many
SELECT judge_id FROM judging_evaluation
WHERE entry_id = $1 AND challenge_id = $2 AND judge_id <> $3;

-- name: GradeOtherDrafts :many
SELECT judge_id, updated_at, deadline_at FROM judging_evaluation_draft
WHERE entry_id = $1 AND challenge_id = $2 AND judge_id <> $3
  AND (appointment_id IS NULL OR deadline_at IS NOT NULL);

-- name: GradeEvaluationInsert :one
INSERT INTO judging_evaluation (hackathon_id, judge_id, entry_id, challenge_id, appointment_id, is_complete, revision,
                                submitted_at, auto_submitted_at, created_at, updated_at)
VALUES (sqlc.arg(hackathon_id), sqlc.arg(judge_id), sqlc.arg(entry_id), sqlc.arg(challenge_id), sqlc.narg(appointment_id),
        sqlc.arg(is_complete), sqlc.arg(revision), sqlc.arg(at)::pg_catalog.timestamptz, sqlc.narg(auto_submitted_at),
        sqlc.arg(at)::pg_catalog.timestamptz, sqlc.arg(at)::pg_catalog.timestamptz)
RETURNING id;

-- name: GradeEvaluationRewrite :exec
UPDATE judging_evaluation SET revision = $2, is_complete = $3, updated_at = $4 WHERE id = $1;

-- name: GradeRatingsDelete :exec
DELETE FROM judging_evaluation_rating WHERE evaluation_id = $1;

-- name: GradeResponsesDelete :exec
DELETE FROM judging_evaluation_response WHERE evaluation_id = $1;

-- name: GradeRatingsInsert :exec
INSERT INTO judging_evaluation_rating (evaluation_id, item_id, value)
SELECT sqlc.arg(evaluation_id), i.item_id, v.value
FROM unnest(sqlc.arg(item_ids)::uuid[]) WITH ORDINALITY AS i(item_id, n)
JOIN unnest(sqlc.arg(values)::int[]) WITH ORDINALITY AS v(value, n) USING (n);

-- name: GradeResponsesInsert :exec
INSERT INTO judging_evaluation_response (evaluation_id, item_id, value, is_public)
SELECT sqlc.arg(evaluation_id), i.item_id, v.value, p.is_public
FROM unnest(sqlc.arg(item_ids)::uuid[]) WITH ORDINALITY AS i(item_id, n)
JOIN unnest(sqlc.arg(values)::text[]) WITH ORDINALITY AS v(value, n) USING (n)
JOIN unnest(sqlc.arg(is_public)::bool[]) WITH ORDINALITY AS p(is_public, n) USING (n);

-- name: GradeRevisionInsert :exec
INSERT INTO judging_evaluation_revision (evaluation_id, revision, snapshot, created_at)
VALUES (sqlc.arg(evaluation_id), sqlc.arg(revision), sqlc.arg(snapshot)::jsonb, sqlc.arg(created_at));

-- name: GradeScheduleFirstResult :exec
-- The first result of a presentation stamps the schedule, which from then on cannot be dropped.
UPDATE judging_schedule SET first_result_at = sqlc.arg(at)::pg_catalog.timestamptz
WHERE hackathon_id = sqlc.arg(hackathon_id) AND first_result_at IS NULL;

-- name: GradeDueAny :one
-- Drafts that could have been submitted: judging open, or closed after the
-- deadline passed. cutoff is now less the grace a judge's own submit gets.
SELECT d.id
FROM judging_evaluation_draft d
JOIN judging_config c ON c.hackathon_id = d.hackathon_id
WHERE d.hackathon_id = sqlc.arg(hackathon_id)
  AND d.deadline_at <= sqlc.arg(cutoff)::pg_catalog.timestamptz
  AND (c.state = 'open' OR (c.state = 'closed' AND d.deadline_at <= c.closed_at))
LIMIT 1;

-- name: GradeDueDrafts :many
-- SKIP LOCKED: concurrent readers never submit the same draft twice.
SELECT d.id, d.judge_id, d.entry_id, d.challenge_id, d.appointment_id, d.ratings, d.responses, d.deadline_at
FROM judging_evaluation_draft d
JOIN judging_config c ON c.hackathon_id = d.hackathon_id
WHERE d.hackathon_id = sqlc.arg(hackathon_id)
  AND d.deadline_at <= sqlc.arg(cutoff)::pg_catalog.timestamptz
  AND (c.state = 'open' OR (c.state = 'closed' AND d.deadline_at <= c.closed_at))
ORDER BY d.deadline_at
LIMIT sqlc.arg(batch)
FOR UPDATE OF d SKIP LOCKED;

-- name: GradeJudgeKinds :many
SELECT id, kind FROM judging_judge WHERE id = ANY(sqlc.arg(ids)::uuid[]);

-- name: GradeDraftRetain :exec
-- Keeps a draft's answers and drops its deadline, so nothing tries to submit it again.
UPDATE judging_evaluation_draft SET deadline_at = NULL WHERE id = $1;

-- name: GradeDraftDelete :exec
DELETE FROM judging_evaluation_draft WHERE id = $1;

-- name: GradeGuestSeatedAt :one
-- A guest judge still held a live session when at came.
SELECT s.id
FROM judging_guest_session s
JOIN judging_room_link l ON l.id = s.link_id
WHERE s.judge_id = sqlc.arg(judge_id)::uuid
  AND s.expires_at > sqlc.arg(at)::pg_catalog.timestamptz
  AND (s.revoked_at IS NULL OR s.revoked_at > sqlc.arg(at)::pg_catalog.timestamptz)
  AND (l.revoked_at IS NULL OR l.revoked_at > sqlc.arg(at)::pg_catalog.timestamptz)
LIMIT 1;

-- name: GradeEntryStillJudged :one
SELECT e.id
FROM judging_entry e
JOIN judging_entry_challenge ec ON ec.entry_id = e.id AND ec.challenge_id = sqlc.arg(challenge_id)
WHERE e.id = sqlc.arg(entry_id) AND e.deleted_at IS NULL
LIMIT 1;

-- name: GradeEvaluationOfProject :one
-- Any judge's evaluation of the project for the challenge.
SELECT id FROM judging_evaluation WHERE entry_id = $1 AND challenge_id = $2 LIMIT 1;

-- name: GradeQueueEntries :many
SELECT e.id
FROM judging_entry e
JOIN judging_entry_challenge ec ON ec.entry_id = e.id AND ec.challenge_id = sqlc.arg(challenge_id)
WHERE e.hackathon_id = sqlc.arg(hackathon_id) AND e.deleted_at IS NULL;

-- name: GradeQueueEvaluations :many
SELECT entry_id, judge_id FROM judging_evaluation
WHERE challenge_id = sqlc.arg(challenge_id) AND entry_id = ANY(sqlc.arg(entry_ids)::uuid[]);

-- name: GradeQueueDrafts :many
SELECT entry_id, judge_id, updated_at, deadline_at, revision FROM judging_evaluation_draft
WHERE challenge_id = sqlc.arg(challenge_id) AND entry_id = ANY(sqlc.arg(entry_ids)::uuid[])
  AND (appointment_id IS NULL OR deadline_at IS NOT NULL);

-- name: GradeQueueAppointments :many
SELECT id, entry_id, starts_at, deadline_at, assigned_judge_id FROM judging_appointment
WHERE schedule_id = sqlc.arg(schedule_id) AND challenge_id = sqlc.arg(challenge_id) AND room_id = sqlc.arg(room_id)
  AND entry_id = ANY(sqlc.arg(entry_ids)::uuid[]);

-- name: GradeEntryPrizes :many
-- The prizes below a group that the entry is entered in.
SELECT challenge_id FROM judging_entry_challenge
WHERE entry_id = sqlc.arg(entry_id) AND challenge_id = ANY(sqlc.arg(challenge_ids)::uuid[]);
