-- name: ContentHackathonStatus :one
-- No row means the edition does not exist.
SELECT status FROM hackathon WHERE id = $1;

-- name: ContentProjectForAdmin :one
SELECT id, hackathon_id, status FROM hackathon_project WHERE id = $1;

-- name: ContentUpdateProject :one
-- A field left NULL stays as it was. A link is set, and set to NULL, only when
-- its set_ flag says the caller named it: NULL is how it is cleared.
UPDATE hackathon_project SET
  name = COALESCE(sqlc.narg('name'), name),
  description = COALESCE(sqlc.narg('description'), description),
  github_url = CASE WHEN sqlc.arg('set_github_url')::bool THEN sqlc.narg('github_url') ELSE github_url END,
  demo_url = CASE WHEN sqlc.arg('set_demo_url')::bool THEN sqlc.narg('demo_url') ELSE demo_url END,
  video_url = CASE WHEN sqlc.arg('set_video_url')::bool THEN sqlc.narg('video_url') ELSE video_url END,
  updated_at = sqlc.arg('now')
WHERE id = sqlc.arg('id')
RETURNING *;

-- name: ContentHasLiveEntry :one
-- Judging has the project once it was promoted into an entry that is still live.
SELECT EXISTS (SELECT 1 FROM judging_entry WHERE source_project_id = sqlc.arg('project_id')::uuid AND deleted_at IS NULL);

-- name: ContentWithdrawProject :exec
UPDATE hackathon_project
SET status = 'draft', submitted_at = NULL, withdrawn_by_admin_at = sqlc.arg('now')::pg_catalog.timestamptz, updated_at = sqlc.arg('now')::pg_catalog.timestamptz
WHERE id = sqlc.arg('id');

-- name: ContentRemoveEntries :exec
-- A soft delete: evaluations already written keep pointing at the entry.
UPDATE judging_entry
SET deleted_at = sqlc.arg('now')::pg_catalog.timestamptz, deleted_by_id = sqlc.arg('actor'), updated_at = sqlc.arg('now')::pg_catalog.timestamptz
WHERE source_project_id = sqlc.arg('project_id')::uuid AND deleted_at IS NULL;

-- name: ContentLegacyResults :many
-- The published placings of the retired pool-dispatch judging.
SELECT r.id, r.track, r.placement, r.weighted_score,
  jp.name AS project_name, jp.team_members AS project_team_members,
  sp.name AS source_name, sp.github_url, sp.demo_url, t.name AS team_name
FROM hackathon_result r
JOIN judging_project jp ON jp.id = r.project_id
LEFT JOIN hackathon_project sp ON sp.id = r.source_project_id
LEFT JOIN hackathon_team t ON t.id = sp.team_id
WHERE r.hackathon_id = $1 AND r.published_at IS NOT NULL;

-- name: ContentPlacements :many
-- The published placings of room judging. A project an organiser pulled after
-- the placings went out leaves the list at once, and so does a team pulled from
-- prizes. Only the two timestamps are read, to filter on.
SELECT p.id, p.scope, p.scope_label, p.placement, p.score,
  e.id AS entry_id, e.title, e.submission_url, e.demo_links,
  sp.id AS source_id, sp.github_url, sp.demo_url, t.name AS team_name
FROM judging_placement p
JOIN judging_entry e ON e.id = p.entry_id
LEFT JOIN hackathon_project sp ON sp.id = e.source_project_id
LEFT JOIN hackathon_team t ON t.id = sp.team_id
WHERE p.hackathon_id = $1 AND p.published_at IS NOT NULL
  AND e.deleted_at IS NULL AND e.prize_ineligible_at IS NULL;

-- name: ContentProjects :many
-- Every project of an edition with its team. The row is returned whole and the
-- handler leaves submitted_by_id off.
SELECT sqlc.embed(p),
  t.id AS team_ref_id, t.name AS team_ref_name, t.hackathon_id AS team_hackathon_id,
  t.description AS team_description, t.max_members AS team_max_members, t.captain_id AS team_captain_id,
  t.is_open AS team_is_open, t.created_at AS team_created_at, t.updated_at AS team_updated_at
FROM hackathon_project p
LEFT JOIN hackathon_team t ON t.id = p.team_id
WHERE p.hackathon_id = $1
ORDER BY p.submitted_at DESC;

-- name: ContentRoster :many
SELECT p.team_id, p.hackathon_id, p.user_id, u.name AS user_name, u.image AS user_image
FROM hackathon_participant p
JOIN "user" u ON u.id = p.user_id
WHERE p.hackathon_id = $1 AND p.team_id IS NOT NULL
ORDER BY p.registered_at, p.id;

-- name: ContentPublicProjects :many
SELECT sqlc.embed(p), t.id AS team_ref_id, t.name AS team_ref_name
FROM hackathon_project p
LEFT JOIN hackathon_team t ON t.id = p.team_id
WHERE p.hackathon_id = $1 AND p.status = ANY(sqlc.arg('statuses')::text[])
ORDER BY p.submitted_at DESC
LIMIT sqlc.arg('lim') OFFSET sqlc.arg('off');

