-- +goose Up
-- The bot adds server roles during a sync, and a link already in sync is not
-- synced again until something changes. Mark every link pending once, so the
-- daily job gives existing members their roles; with the bot on it takes links
-- without a usable token too ('unreachable'), whose roles need no user token;
-- such a link then keeps a real signature, so an ending volunteer term is found.
-- It ships after the bot went live, so the revision serving while it runs
-- already has the bot. Data only. shortcut: one UPDATE under the runner's 3 s
-- lock_timeout; a sync holding a row past that fails the migrate step, and the
-- deploy is re-run.
UPDATE discord_link SET roles_sig = NULL, roles_epoch = roles_epoch + 1
WHERE roles_sig IS NOT NULL;

-- +goose Down
SELECT 1;
