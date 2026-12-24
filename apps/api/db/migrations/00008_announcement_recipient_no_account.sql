-- +goose Up
-- An organizer can mail an address that has no account. Expand-only.
ALTER TABLE "hackathon_announcement_recipient" ALTER COLUMN "user_id" DROP NOT NULL;

-- +goose Down
-- The rows without an account cannot be kept under NOT NULL.
DELETE FROM "hackathon_announcement_recipient" WHERE "user_id" IS NULL;
ALTER TABLE "hackathon_announcement_recipient" ALTER COLUMN "user_id" SET NOT NULL;
