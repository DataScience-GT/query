-- +goose Up
-- The bot adds server roles during a sync, and a link already in sync is not
-- synced again until something changes. Mark every reachable link pending once,
-- so the daily job gives existing members their roles. Data only; the old code
-- treats a pending link the same way.
UPDATE discord_link SET roles_sig = NULL, roles_epoch = roles_epoch + 1
WHERE roles_sig IS NOT NULL AND roles_sig <> 'unreachable';

-- +goose Down
SELECT 1;
