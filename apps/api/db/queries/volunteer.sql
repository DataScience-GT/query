-- name: ApprovedVolunteerEditions :many
-- The editions a person is approved to volunteer at, or just the one named. The
-- one place that answers "approved".
SELECT hackathon_id
FROM hackathon_volunteer_application
WHERE user_id = @user_id
  AND status = 'approved'
  AND (sqlc.narg('hackathon_id')::uuid IS NULL OR hackathon_id = sqlc.narg('hackathon_id')::uuid);

-- name: VolunteerEdition :one
-- What decides whether an edition takes, or still allows corrections to,
-- volunteer applications.
SELECT is_public, status, start_date, end_date FROM hackathon WHERE id = $1;
