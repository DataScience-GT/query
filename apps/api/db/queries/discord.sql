-- name: DiscordHackathon :one
SELECT id, name, status, start_date FROM hackathon WHERE id = $1;

-- name: DiscordParticipant :one
-- The columns the Discord step reads of one registration.
SELECT id, registration_status, food_group, ramadan_fasting, ramadan_role_opt_in,
       discord_user_id, discord_username, discord_linked_at
FROM hackathon_participant
WHERE hackathon_id = $1 AND user_id = $2;

-- name: DiscordParticipantsOfUser :many
-- Every registration of a person with its edition, for the default edition.
SELECT p.id, p.registration_status, p.food_group, p.ramadan_fasting, p.ramadan_role_opt_in,
       p.discord_user_id, p.discord_username, p.discord_linked_at,
       h.id AS hackathon_id, h.name AS hackathon_name, h.status AS hackathon_status,
       h.start_date AS hackathon_start_date
FROM hackathon_participant p
JOIN hackathon h ON h.id = p.hackathon_id
WHERE p.user_id = $1;

-- name: DiscordActiveJudge :one
SELECT EXISTS (
  SELECT 1 FROM judge WHERE hackathon_id = $1 AND user_id = $2 AND is_active
);

-- name: DiscordJudgeEditions :many
SELECT h.id, h.name, h.status, h.start_date
FROM judge j
JOIN hackathon h ON h.id = j.hackathon_id
WHERE j.user_id = $1 AND j.is_active;

-- name: DiscordVolunteerStaff :one
-- The person's active volunteer-tier admin row. Its expiry is judged by the caller.
SELECT expires_at FROM admin WHERE user_id = $1 AND is_active AND role = 'volunteer';

-- name: DiscordUserEmail :one
SELECT email FROM "user" WHERE id = $1;

-- name: DiscordVolunteerEditions :many
-- The editions a volunteer qualifies for: every open or live one for the staff
-- tier, the ones they were approved for as an applicant.
SELECT id, name, status, start_date
FROM hackathon
WHERE (@staff::boolean AND status IN ('open', 'closed', 'in_progress'))
   OR id = ANY(@approved::uuid[]);

-- name: LockHackathon :one
-- Balance rests on this lock: every bloom assignment for one hackathon runs one
-- at a time.
SELECT id FROM hackathon WHERE id = $1 FOR UPDATE;

-- name: BloomCounts :many
SELECT food_group, count(*)::int AS members
FROM hackathon_participant
WHERE hackathon_id = $1 AND food_group = ANY(@keys::text[])
GROUP BY food_group;

-- name: ParticipantBloom :one
SELECT food_group FROM hackathon_participant WHERE id = $1;

-- name: SetParticipantBloom :exec
UPDATE hackathon_participant SET food_group = $2 WHERE id = $1;

-- name: ParticipantsMissingBloom :many
-- Accepted people with no bloom yet, oldest registration first.
SELECT id FROM hackathon_participant
WHERE hackathon_id = $1
  AND registration_status IN ('approved', 'checked_in')
  AND food_group IS NULL
ORDER BY registered_at;

-- name: SetBloomForParticipants :exec
UPDATE hackathon_participant SET food_group = @food_group WHERE id = ANY(@ids::uuid[]);

-- name: DiscordLinkOfUser :one
SELECT * FROM discord_link WHERE user_id = $1 LIMIT 1;

-- name: StoredLink :one
SELECT discord_username FROM discord_link WHERE user_id = $1 LIMIT 1;

-- name: DiscordAccountHeldByAnotherLink :one
SELECT EXISTS (
  SELECT 1 FROM discord_link WHERE discord_user_id = $1 AND user_id <> $2
);

-- name: DiscordAccountHeldByAnotherParticipant :one
SELECT EXISTS (
  SELECT 1 FROM hackathon_participant
  WHERE hackathon_id = $1 AND discord_user_id = $2 AND user_id <> $3
);

-- name: UpsertDiscordLink :exec
-- A link belongs to the person: a second one replaces the first. roles_sig is
-- null until Discord has taken the roles.
INSERT INTO discord_link (user_id, discord_user_id, discord_username, linked_at,
                          access_token_enc, refresh_token_enc, token_expires_at, roles_sig)
VALUES ($1, $2, $3, $4, $5, $6, $7, NULL)
ON CONFLICT (user_id) DO UPDATE SET
  discord_user_id = EXCLUDED.discord_user_id,
  discord_username = EXCLUDED.discord_username,
  linked_at = EXCLUDED.linked_at,
  access_token_enc = EXCLUDED.access_token_enc,
  refresh_token_enc = EXCLUDED.refresh_token_enc,
  token_expires_at = EXCLUDED.token_expires_at,
  roles_sig = EXCLUDED.roles_sig;

-- name: RestoreDiscordLink :exec
-- Puts back what a link held before a failed attempt.
UPDATE discord_link SET
  discord_user_id = $2,
  discord_username = $3,
  linked_at = $4,
  access_token_enc = $5,
  refresh_token_enc = $6,
  token_expires_at = $7,
  roles_sig = $8
WHERE user_id = $1;

-- name: DeleteDiscordLink :exec
DELETE FROM discord_link WHERE user_id = $1;

