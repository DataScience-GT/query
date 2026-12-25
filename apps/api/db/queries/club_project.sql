-- name: ClubProjectSeasonOpen :one
-- A semester is open when it has a row.
SELECT EXISTS (SELECT 1 FROM club_project_opening WHERE term = $1);

-- name: ClubProjectOpenedTerms :many
-- Every semester that is open, which decides what the website lists.
SELECT term FROM club_project_opening;

-- name: ClubProjectSeasonOpenInsert :exec
INSERT INTO club_project_opening (term, opened_by_id) VALUES ($1, $2) ON CONFLICT DO NOTHING;

-- name: ClubProjectSeasonClose :exec
DELETE FROM club_project_opening WHERE term = $1;

-- name: ClubProjectList :many
-- Every row, published or not, in the order the website lists them.
SELECT id, name, status, lead_name, summary, tech, repo_url, join_url, capacity_note, term, sort_order, is_published
FROM club_project
ORDER BY sort_order ASC, name ASC;

-- name: ClubProjectInsert :one
INSERT INTO club_project (slug, name, status, lead_name, summary, tech, repo_url, join_url, capacity_note, term, sort_order, is_published)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
RETURNING id;

-- name: ClubProjectUpdate :execrows
-- The slug, the initiative behind the card and created_at stay as they are.
UPDATE club_project
SET name = $2, status = $3, lead_name = $4, summary = $5, tech = $6, repo_url = $7, join_url = $8,
  capacity_note = $9, term = $10, sort_order = $11, is_published = $12, updated_at = $13
WHERE id = $1;
