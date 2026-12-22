-- +goose Up
-- When an application was withdrawn, which nothing recorded: the daily cleanup
-- keeps its resume a year from then. Rows already withdrawn are stamped now,
-- which is never before the withdrawal. Expand-only.
ALTER TABLE "initiative_application" ADD COLUMN "withdrawn_at" timestamp with time zone;
UPDATE initiative_application SET withdrawn_at = now() WHERE status = 'withdrawn';

-- +goose Down
ALTER TABLE "initiative_application" DROP COLUMN "withdrawn_at";
