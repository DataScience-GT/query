-- +goose Up
-- When a judge or a hacker was last approved, and the reminders sent since to
-- accept the spot. Judges already approved count from now rather than from when
-- their row was made. A judge approved by the old code after this has no time,
-- and counts from the row. Expand-only.
ALTER TABLE "judge"
  ADD COLUMN "approved_at" timestamp with time zone,
  ADD COLUMN "spot_reminded_at" timestamp with time zone,
  ADD COLUMN "spot_reminder_count" integer DEFAULT 0 NOT NULL;
UPDATE "judge" SET "approved_at" = now() WHERE "is_active";
ALTER TABLE "hackathon_participant"
  ADD COLUMN "approved_at" timestamp with time zone,
  ADD COLUMN "spot_reminded_at" timestamp with time zone,
  ADD COLUMN "spot_reminder_count" integer DEFAULT 0 NOT NULL;

-- +goose Down
ALTER TABLE "judge"
  DROP COLUMN "approved_at",
  DROP COLUMN "spot_reminded_at",
  DROP COLUMN "spot_reminder_count";
ALTER TABLE "hackathon_participant"
  DROP COLUMN "approved_at",
  DROP COLUMN "spot_reminded_at",
  DROP COLUMN "spot_reminder_count";
