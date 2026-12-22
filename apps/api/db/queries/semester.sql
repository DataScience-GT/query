-- name: SemesterCounts :one
-- What a semester has so far. A session whose date was cleared keeps its term and
-- loses its week.
SELECT
  count(*)::int AS workshops,
  count(*) FILTER (WHERE is_published)::int AS workshops_published,
  count(*) FILTER (WHERE is_published AND recording_url IS NOT NULL)::int AS recordings,
  (SELECT count(*) FROM event WHERE bootcamp_term = sqlc.arg('term')::text AND bootcamp_week IS NOT NULL)::int AS sessions_dated
FROM bootcamp_workshop
WHERE term = sqlc.arg('term')::text;

-- name: CopyWorkshops :execrows
-- Weeks and titles only, as drafts. A week to_term already has is left alone.
INSERT INTO bootcamp_workshop (term, week, title)
SELECT sqlc.arg('to_term')::text, week, title
FROM bootcamp_workshop
WHERE term = sqlc.arg('from_term')::text
ON CONFLICT DO NOTHING;
