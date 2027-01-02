-- +goose NO TRANSACTION
-- Eleven indexes no API query uses, so they only cost writes. On a throwaway
-- database with Hacklytics-sized made-up data, no query's plan changed without
-- them.
--
-- CONCURRENTLY, so no query on these tables waits, and that needs NO TRANSACTION.
-- Every drop is IF EXISTS, so a run that stopped halfway is finished by running
-- it again. lock_timeout is raised as in 00002.

-- +goose Up
SET lock_timeout = '2min';

-- Name search matches anywhere in the name, which a plain index can't serve.
DROP INDEX CONCURRENTLY IF EXISTS user_name_idx;

-- These tables are tiny, so reading one whole is quicker.
DROP INDEX CONCURRENTLY IF EXISTS hackathon_status_idx;
DROP INDEX CONCURRENTLY IF EXISTS club_project_published_idx;
DROP INDEX CONCURRENTLY IF EXISTS subteam_archived_idx;
DROP INDEX CONCURRENTLY IF EXISTS initiative_status_idx;

-- No query looks rows up by these. session."userId" is a foreign key to "user",
-- but nothing deletes users, so there is no cascade to speed up.
DROP INDEX CONCURRENTLY IF EXISTS audit_user_id_idx;
DROP INDEX CONCURRENTLY IF EXISTS session_user_id_idx;
DROP INDEX CONCURRENTLY IF EXISTS judging_project_table_idx;

-- A yes/no column and a type with a couple of values narrow too little to help.
DROP INDEX CONCURRENTLY IF EXISTS member_active_type_idx;

-- Another index on each of these tables already starts with the same column.
DROP INDEX CONCURRENTLY IF EXISTS hackathon_volunteer_application_hackathon_mode_idx;
DROP INDEX CONCURRENTLY IF EXISTS bootcamp_workshop_term_published_idx;

SET lock_timeout = '3s';

-- +goose Down
SET lock_timeout = '2min';

CREATE INDEX CONCURRENTLY IF NOT EXISTS bootcamp_workshop_term_published_idx ON bootcamp_workshop (term, is_published);
CREATE INDEX CONCURRENTLY IF NOT EXISTS hackathon_volunteer_application_hackathon_mode_idx ON hackathon_volunteer_application (hackathon_id, mode);
CREATE INDEX CONCURRENTLY IF NOT EXISTS member_active_type_idx ON member (is_active, member_type);
CREATE INDEX CONCURRENTLY IF NOT EXISTS judging_project_table_idx ON judging_project (table_number);
CREATE INDEX CONCURRENTLY IF NOT EXISTS session_user_id_idx ON session ("userId");
CREATE INDEX CONCURRENTLY IF NOT EXISTS audit_user_id_idx ON audit_logs (user_id);
CREATE INDEX CONCURRENTLY IF NOT EXISTS initiative_status_idx ON initiative (status);
CREATE INDEX CONCURRENTLY IF NOT EXISTS subteam_archived_idx ON subteam (archived_at);
CREATE INDEX CONCURRENTLY IF NOT EXISTS club_project_published_idx ON club_project (is_published);
CREATE INDEX CONCURRENTLY IF NOT EXISTS hackathon_status_idx ON hackathon (status);
CREATE INDEX CONCURRENTLY IF NOT EXISTS user_name_idx ON "user" (name);

SET lock_timeout = '3s';