-- name: MirrorLinkOnParticipant :exec
-- An accepted hacker's link is copied onto their registration, which carries the
-- Ramadan choice and the roster columns.
UPDATE hackathon_participant SET
  discord_user_id = $3,
  discord_username = $4,
  discord_linked_at = $5,
  ramadan_role_opt_in = $6,
  updated_at = $5
WHERE id = $1 AND hackathon_id = $2;

-- name: SetParticipantDiscord :exec
-- Puts the Discord columns of a registration back, or clears them with nulls.
UPDATE hackathon_participant SET
  discord_user_id = $2,
  discord_username = $3,
  discord_linked_at = $4,
  ramadan_role_opt_in = $5
WHERE id = $1;

-- name: SetRolesSig :exec
UPDATE discord_link SET roles_sig = $2 WHERE user_id = $1;

-- name: ClearParticipantDiscord :exec
-- Forgets the Discord link on every one of a person's registrations: the link is
-- the person's, so a copy left at another edition would still read as linked and
-- keep that account from linking there.
UPDATE hackathon_participant SET
  discord_user_id = NULL, discord_username = NULL, discord_linked_at = NULL,
  ramadan_role_opt_in = NULL, updated_at = $2
WHERE user_id = $1 AND (discord_user_id IS NOT NULL OR ramadan_role_opt_in IS NOT NULL);

-- name: DropLinkOfAccount :exec
-- Discord says the person withdrew the connection: the link and the copy on a
-- registration go.
UPDATE hackathon_participant SET
  discord_user_id = NULL, discord_username = NULL, discord_linked_at = NULL,
  ramadan_role_opt_in = NULL, updated_at = $3
WHERE user_id = $1 AND discord_user_id = $2;

-- name: DeleteDiscordLinkOfAccount :exec
DELETE FROM discord_link WHERE user_id = $1 AND discord_user_id = $2;

-- name: StoreRotatedTokens :exec
UPDATE discord_link SET access_token_enc = $3, refresh_token_enc = $4, token_expires_at = $5
WHERE user_id = $1 AND discord_user_id = $2;

-- name: SetSyncResult :execrows
-- What the link now says Discord has, and when the sync was tried. Only if no
-- change marked the link pending since the sync read it (roles_epoch unmoved), so
-- such a mark stays and the link is synced again with what that change did.
UPDATE discord_link SET roles_sig = @roles_sig, sync_attempted_at = @sync_attempted_at
WHERE user_id = @user_id AND discord_user_id = @discord_user_id
  AND roles_epoch = @read_epoch;

-- name: SetSyncAttempted :exec
-- Only when a sync was tried, not what it found: roles_sig is left to whatever a
-- change marked since the sync read it.
UPDATE discord_link SET sync_attempted_at = $3
WHERE user_id = $1 AND discord_user_id = $2;

-- name: MarkDiscordRolesPending :exec
UPDATE discord_link SET roles_sig = NULL, roles_epoch = roles_epoch + 1 WHERE user_id = ANY(@user_ids::text[]);

-- name: MarkEditionRolesPending :many
-- Everyone linked who holds a role for one edition, or the volunteer staff tier
-- whose role follows whichever editions are live.
UPDATE discord_link SET roles_sig = NULL, roles_epoch = roles_epoch + 1
WHERE user_id IN (SELECT hp.user_id FROM hackathon_participant hp WHERE hp.hackathon_id = $1)
   OR user_id IN (SELECT j.user_id FROM judge j WHERE j.hackathon_id = $1)
   OR user_id IN (SELECT va.user_id FROM hackathon_volunteer_application va
                  WHERE va.hackathon_id = $1 AND va.status = 'approved')
   OR user_id IN (SELECT a.user_id FROM admin a WHERE a.role = 'volunteer' AND a.is_active)
RETURNING user_id;

-- name: MarkEditionVolunteersPending :many
-- Those approved to volunteer at one edition and the volunteer staff tier: the
-- roles that opening or closing registration moves.
UPDATE discord_link SET roles_sig = NULL, roles_epoch = roles_epoch + 1
WHERE user_id IN (SELECT va.user_id FROM hackathon_volunteer_application va
                  WHERE va.hackathon_id = $1 AND va.status = 'approved')
   OR user_id IN (SELECT a.user_id FROM admin a WHERE a.role = 'volunteer' AND a.is_active)
RETURNING user_id;

-- name: LinkedUsers :many
SELECT user_id FROM discord_link WHERE user_id = ANY(@user_ids::text[]) LIMIT $1;

-- name: ExpiredDiscordLinks :many
-- The links owed a sync: those marked pending that have a token (or any, with the
-- bot on, which needs no token of theirs), and volunteers
-- whose published `volunteer` is still 1 although their term ended or was
-- switched off. The one tried longest ago goes first.
SELECT l.user_id
FROM discord_link l
LEFT JOIN admin a ON a.user_id = l.user_id
WHERE (l.roles_sig IS NULL AND (@with_bot::boolean OR l.refresh_token_enc IS NOT NULL OR l.access_token_enc IS NOT NULL))
   -- With the bot a link set aside as unreachable is served too; the sync gives
   -- it a real signature, so it is taken once.
   OR (@with_bot::boolean AND l.roles_sig = 'unreachable')
   OR (a.role = 'volunteer' AND (a.expires_at <= @now OR NOT a.is_active) AND l.roles_sig LIKE '%v1')
ORDER BY l.sync_attempted_at ASC NULLS FIRST
LIMIT $1;
