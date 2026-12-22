-- +goose Up
-- When officers move a semester's start off the calendar's (Jan 1 for spring,
-- Jun 1 for fall). A semester with no row starts on the calendar's date, so an
-- empty table is the usual state and forgetting to add a row breaks nothing.
-- Expand-only: a new table, no backfill.
CREATE TABLE "semester" (
	"term" text PRIMARY KEY CONSTRAINT "semester_term_check" CHECK ("term" ~ '^[0-9]{4}-(spring|fall)$'),
	"starts_at" timestamp with time zone NOT NULL,
	"updated_by_id" text REFERENCES "user" ("id") ON DELETE SET NULL,
	"updated_at" timestamp with time zone DEFAULT now() NOT NULL
);

-- +goose Down
DROP TABLE "semester";
