-- name: AuthUserByID :one
SELECT id, name, email, "emailVerified", image FROM "user" WHERE id = $1;

-- name: AuthUserByEmail :one
-- Case-insensitive, served by user_email_lower_unique_idx. The oldest verified row
-- wins if duplicates already exist. $1 is compared against lower(email), so a
-- caller that wants a case-blind match lowers it first.
SELECT id, name, email, "emailVerified", image FROM "user"
WHERE lower(email) = lower(@email::text)
ORDER BY "emailVerified" ASC NULLS LAST
LIMIT 1;

-- name: AuthUserByAccount :one
SELECT u.id, u.name, u.email, u."emailVerified", u.image
FROM "user" u
JOIN account a ON a."userId" = u.id
WHERE a.provider = $1 AND a."providerAccountId" = $2;

-- name: AuthCreateUser :one
INSERT INTO "user" (id, name, email, "emailVerified", image)
VALUES (gen_random_uuid()::text, sqlc.narg('name'), @email, sqlc.narg('email_verified'), sqlc.narg('image'))
RETURNING id, name, email, "emailVerified", image;

-- name: AuthUpdateUser :one
-- A field left NULL is left as it was.
UPDATE "user" SET
  name = COALESCE(sqlc.narg('name'), name),
  email = COALESCE(sqlc.narg('email'), email),
  "emailVerified" = COALESCE(sqlc.narg('email_verified'), "emailVerified"),
  image = COALESCE(sqlc.narg('image'), image)
WHERE id = @id
RETURNING id, name, email, "emailVerified", image;

-- name: AuthLinkAccount :exec
INSERT INTO account ("userId", type, provider, "providerAccountId", refresh_token, access_token, expires_at, token_type, scope, id_token, session_state)
VALUES (@user_id, @type, @provider, @provider_account_id, sqlc.narg('refresh_token'), sqlc.narg('access_token'), sqlc.narg('expires_at'),
  sqlc.narg('token_type'), sqlc.narg('scope'), sqlc.narg('id_token'), sqlc.narg('session_state'));

-- name: AuthUnlinkAccount :exec
DELETE FROM account WHERE provider = $1 AND "providerAccountId" = $2;

-- name: AuthHasAccountFor :one
SELECT EXISTS (SELECT 1 FROM account WHERE "userId" = $1 AND provider = $2);

-- name: AuthCreateSession :exec
INSERT INTO session ("sessionToken", "userId", expires) VALUES ($1, $2, $3);

-- name: AuthCreateSessionNew :one
-- A session with a token of the database's own making, for the code route.
INSERT INTO session ("sessionToken", "userId", expires) VALUES (gen_random_uuid()::text, $1, $2)
RETURNING "sessionToken";

-- name: AuthSessionByToken :one
SELECT "sessionToken", "userId", expires FROM session WHERE "sessionToken" = $1;

-- name: AuthUpdateSession :one
UPDATE session SET expires = COALESCE(sqlc.narg('expires'), expires)
WHERE "sessionToken" = @session_token
RETURNING "sessionToken", "userId", expires;

-- name: AuthDeleteSession :exec
DELETE FROM session WHERE "sessionToken" = $1;

-- name: AuthCreateToken :exec
INSERT INTO "verificationToken" (identifier, token, expires) VALUES ($1, $2, $3);

-- name: AuthUseToken :one
DELETE FROM "verificationToken" WHERE identifier = $1 AND token = $2
RETURNING identifier, token, expires;

-- name: AuthLockIdentifier :exec
-- Serialises concurrent requests for one address across instances.
SELECT pg_advisory_xact_lock(hashtext(@identifier::text));

-- name: AuthIsLockedOut :one
SELECT EXISTS (SELECT 1 FROM auth_code_throttle WHERE identifier = $1 AND locked_until > now());

-- name: AuthRecentCode :one
-- A code issued inside the last minute: its expiry is ten minutes out.
SELECT EXISTS (
  SELECT 1 FROM "verificationToken"
  WHERE identifier = $1 AND token LIKE 'custom:%' AND expires > $2
);

-- name: AuthHasUserEmail :one
-- Whether an address already has an account. Case-blind, like the sign-in that finds one.
SELECT EXISTS (SELECT 1 FROM "user" WHERE lower(email) = $1);

