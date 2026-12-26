-- +goose Up
-- The date, in Atlanta, from which a judge's approval takes effect. NULL for none.
-- Expand-only.
ALTER TABLE "judge" ADD COLUMN "approve_on" date;

-- +goose Down
ALTER TABLE "judge" DROP COLUMN "approve_on";
