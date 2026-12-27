-- +goose Up
-- The Fall 2026 kickoff was imported with a date and no time, so it showed as
-- the evening before, with an import note as its description. A date, place or
-- description an admin has already changed is kept.
UPDATE "event"
SET "event_date" = '2026-08-26 18:30:00-04',
    "location" = COALESCE(NULLIF("location", ''), 'Howey L4'),
    "description" = NULLIF("description", 'Attendance imported from the sign-in sheet.'),
    "updated_at" = now()
WHERE "title" = 'DSGT Fall 2026 Kickoff'
  AND "event_date" >= '2026-08-26 00:00:00+00'
  AND "event_date" < '2026-08-26 00:01:00+00';

-- +goose Down
-- The earlier date was wrong, so there is nothing to put back.
SELECT 1;