-- name: AuthTakeCodeSlot :execrows
-- One atomic statement, so concurrent instances cannot both slip under the cap.
-- Zero rows means the cap is spent. The window is an hour, or the UTC day.
INSERT INTO auth_code_throttle AS t (identifier, issue_window_start, codes_issued)
VALUES (@key::text, now(), 1)
ON CONFLICT (identifier) DO UPDATE SET
  issue_window_start = CASE
    WHEN (CASE WHEN @utc_day::bool
      THEN (t.issue_window_start AT TIME ZONE 'UTC')::date < (now() AT TIME ZONE 'UTC')::date
      ELSE t.issue_window_start < now() - interval '1 hour' END)
    THEN now() ELSE t.issue_window_start END,
  codes_issued = CASE
    WHEN (CASE WHEN @utc_day::bool
      THEN (t.issue_window_start AT TIME ZONE 'UTC')::date < (now() AT TIME ZONE 'UTC')::date
      ELSE t.issue_window_start < now() - interval '1 hour' END)
    THEN 1 ELSE t.codes_issued + 1 END
WHERE (CASE WHEN @utc_day::bool
      THEN (t.issue_window_start AT TIME ZONE 'UTC')::date < (now() AT TIME ZONE 'UTC')::date
      ELSE t.issue_window_start < now() - interval '1 hour' END)
  OR t.codes_issued < @max::int;

-- name: AuthMarkMailLimited :exec
-- A reserved row, locked while the mail account is refusing sends. A shorter
-- pause never cuts a longer one short.
INSERT INTO auth_code_throttle (identifier, locked_until)
VALUES (sqlc.arg(key)::text, now() + sqlc.arg(seconds)::int * interval '1 second')
ON CONFLICT (identifier) DO UPDATE SET
  locked_until = greatest(auth_code_throttle.locked_until, excluded.locked_until);

-- name: AuthEmailPaused :one
-- The mail limit is running, or the codes of the UTC day are spent, by the same
-- window as AuthTakeCodeSlot. Reads only: no slot is taken.
SELECT EXISTS (
  SELECT 1 FROM auth_code_throttle t
  WHERE (t.identifier = sqlc.arg(limited_key)::text AND t.locked_until > now())
    OR (t.identifier = sqlc.arg(daily_key)::text AND t.codes_issued >= sqlc.arg(daily_max)::int
      AND (t.issue_window_start AT TIME ZONE 'UTC')::date >= (now() AT TIME ZONE 'UTC')::date)
);

-- name: AuthDropCodes :exec
DELETE FROM "verificationToken" WHERE identifier = $1 AND token LIKE 'custom:%';

-- name: AuthDropToken :exec
DELETE FROM "verificationToken" WHERE identifier = $1 AND token = $2;

-- name: AuthLiveCode :one
-- The newest code for the address, locked: concurrent guesses queue behind it and
-- each sees the attempts the one before left.
SELECT token, attempts, expires FROM "verificationToken"
WHERE identifier = $1 AND token LIKE 'custom:%'
ORDER BY expires DESC
LIMIT 1
FOR UPDATE;

-- name: AuthBumpAttempts :exec
UPDATE "verificationToken" SET attempts = attempts + 1 WHERE identifier = $1 AND token = $2;

-- name: AuthRecordFailure :exec
-- Charges one wrong guess. Failures count within 24 hours and start again after a lock.
INSERT INTO auth_code_throttle AS t (identifier, failure_window_start, failures)
VALUES ($1, now(), 1)
ON CONFLICT (identifier) DO UPDATE SET
  failure_window_start = CASE
    WHEN t.failure_window_start < now() - interval '24 hours' THEN now()
    ELSE t.failure_window_start END,
  failures = CASE
    WHEN t.failure_window_start < now() - interval '24 hours' THEN 1
    ELSE t.failures + 1 END;

-- name: AuthLockIfFailed :exec
-- A row that reached 20 failures is locked for 15 minutes, and each lock after
-- it lasts twice as long, up to 24 hours.
UPDATE auth_code_throttle SET
  locked_until = now() + least(interval '1 minute' * 15 * power(2, lockouts), interval '1 hour' * 24),
  lockouts = least(lockouts + 1, 16),
  failures = 0,
  failure_window_start = now()
WHERE identifier = $1 AND failures >= 20;

-- name: AuthClearFailures :exec
UPDATE auth_code_throttle SET failures = 0, lockouts = 0, locked_until = NULL WHERE identifier = $1;

-- name: AuthMarkVerified :exec
UPDATE "user" SET "emailVerified" = now() WHERE id = $1;

-- name: AuthCreateVerifiedUser :one
INSERT INTO "user" (id, email, "emailVerified") VALUES (gen_random_uuid()::text, $1, now())
RETURNING id, name, email, "emailVerified", image;
