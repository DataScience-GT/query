-- +goose NO TRANSACTION
-- What the daily cleanup (internal/cleanup) needs of initiative_application.
--
-- withdrawn_at is when an application was withdrawn, which nothing recorded:
-- withdrawing clears decided_at. A resume is kept a year from it. Rows withdrawn
-- before this are stamped now, the earliest date known not to be before the
-- withdrawal. Expand-only: the running code ignores the column.
--
-- The index holds only the rows that still carry a resume, so the daily rule
-- stays small however many applications the table keeps. CONCURRENTLY, and so
-- NO TRANSACTION and the raised lock_timeout: see 00002_indexes.sql, which also
-- says what to do about an invalid index.

-- +goose Up
ALTER TABLE "initiative_application" ADD COLUMN IF NOT EXISTS "withdrawn_at" timestamp with time zone;
UPDATE initiative_application SET withdrawn_at = now() WHERE status = 'withdrawn' AND withdrawn_at IS NULL;

SET lock_timeout = '2min';

CREATE INDEX CONCURRENTLY IF NOT EXISTS initiative_application_resume_idx
  ON initiative_application (initiative_id) WHERE resume_data IS NOT NULL;

SET lock_timeout = '3s';

-- +goose Down
SET lock_timeout = '2min';

DROP INDEX CONCURRENTLY IF EXISTS initiative_application_resume_idx;

SET lock_timeout = '3s';

ALTER TABLE "initiative_application" DROP COLUMN IF EXISTS "withdrawn_at";
