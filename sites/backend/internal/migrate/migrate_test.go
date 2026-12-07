// ports: packages/db/scripts/check-drift.mts (the drift check, now a full comparison of the schema)
package migrate_test

import (
	"database/sql"
	"errors"
	"strings"
	"testing"

	"github.com/DataScience-GT/query/sites/backend/internal/migrate"
	"github.com/DataScience-GT/query/sites/backend/internal/testdb"
)

// Every case that runs the baseline runs one after the other: it takes a lock
// for each of the 72 tables and their indexes, and Postgres has a fixed number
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
	if len(results) != 1 || results[0].Source.Version != 1 {
		t.Fatalf("Up applied %v, want only the baseline", results)
	}
	if n := publicTables(t, conn); n != 72 {
		t.Errorf("%d public tables, want 72", n)
	}
	if got := ledger(t, conn); len(got) != 2 || got[0] != 0 || got[1] != 1 {
		t.Errorf("ledger = %v, want [0 1]", got)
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
	if got := ledger(t, conn); len(got) != 2 {
		t.Errorf("ledger = %v after two runs, want [0 1]", got)
	}
}

func TestStatusSaysWhatIsPending(t *testing.T) {
	conn := open(t, testdb.Empty(t))
	statuses, err := migrate.Status(t.Context(), conn)
	if err != nil || len(statuses) != 1 || statuses[0].State != "pending" || statuses[0].Source.Path != "00001_baseline.sql" {
		t.Fatalf("Status before Up = %v, %v, want the baseline pending", statuses, err)
	}
	if _, err := migrate.Up(t.Context(), conn); err != nil {
		t.Fatal(err)
	}
	statuses, err = migrate.Status(t.Context(), conn)
	if err != nil || len(statuses) != 1 || statuses[0].State != "applied" {
		t.Fatalf("Status after Up = %v, %v, want the baseline applied", statuses, err)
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
	if got := ledger(t, conn); len(got) != 2 || got[1] != 1 {
		t.Errorf("ledger = %v, want [0 1]", got)
	}
	// The tables are the ones Drizzle made: the baseline did not run again.
	if n := publicTables(t, conn); n != 72 {
		t.Errorf("%d public tables, want 72", n)
	}
	if results, err := migrate.Up(t.Context(), conn); err != nil || len(results) != 0 {
		t.Errorf("Up after adopt = %v, %v, want nothing to apply", results, err)
	}
	if adopted, err := migrate.Adopt(t.Context(), conn, dbURL); err != nil || adopted {
		t.Errorf("a second Adopt = %v, %v, want it to change nothing", adopted, err)
	}
	if got := ledger(t, conn); len(got) != 2 {
		t.Errorf("ledger = %v after a second Adopt, want [0 1]", got)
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
		"a dropped constraint": {`ALTER TABLE account DROP CONSTRAINT account_pkey`, "account_pkey"},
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
