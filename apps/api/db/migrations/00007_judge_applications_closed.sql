-- +goose Up
-- Organizers close judge applications for an edition once it has enough judges.
-- Digital Bloom has. Expand-only.
ALTER TABLE "hackathon" ADD COLUMN "judge_applications_closed" boolean DEFAULT false NOT NULL;
UPDATE hackathon SET judge_applications_closed = true WHERE name = 'Hacklytics: Digital Bloom';

-- +goose Down
ALTER TABLE "hackathon" DROP COLUMN "judge_applications_closed";
