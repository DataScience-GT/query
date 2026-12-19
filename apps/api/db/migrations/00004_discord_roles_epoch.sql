-- +goose Up
-- Counts the marks that say a link owes a sync. Every mark sets roles_sig to NULL
-- and adds one here; a sync writes its result only if the count is still what it
-- read, so a mark made while it ran is never overwritten, even one on a link that
-- was already pending (NULL then NULL looks unchanged). Expand-only: a column with
-- a constant default, which needs no rewrite and which the running code ignores.
ALTER TABLE "discord_link" ADD COLUMN "roles_epoch" bigint DEFAULT 0 NOT NULL;

-- +goose Down
ALTER TABLE "discord_link" DROP COLUMN "roles_epoch";
