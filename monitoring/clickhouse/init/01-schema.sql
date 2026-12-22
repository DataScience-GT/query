-- Analytics store for membership history.
--
-- Why this exists at all: the application database is a 0.5 GB Neon instance
-- and is sized for operating the club, not for keeping years of history to run
-- aggregate queries over. This holds the copy you can query freely without
-- putting load on, or bytes into, the database the site runs on.
--
-- Nothing writes here from the request path. `go run ./cmd/queryctl
-- export-clickhouse` (in `apps/api`) copies rows across; see monitoring/README.md.

CREATE DATABASE IF NOT EXISTS dsgt;

-- One row per membership term, from membership_history.
--
-- ReplacingMergeTree keyed on the row id, so re-running the export is
-- idempotent: a row that already exists is replaced rather than duplicated.
CREATE TABLE IF NOT EXISTS dsgt.membership_events
(
    id          String,
    member_id   String,
    action      LowCardinality(String),
    start_date  DateTime64(3),
    end_date    DateTime64(3),
    created_at  DateTime64(3),
    -- Derived, not stored upstream: the length of the term.
    term_days   Int32
)
ENGINE = ReplacingMergeTree(created_at)
PARTITION BY toYYYYMM(created_at)
ORDER BY (created_at, id);
