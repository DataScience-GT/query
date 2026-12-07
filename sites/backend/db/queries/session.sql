-- name: SessionUser :one
-- Auth.js owns the session rows. A missing or expired token is no row.
SELECT u.id, u.email, u.name
FROM session s
JOIN "user" u ON u.id = s."userId"
WHERE s."sessionToken" = $1 AND s.expires > now();

-- name: ActiveAdmin :one
-- The caller's admin row. Expiry is judged by the caller of this query, so a
-- row held in a cache is judged at the moment it is read.
SELECT * FROM admin WHERE user_id = $1 AND is_active;

-- name: IsProjectLeader :one
SELECT EXISTS (SELECT 1 FROM project_leader WHERE user_id = $1 AND is_active);

-- name: IsHackathonBanned :one
-- Bans are stored trimmed and lowercased; $1 is already.
SELECT EXISTS (SELECT 1 FROM hackathon_ban WHERE email = $1);

-- name: UserMe :one
SELECT u.id, u.email, u.name, u.image, p.bio, p.website, p.location, p.gt_email
FROM "user" u
LEFT JOIN user_profile p ON p.user_id = u.id
WHERE u.id = $1;
