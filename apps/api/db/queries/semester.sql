-- name: SemesterCounts :one
-- What a semester has so far. Only a week that still exists has a session: a
-- deleted week leaves its event behind.
SELECT
  count(*)::int AS workshops,
  count(*) FILTER (WHERE w.is_published)::int AS workshops_published,
  count(*) FILTER (WHERE w.is_published AND w.recording_url IS NOT NULL)::int AS recordings,
  count(e.id)::int AS sessions_dated
FROM bootcamp_workshop w
LEFT JOIN event e ON e.bootcamp_term = w.term AND e.bootcamp_week = w.week
WHERE w.term = sqlc.arg('term')::text;

-- name: CopyWorkshops :execrows
-- Weeks and titles only, as drafts. A week to_term already has is left alone.
INSERT INTO bootcamp_workshop (term, week, title)
SELECT sqlc.arg('to_term')::text, week, title
FROM bootcamp_workshop
WHERE term = sqlc.arg('from_term')::text
ON CONFLICT DO NOTHING;
