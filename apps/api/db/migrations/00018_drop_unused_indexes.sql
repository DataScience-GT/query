-- +goose NO TRANSACTION
-- Three indexes no query can use, so they only cost writes.
--
-- They are not in 00017, so that nothing holds a lock on these tables while
-- waiting for "user". CONCURRENTLY, so no query on them waits either, and that
-- needs NO TRANSACTION. Every drop is IF EXISTS, so a run that stopped halfway is
-- finished by running it again. lock_timeout is raised as in 00002.

-- +goose Up
SET lock_timeout = '2min';

-- The only filter on severity is <> 'critical', which an index cannot serve.
DROP INDEX CONCURRENTLY IF EXISTS audit_severity_idx;
-- No query filters or sorts hackathon_event by type.
DROP INDEX CONCURRENTLY IF EXISTS event_type_idx;
-- No query filters or sorts club_project by status.
DROP INDEX CONCURRENTLY IF EXISTS club_project_status_idx;

SET lock_timeout = '3s';

-- +goose Down
SET lock_timeout = '2min';

CREATE INDEX CONCURRENTLY IF NOT EXISTS club_project_status_idx ON club_project (status);
CREATE INDEX CONCURRENTLY IF NOT EXISTS event_type_idx ON hackathon_event (type);
CREATE INDEX CONCURRENTLY IF NOT EXISTS audit_severity_idx ON audit_logs (severity);

SET lock_timeout = '3s';
