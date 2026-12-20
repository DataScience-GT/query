-- +goose Up
-- The bot adds server roles during a sync, and a link already in sync is not
-- synced again until something changes. Mark every reachable link pending once,
-- so the daily job gives existing members their roles. It ships after the bot
-- went live, so the revision serving while it runs already has the bot. Data
-- only.
UPDATE discord_link SET roles_sig = NULL, roles_epoch = roles_epoch + 1
WHERE roles_sig IS NOT NULL AND roles_sig <> 'unreachable';

-- +goose Down
SELECT 1;