-- name: ContentMyParticipant :one
-- The caller's registration with its team: one round trip.
SELECT sqlc.embed(p),
  t.id AS team_ref_id, t.hackathon_id AS team_hackathon_id, t.name AS team_name, t.description AS team_description,
  t.max_members AS team_max_members, t.captain_id AS team_captain_id, t.is_open AS team_is_open,
  t.created_at AS team_created_at, t.updated_at AS team_updated_at
FROM hackathon_participant p
LEFT JOIN hackathon_team t ON t.id = p.team_id
WHERE p.hackathon_id = $1 AND p.user_id = $2;

-- name: ContentHackathonExists :one
SELECT EXISTS (SELECT 1 FROM hackathon WHERE id = $1);

-- name: ContentAudienceInterested :many
-- The address comes from the user row, not from the interest or participant row,
-- so it is the one they actually use.
SELECT hi.user_id, u.email
FROM hackathon_interest hi
JOIN "user" u ON u.id = hi.user_id
WHERE hi.hackathon_id = $1
ORDER BY hi.user_id;

-- name: ContentAudienceJudges :many
-- Judges still in play: waiting for approval or approved. An application whose
-- assignment was rejected is left out.
SELECT j.user_id, u.email
FROM judge j
JOIN "user" u ON u.id = j.user_id
WHERE j.hackathon_id = $1
  AND NOT EXISTS (SELECT 1 FROM judge_assignment ja WHERE ja.judge_id = j.id AND ja.status = 'rejected')
  AND (NOT sqlc.arg('unanswered_only')::bool OR j.can_attend_in_person IS NULL)
ORDER BY j.user_id;

-- name: ContentAudienceParticipants :many
SELECT hp.user_id, u.email
FROM hackathon_participant hp
JOIN "user" u ON u.id = hp.user_id
WHERE hp.hackathon_id = $1 AND hp.registration_status = ANY(sqlc.arg('statuses')::text[])
ORDER BY hp.user_id;

-- name: ContentNotAppliedAccounts :many
-- Members, lapsed ones too, the interest list and any account an organiser typed,
-- less everyone who applied, whatever came of it. A ban covers every hackathon
-- and is keyed by trimmed, lowercased address.
SELECT u.id AS user_id, u.name, u.email
FROM "user" u
WHERE (EXISTS (SELECT 1 FROM member m WHERE m.user_id = u.id)
    OR EXISTS (SELECT 1 FROM hackathon_interest hi WHERE hi.user_id = u.id AND hi.hackathon_id = sqlc.arg('hackathon_id'))
    OR lower(trim(u.email)) = ANY(sqlc.arg('extra_emails')::text[]))
  AND NOT EXISTS (SELECT 1 FROM hackathon_participant hp WHERE hp.user_id = u.id AND hp.hackathon_id = sqlc.arg('hackathon_id'))
  AND NOT EXISTS (SELECT 1 FROM hackathon_ban b WHERE b.email = lower(trim(u.email)))
ORDER BY u.id;

-- name: ContentAddressesSpokenFor :many
-- Which typed addresses are not to be mailed as strangers: an account has them, so
-- ContentNotAppliedAccounts has decided, or they are banned.
SELECT lower(trim(u.email))::text AS email FROM "user" u WHERE lower(trim(u.email)) = ANY(sqlc.arg('emails')::text[])
UNION
SELECT b.email FROM hackathon_ban b WHERE b.email = ANY(sqlc.arg('emails')::text[]);

-- name: ContentUnfinishedAccounts :many
-- Owners of a saved draft who did not apply, under the exclusions of
-- RemindersClaim but with no wait. The draft's answers are not read.
SELECT u.id AS user_id, u.name, u.email, d.updated_at, d.reminder_sent_at
FROM hackathon_application_draft d
JOIN "user" u ON u.id = d.user_id
WHERE d.hackathon_id = sqlc.arg('hackathon_id')
  AND NOT EXISTS (SELECT 1 FROM hackathon_participant p WHERE p.hackathon_id = d.hackathon_id AND p.user_id = d.user_id)
  AND NOT EXISTS (SELECT 1 FROM judge j WHERE j.hackathon_id = d.hackathon_id AND j.user_id = d.user_id)
  AND NOT EXISTS (SELECT 1 FROM hackathon_ban b WHERE b.email = lower(trim(u.email)))
ORDER BY d.updated_at DESC, u.id;

