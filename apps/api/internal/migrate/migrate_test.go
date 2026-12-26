// ports: packages/db/scripts/check-drift.mts (the drift check, now a full comparison of the schema)
package migrate_test

import (
	"database/sql"
	"errors"
	"io/fs"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/pressly/goose/v3"

	"github.com/DataScience-GT/query/apps/api/db/migrations"
	"github.com/DataScience-GT/query/apps/api/internal/migrate"
	"github.com/DataScience-GT/query/apps/api/internal/testdb"
)

// Every case that runs the baseline runs one after the other: it takes a lock
// for each of the 74 tables and their indexes, and Postgres has a fixed number
// of them (max_locks_per_transaction times max_connections), which a dozen
// baselines at once exhaust.

// open is a migration handle on the database at dbURL.
func open(t *testing.T, dbURL string) *sql.DB {
	t.Helper()
	conn, err := migrate.Open(dbURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func count(t *testing.T, conn *sql.DB, query string, args ...any) int {
	t.Helper()
	var n int
	if err := conn.QueryRowContext(t.Context(), query, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}

// publicTables is the tables the baseline makes: every public table but the ledger.
func publicTables(t *testing.T, conn *sql.DB) int {
	t.Helper()
	return count(t, conn, `SELECT count(*) FROM pg_tables WHERE schemaname = 'public' AND tablename <> 'goose_db_version'`)
}

// ledger is the versions the goose table records as applied, in the order they were.
func ledger(t *testing.T, conn *sql.DB) []int {
	t.Helper()
	q := "SELECT version_id FROM " + migrate.Ledger + " WHERE is_applied ORDER BY id" //nolint:gosec // G202: Ledger is a constant.
	rows, err := conn.QueryContext(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []int
	for rows.Next() {
		var v int
		if err := rows.Scan(&v); err != nil {
			t.Fatal(err)
		}
		out = append(out, v)
	}
	return out
}

// files is every embedded migration, oldest first. Up, Status and the ledger are
// held to this list and not to a count, so a new migration file changes no test.
func files(t *testing.T) []string {
	t.Helper()
	names, err := fs.Glob(migrations.FS, "*.sql")
	if err != nil || len(names) == 0 || names[0] != "00001_baseline.sql" {
		t.Fatalf("embedded migrations = %v, %v, want the baseline first", names, err)
	}
	return names
}

// wantLedger is what the goose table records once names are applied: its version 0
// row, then each migration's number (00002_indexes.sql is 2).
func wantLedger(t *testing.T, names []string) []int {
	t.Helper()
	out := []int{0}
	for _, name := range names {
		number, _, _ := strings.Cut(name, "_")
		v, err := strconv.Atoi(number)
		if err != nil {
			t.Fatalf("migration %s does not start with its number: %v", name, err)
		}
		out = append(out, v)
	}
	return out
}

// assertApplied is that Up applied exactly names, in order.
func assertApplied(t *testing.T, results []*goose.MigrationResult, names []string) {
	t.Helper()
	var got []string
	for _, r := range results {
		got = append(got, r.Source.Path)
	}
	if !slices.Equal(got, names) {
		t.Fatalf("Up applied %v, want %v", got, names)
	}
}

func hasLedger(t *testing.T, conn *sql.DB) bool {
	t.Helper()
	return count(t, conn, "SELECT count(*) FROM pg_tables WHERE schemaname = 'public' AND tablename = 'goose_db_version'") == 1
}

func TestUpBuildsTheSchemaAndRecordsTheBaseline(t *testing.T) {
	conn := open(t, testdb.Empty(t))
	results, err := migrate.Up(t.Context(), conn)
	if err != nil {
		t.Fatal(err)
	}
	assertApplied(t, results, files(t))
	if n := publicTables(t, conn); n != 74 {
		t.Errorf("%d public tables, want 74", n)
	}
	if got, want := ledger(t, conn), wantLedger(t, files(t)); !slices.Equal(got, want) {
		t.Errorf("ledger = %v, want %v", got, want)
	}
	assertIndexesMigrated(t, conn)
}

// 00010 counts the semesters of the cards already on the site as opened, so none
// of those cards drops off it. Spring 2027 and later are left for an admin.
func TestUpOpensTheSemestersOfTheCardsOnTheSite(t *testing.T) {
	conn := open(t, testdb.Empty(t))
	p, err := goose.NewProvider(goose.DialectPostgres, conn, migrations.FS, goose.WithTableName(migrate.Ledger))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(t.Context(), 9); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(t.Context(), `INSERT INTO club_project (slug, name, summary, tech, term) VALUES
		('a', 'a', 's', '{}', 'Fall 2025'), ('b', 'b', 's', '{}', 'Fall 2025'), ('c', 'c', 's', '{}', 'Spring 2026'),
		('d', 'd', 's', '{}', 'Spring 2027'), ('e', 'e', 's', '{}', 'Ongoing'), ('f', 'f', 's', '{}', NULL),
		('g', 'g', 's', '{}', 'Fall 2027')`); err != nil {
		t.Fatal(err)
	}
	if _, err := migrate.Up(t.Context(), conn); err != nil {
		t.Fatal(err)
	}
	var got string
	err = conn.QueryRowContext(t.Context(), `SELECT string_agg(term, ',' ORDER BY term) FROM club_project_opening`).Scan(&got)
	if err != nil || got != "2025-fall,2026-fall,2026-spring" {
		t.Errorf("opened %q, %v", got, err)
	}
}

// assertIndexesMigrated is what 00002_indexes.sql leaves: its new indexes valid (a
// concurrent build that failed leaves an invalid one) and the ones it replaced gone.
func assertIndexesMigrated(t *testing.T, conn *sql.DB) {
	t.Helper()
	for _, name := range []string{"judging_evaluation_appointment_idx", "judging_entry_member_hackathon_lower_email_idx"} {
		if n := count(t, conn, `SELECT count(*) FROM pg_index WHERE indexrelid = to_regclass($1) AND indisvalid`, name); n != 1 {
			t.Errorf("index %s is missing or invalid", name)
		}
	}
	for _, name := range []string{"judging_entry_member_email_idx", "judging_project_hackathon_id_idx", "judging_challenge_hackathon_idx"} {
		if n := count(t, conn, `SELECT count(*) FROM pg_indexes WHERE indexname = $1`, name); n != 0 {
			t.Errorf("index %s is still there", name)
		}
	}
}

func TestUpTwiceIsANoOp(t *testing.T) {
	conn := open(t, testdb.Empty(t))
	if _, err := migrate.Up(t.Context(), conn); err != nil {
		t.Fatal(err)
	}
	results, err := migrate.Up(t.Context(), conn)
	if err != nil || len(results) != 0 {
		t.Fatalf("the second Up = %v, %v, want nothing applied", results, err)
	}
	if got, want := ledger(t, conn), wantLedger(t, files(t)); !slices.Equal(got, want) {
		t.Errorf("ledger = %v after two runs, want %v", got, want)
	}
}

func TestStatusSaysWhatIsPending(t *testing.T) {
	conn := open(t, testdb.Empty(t))
	statuses, err := migrate.Status(t.Context(), conn)
	assertStatuses(t, statuses, err, goose.StatePending)
	if _, err := migrate.Up(t.Context(), conn); err != nil {
		t.Fatal(err)
	}
	statuses, err = migrate.Status(t.Context(), conn)
	assertStatuses(t, statuses, err, goose.StateApplied)
}

// assertStatuses is that Status lists every embedded migration, in order, each in state.
func assertStatuses(t *testing.T, statuses []*goose.MigrationStatus, err error, state goose.State) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, s := range statuses {
		if s.State != state {
			t.Errorf("%s is %s, want %s", s.Source.Path, s.State, state)
		}
		paths = append(paths, s.Source.Path)
	}
	if want := files(t); !slices.Equal(paths, want) {
		t.Fatalf("Status lists %v, want %v", paths, want)
	}
}

func TestUpRefusesADatabaseDrizzleBuilt(t *testing.T) {
	conn := open(t, testdb.Drizzle(t))
	if _, err := migrate.Up(t.Context(), conn); !errors.Is(err, migrate.ErrUnadopted) {
		t.Fatalf("Up on a Drizzle database = %v, want ErrUnadopted", err)
	}
	if _, err := migrate.Status(t.Context(), conn); !errors.Is(err, migrate.ErrUnadopted) {
		t.Fatalf("Status on a Drizzle database = %v, want ErrUnadopted", err)
	}
	if hasLedger(t, conn) {
		t.Error("a refused Up left a ledger behind")
	}
}

func TestAdoptRecordsTheBaselineOnAnIdenticalDatabase(t *testing.T) {
	dbURL := testdb.Drizzle(t)
	conn := open(t, dbURL)
	adopted, err := migrate.Adopt(t.Context(), conn, dbURL)
	if err != nil || !adopted {
		t.Fatalf("Adopt = %v, %v, want it adopted", adopted, err)
	}
	if got := ledger(t, conn); !slices.Equal(got, []int{0, 1}) {
		t.Errorf("ledger = %v, want [0 1]", got)
	}
	// The tables are the ones Drizzle made (the baseline's 72): the baseline did not
	// run again, and later migrations wait for Up.
	if n := publicTables(t, conn); n != 72 {
		t.Errorf("%d public tables, want 72", n)
	}
	// Only the baseline is recorded: every later migration is Up's, and runs on the
	// database Drizzle built, which is the production path.
	results, err := migrate.Up(t.Context(), conn)
	if err != nil {
		t.Fatal(err)
	}
	assertApplied(t, results, files(t)[1:])
	assertIndexesMigrated(t, conn)
	if adopted, err := migrate.Adopt(t.Context(), conn, dbURL); err != nil || adopted {
		t.Errorf("a second Adopt = %v, %v, want it to change nothing", adopted, err)
	}
	if got, want := ledger(t, conn), wantLedger(t, files(t)); !slices.Equal(got, want) {
		t.Errorf("ledger = %v after a second Adopt, want %v", got, want)
	}
}

// Adopt compares the whole shape, so each kind of change to a column, key, index
// or enum is a refusal that names it.
func TestAdoptRefusesAChangedSchema(t *testing.T) {
	for name, tc := range map[string]struct{ change, names string }{
		"an added column":      {`ALTER TABLE event ADD COLUMN x int`, "event.x"},
		"a dropped column":     {`ALTER TABLE event DROP COLUMN title`, "event.title"},
		"a changed type":       {`ALTER TABLE event ALTER COLUMN title TYPE varchar(40)`, "event.title"},
		"a changed default":    {`ALTER TABLE hackathon_participant ALTER COLUMN registration_status SET DEFAULT 'accepted'`, "hackathon_participant.registration_status"},
		"a changed null":       {`ALTER TABLE event ALTER COLUMN description SET NOT NULL`, "event.description"},
		"an added table":       {`CREATE TABLE extra (id text PRIMARY KEY)`, "extra"},
		"a dropped table":      {`DROP TABLE auth_code_throttle`, "auth_code_throttle"},
		"a dropped index":      {`DROP INDEX user_name_idx`, "user_name_idx"},
		"an added constraint":  {`ALTER TABLE event ADD CONSTRAINT event_title_len CHECK (length(title) < 100)`, "event_title_len"},
		"an added enum label":  {`ALTER TYPE security_severity ADD VALUE 'fatal'`, "security_severity"},
		"a dropped constraint": {`ALTER TABLE account DROP CONSTRAINT "account_provider_providerAccountId_pk"`, "account_provider_providerAccountId_pk"},
		"a renamed constraint": {`ALTER TABLE member RENAME CONSTRAINT member_pass_code_unique TO member_pass_code_key`, "member_pass_code_key"},
	} {
		t.Run(name, func(t *testing.T) {
			dbURL := testdb.Drizzle(t)
			conn := open(t, dbURL)
			if _, err := conn.ExecContext(t.Context(), tc.change); err != nil {
				t.Fatal(err)
			}
			adopted, err := migrate.Adopt(t.Context(), conn, dbURL)
			if adopted || !errors.Is(err, migrate.ErrMismatch) || !strings.Contains(err.Error(), tc.names) {
				t.Fatalf("Adopt = %v, %v, want a refusal that names %s", adopted, err, tc.names)
			}
			if hasLedger(t, conn) {
				t.Error("a refused Adopt recorded something")
			}
		})
	}
}

func TestAdoptRefusesAnEmptyDatabase(t *testing.T) {
	dbURL := testdb.Empty(t)
	conn := open(t, dbURL)
	adopted, err := migrate.Adopt(t.Context(), conn, dbURL)
	if adopted || err == nil || !strings.Contains(err.Error(), "migrate up") {
		t.Fatalf("Adopt on an empty database = %v, %v, want a refusal that points at `migrate up`", adopted, err)
	}
}

// The scratch database that the comparison builds does not outlive it.
func TestAdoptDropsItsScratchDatabase(t *testing.T) {
	dbURL := testdb.Drizzle(t)
	conn := open(t, dbURL)
	scratches := func() int {
		return count(t, conn, "SELECT count(*) FROM pg_database WHERE datname LIKE 'query_adopt_%'")
	}
	before := scratches() // Other tests run side by side.
	if _, err := conn.ExecContext(t.Context(), `ALTER TABLE event ADD COLUMN x int`); err != nil {
		t.Fatal(err)
	}
	if _, err := migrate.Adopt(t.Context(), conn, dbURL); err == nil {
		t.Fatal("Adopt accepted a changed schema")
	}
	// A run beside this one may hold its own scratch database, so wait it out.
	for range 50 {
		if scratches() <= before {
			return
		}
	}
	t.Errorf("%d scratch databases after Adopt, want at most %d", scratches(), before)
}
