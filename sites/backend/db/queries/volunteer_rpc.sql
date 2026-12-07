-- name: VolunteerOwnApplication :one
-- The caller's application for one edition. The review columns stay off.
SELECT id, status, mode, answers, reviewed_at, checked_in_at, created_at, updated_at
FROM hackathon_volunteer_application
WHERE user_id = $1 AND hackathon_id = $2;

-- name: VolunteerApply :one
-- The unique (user, edition) index decides a double submit: the second finds the
-- row the first wrote and gets no row back.
INSERT INTO hackathon_volunteer_application (user_id, hackathon_id, mode, answers)
VALUES ($1, $2, $3, $4)
ON CONFLICT DO NOTHING
RETURNING id;

-- name: VolunteerReopen :one
-- Only a withdrawn application can start over, and the update is conditional so a
-- decision made a moment ago is never overwritten. Starting over starts at the
-- desk too.
UPDATE hackathon_volunteer_application
SET status = 'pending', mode = @mode, answers = @answers, reviewed_by_id = NULL, reviewed_at = NULL,
    updated_at = sqlc.arg(at)::pg_catalog.timestamptz, checked_in_at = NULL, checked_in_by_id = NULL
WHERE user_id = @user_id AND hackathon_id = @hackathon_id AND status = 'withdrawn'
RETURNING id;

-- name: VolunteerCorrect :one
-- Corrects the answers of a pending application and nothing else: only an
-- organizer moves the status.
UPDATE hackathon_volunteer_application
SET mode = @mode, answers = @answers, updated_at = sqlc.arg(at)::pg_catalog.timestamptz
WHERE user_id = @user_id AND hackathon_id = @hackathon_id AND status = 'pending'
RETURNING id;

-- name: VolunteerStatusOf :one
SELECT status FROM hackathon_volunteer_application WHERE user_id = $1 AND hackathon_id = $2;

-- name: VolunteerWithdraw :one
-- Stepping back ends the shift and its check-in.
UPDATE hackathon_volunteer_application
SET status = 'withdrawn', updated_at = sqlc.arg(at)::pg_catalog.timestamptz, checked_in_at = NULL, checked_in_by_id = NULL
WHERE user_id = @user_id AND hackathon_id = @hackathon_id AND status IN ('pending', 'approved')
RETURNING id;

-- name: VolunteerRoster :many
-- Every application for an edition, with the person: one read, because an
-- edition has tens of volunteers and filtering and counting happen on the rows.
SELECT a.id, a.user_id, a.hackathon_id, a.status, a.mode, a.answers, a.reviewed_by_id, a.reviewed_at,
       a.checked_in_at, a.checked_in_by_id, a.created_at, a.updated_at,
       u.name AS user_name, u.email AS user_email, u.image AS user_image
FROM hackathon_volunteer_application a
JOIN "user" u ON u.id = a.user_id
WHERE a.hackathon_id = $1
ORDER BY a.created_at DESC, a.id;

-- name: VolunteerForDecision :one
SELECT a.status, a.hackathon_id, a.user_id, a.mode, a.checked_in_at, a.checked_in_by_id, u.email
FROM hackathon_volunteer_application a
JOIN "user" u ON u.id = a.user_id
WHERE a.id = $1;

-- name: VolunteerDecide :one
-- Conditional on the status read before: two organizers deciding at once cannot
-- both win, and neither can overwrite a withdrawal that landed in between. A
-- declined volunteer is out of the shift, and approving them again means seeing
-- them at the desk again.
UPDATE hackathon_volunteer_application
SET status = @status, reviewed_by_id = @reviewer_id, reviewed_at = sqlc.arg(at)::pg_catalog.timestamptz, updated_at = sqlc.arg(at)::pg_catalog.timestamptz,
    checked_in_at = CASE WHEN @status = 'declined' THEN NULL ELSE checked_in_at END,
    checked_in_by_id = CASE WHEN @status = 'declined' THEN NULL ELSE checked_in_by_id END
WHERE id = @id AND status = @before
RETURNING id;

-- name: HackathonNameOf :one
SELECT name FROM hackathon WHERE id = $1;
