-- +goose NO TRANSACTION
-- Indexes the baseline lacks, and three it carries that nothing needs.
--
-- Every statement is CONCURRENTLY, so no query on these tables waits for a build,
-- and that is why this file is NO TRANSACTION: CREATE/DROP INDEX CONCURRENTLY
-- cannot run inside one. Each statement is its own commit, and every one is
-- IF [NOT] EXISTS, so a run that stopped halfway is finished by running it again.
--
-- A build that is cancelled or fails leaves an INVALID index, which IF NOT EXISTS
-- then skips. Find it and drop it, then run `queryctl migrate up` again:
--   SELECT indexrelid::regclass FROM pg_index WHERE NOT indisvalid;
--   DROP INDEX CONCURRENTLY IF EXISTS <name>;
--
-- migrate.Open sets lock_timeout to 3s so DDL on a busy table gives up rather than
-- queue. A concurrent build is the opposite case: it waits for every transaction
-- older than itself (twice), and a 3s limit cancels it whenever one is open, such
-- as a judge's request or a long report. Waiting costs nothing, as the build holds
-- no lock that blocks reads or writes, so the limit is raised for this file and put
-- back at the end (the 3s is lockTimeout in internal/migrate/migrate.go).
-- statement_timeout stays at 10min, far more than these tables (thousands of rows)
-- need.

-- +goose Up
SET lock_timeout = '2min';

-- ScheduleAppointmentsDelete (a rebalance, during the live event) deletes a whole
-- schedule's appointments, and each one fires the SET NULL foreign key from
-- judging_evaluation. With no index on the column, every fired trigger scanned the
-- child table: 1050 appointments over 1.4k evaluations spent ~0.47s in triggers,
-- against 3ms for the delete itself, and the cost grows with appointments x
-- evaluations. The same column is what JudgingResultsAppointmentEvaluations
-- filters on. Partial: the rows a delete has nulled, or that never had an
-- appointment, need no entry. judging_evaluation_draft has the same key but holds
-- only the evaluations in progress, a page or two, and Postgres scans that
-- whatever index it is given, so it gets none.
CREATE INDEX CONCURRENTLY IF NOT EXISTS judging_evaluation_appointment_idx
  ON judging_evaluation (appointment_id) WHERE appointment_id IS NOT NULL;

-- HackerOffers matches a signed-in hacker to Devpost team members by
-- lower(m.email) = lower($email) within one edition. The baseline index is on the
-- raw email, which that predicate cannot use and no query reads raw, so this
-- replaces it: the same hackathon_id prefix for JudgingTeamAddresses and
-- HackerClaimRows, and the lowered email for the lookup.
CREATE INDEX CONCURRENTLY IF NOT EXISTS judging_entry_member_hackathon_lower_email_idx
  ON judging_entry_member (hackathon_id, lower(email));
DROP INDEX CONCURRENTLY IF EXISTS judging_entry_member_email_idx;

-- Strict prefixes of a unique index on the same table, so they only cost writes:
-- judging_project_table_unique (hackathon_id, table_number) and
-- judging_challenge_label_idx (hackathon_id, label, is_group) serve every
-- hackathon_id lookup these two did.
DROP INDEX CONCURRENTLY IF EXISTS judging_project_hackathon_id_idx;
DROP INDEX CONCURRENTLY IF EXISTS judging_challenge_hackathon_idx;

SET lock_timeout = '3s';

-- +goose Down
SET lock_timeout = '2min';

CREATE INDEX CONCURRENTLY IF NOT EXISTS judging_challenge_hackathon_idx ON judging_challenge (hackathon_id);
CREATE INDEX CONCURRENTLY IF NOT EXISTS judging_project_hackathon_id_idx ON judging_project (hackathon_id);
CREATE INDEX CONCURRENTLY IF NOT EXISTS judging_entry_member_email_idx ON judging_entry_member (hackathon_id, email);
DROP INDEX CONCURRENTLY IF EXISTS judging_entry_member_hackathon_lower_email_idx;
DROP INDEX CONCURRENTLY IF EXISTS judging_evaluation_appointment_idx;

SET lock_timeout = '3s';
