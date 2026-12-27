-- +goose Up
-- The Fall 2026 kickoff was imported with a date and no time, so it showed as
-- the evening before, with an import note as its description. It matches only
-- while the row still holds the imported date.
UPDATE "event"
SET "event_date" = '2026-08-26 18:30:00-04',
    "location" = 'Howey L4',
    "description" = NULL,
    "updated_at" = now()
WHERE "title" = 'DSGT Fall 2026 Kickoff'
  AND "event_date" >= '2026-08-26 00:00:00+00'
  AND "event_date" < '2026-08-26 00:01:00+00';

-- +goose Down
-- The earlier date was wrong, so there is nothing to put back.
SELECT 1;