-- name: ContentListAnnouncements :many
-- sent counts rows emailed: an in-app post is born with sent_at stamped, and
-- only a send sets claimed_at. pending is counted directly, because
-- total - sent - failed would leave in-app rows looking like an unfinished send.
SELECT a.id, a.subject, a.audience, a.created_at,
  count(r.id)::int AS total,
  (count(r.id) FILTER (WHERE r.sent_at IS NOT NULL AND r.claimed_at IS NOT NULL))::int AS sent,
  count(r.failed_at)::int AS failed,
  (count(r.id) FILTER (WHERE r.sent_at IS NULL AND r.failed_at IS NULL))::int AS pending,
  (count(r.id) > 0 AND count(r.id) FILTER (WHERE r.sent_at IS NOT NULL AND r.claimed_at IS NULL) = count(r.id))::bool AS in_app_only
FROM hackathon_announcement a
LEFT JOIN hackathon_announcement_recipient r ON r.announcement_id = a.id
WHERE a.hackathon_id = $1
GROUP BY a.id
ORDER BY a.created_at DESC
LIMIT 50;

-- name: ContentInsertAnnouncement :one
INSERT INTO hackathon_announcement (hackathon_id, audience, subject, heading, body, cta_label, cta_url, created_by_id)
VALUES ($1, $2, $3, $4, $5, sqlc.narg('cta_label'), sqlc.narg('cta_url'), $6)
RETURNING id;

-- name: ContentInsertRecipients :exec
-- An in-app post has no send step, so its rows are born delivered: left without
-- sent_at, they would read as an unfinished send that "Resume sending" mails to
-- everybody. claimed_at stays NULL, which is how a send is told from a post.
-- An empty user id is an address with no account.
INSERT INTO hackathon_announcement_recipient (announcement_id, user_id, email, sent_at)
SELECT sqlc.arg('announcement_id')::uuid, NULLIF(r.user_id, ''), r.email,
  CASE WHEN sqlc.arg('in_app')::bool THEN sqlc.arg('now')::pg_catalog.timestamptz END
FROM (SELECT unnest(sqlc.arg('user_ids')::text[]) AS user_id, unnest(sqlc.arg('emails')::text[]) AS email) r;

-- name: ContentUserEmail :one
SELECT email FROM "user" WHERE id = $1;

-- name: ContentMyAnnouncements :many
-- Read off the recipient rows frozen at compose time, so somebody who registered
-- afterwards does not see a message that was never sent to them. The judge
-- audiences are not for hackers, and the last two were asked to apply: whoever
-- reads this page since has.
SELECT a.id, a.subject, a.heading, a.body, a.cta_label, a.cta_url, a.created_at, r.sent_at AS delivered_at
FROM hackathon_announcement a
JOIN hackathon_announcement_recipient r ON r.announcement_id = a.id AND r.user_id = sqlc.arg('user_id')::text
WHERE a.hackathon_id = $1 AND a.audience NOT IN ('judges', 'judges_in_person_unanswered', 'not_applied', 'unfinished')
ORDER BY a.created_at DESC
LIMIT 3;

-- name: ContentAnnouncement :one
SELECT a.*, h.name AS hackathon_name FROM hackathon_announcement a
JOIN hackathon h ON h.id = a.hackathon_id WHERE a.id = $1;

-- name: ContentHackathonName :one
SELECT name FROM hackathon WHERE id = $1;

-- name: ContentClaimRecipients :many
-- One atomic UPDATE claims the batch, so two overlapping requests cannot both
-- mail the same rows: the loser gets a smaller batch. A claim older than the
-- cutoff is reclaimable, or a request that died mid-flight would hold its rows
-- for ever. A rejected address is left alone rather than retried on every batch.
UPDATE hackathon_announcement_recipient
SET claimed_at = sqlc.arg('now')::pg_catalog.timestamptz
WHERE id IN (
  SELECT r.id FROM hackathon_announcement_recipient r
  WHERE r.announcement_id = sqlc.arg('announcement_id') AND r.sent_at IS NULL AND r.failed_at IS NULL
    AND (r.claimed_at IS NULL OR r.claimed_at < sqlc.arg('cutoff')::pg_catalog.timestamptz)
  ORDER BY r.id
  LIMIT sqlc.arg('batch')
)
AND announcement_id = sqlc.arg('announcement_id') AND sent_at IS NULL AND failed_at IS NULL
AND (claimed_at IS NULL OR claimed_at < sqlc.arg('cutoff')::pg_catalog.timestamptz)
RETURNING id, email;

-- name: ContentMarkSent :exec
UPDATE hackathon_announcement_recipient SET sent_at = sqlc.arg('at')::pg_catalog.timestamptz WHERE id = $1;

-- name: ContentMarkFailed :exec
UPDATE hackathon_announcement_recipient SET failed_at = sqlc.arg('at')::pg_catalog.timestamptz WHERE id = $1;

-- name: ContentReleaseClaims :exec
-- Hands back the claim on everyone a batch never reached.
UPDATE hackathon_announcement_recipient SET claimed_at = NULL
WHERE id = ANY($1::uuid[]) AND sent_at IS NULL AND failed_at IS NULL;

-- name: ContentRemainingRecipients :one
SELECT count(*)::int FROM hackathon_announcement_recipient
WHERE announcement_id = $1 AND sent_at IS NULL AND failed_at IS NULL;
