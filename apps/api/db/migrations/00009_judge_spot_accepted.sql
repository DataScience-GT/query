-- +goose Up
-- When an approved judge accepted their spot; NULL until they do. Expand-only.
ALTER TABLE "judge" ADD COLUMN "spot_accepted_at" timestamp with time zone;

-- +goose Down
ALTER TABLE "judge" DROP COLUMN "spot_accepted_at";
