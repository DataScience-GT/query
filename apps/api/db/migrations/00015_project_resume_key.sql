-- +goose Up
-- A project application's resume now lives in the resume bucket, and the row
-- keeps its key. resume_data stays for older rows and for servers still running
-- the old code during a deploy; a later release drops it. Expand-only.
ALTER TABLE "initiative_application" ADD COLUMN "resume_key" text;

-- +goose Down
ALTER TABLE "initiative_application" DROP COLUMN "resume_key";
