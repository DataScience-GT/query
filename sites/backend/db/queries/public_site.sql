-- name: PublicUpcomingEvents :many
-- Club events from $1 on, soonest first, counted in the same read. qr_code is not
-- selected: it checks anyone in.
SELECT e.id, e.title, e.description, e.location, e.event_date, e.max_check_ins,
  (SELECT count(*) FROM event_check_in c WHERE c.event_id = e.id)::int AS current_check_ins
FROM event e
WHERE e.bootcamp_term IS NULL AND e.event_date >= $1
ORDER BY e.event_date ASC, e.id ASC
LIMIT 20;

-- name: PublicPastEvents :many
-- Club events before $1, most recent first.
SELECT e.id, e.title, e.description, e.location, e.event_date, e.max_check_ins,
  (SELECT count(*) FROM event_check_in c WHERE c.event_id = e.id)::int AS current_check_ins
FROM event e
WHERE e.bootcamp_term IS NULL AND e.event_date < $1
ORDER BY e.event_date DESC, e.id DESC
LIMIT 20;

-- name: PublicBootcampSessions :many
SELECT e.id, e.title, e.location, e.event_date, e.bootcamp_week
FROM event e
WHERE e.bootcamp_term = $1 AND e.bootcamp_week IS NOT NULL
ORDER BY e.event_date ASC, e.id ASC
LIMIT 30;

-- name: PublicClubProjects :many
SELECT id, slug, name, status, lead_name, summary, tech, repo_url, join_url,
  capacity_note, term, initiative_id, sort_order
FROM club_project
WHERE is_published
ORDER BY sort_order ASC, name ASC;
