// ports: none, new in the Go backend
package testdb_test

import (
	"io/fs"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/apps/api/db/migrations"
	"github.com/DataScience-GT/query/apps/api/internal/testdb"
)

// latestMigration is the number of the newest embedded migration (00002_indexes.sql
// is 2): what a clone's ledger must have reached, whatever is added later.
func latestMigration(t *testing.T) int {
	t.Helper()
	names, err := fs.Glob(migrations.FS, "*.sql")
	if err != nil || len(names) == 0 {
		t.Fatalf("embedded migrations = %v, %v", names, err)
	}
	number, _, _ := strings.Cut(names[len(names)-1], "_")
	v, err := strconv.Atoi(number)
	if err != nil {
		t.Fatalf("migration %s does not start with its number: %v", names[len(names)-1], err)
	}
	return v
}

func TestGuard(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		url  string
		ok   bool
	}{
		{"localhost", "postgres://postgres:pw@localhost:5432/query", true},
		{"loopback address", "postgres://postgres:pw@127.0.0.1:5544/query", true},
		{"IPv6 loopback", "postgres://postgres:pw@[::1]:5432/query", true},
		{"upper case host", "postgres://postgres:pw@LOCALHOST/query", true},
		{"a ?host= that overrides the authority", "postgres://u:p@localhost/postgres?host=db.example.com", false},
		{"a ?host= that names a local host", "postgres://u:p@db.internal/query?host=127.0.0.1", false},
		{"an encoded Neon ?host=", "postgres://u:p@localhost/postgres?host=x.neon%2Etech", false},
		{"a ?hostaddr=", "postgres://u:p@localhost/postgres?hostaddr=203.0.113.9", false},
		{"a ?service=", "postgres://u:p@localhost/postgres?service=prod", false},
		{"a second host", "postgres://postgres:pw@localhost,db.internal/query", false},
		{"a userinfo that hides the real host", "postgres://localhost?:pw@evil/db", false},
		{"a ?dbname= that overrides the path", "postgres://u:p@localhost/postgres?dbname=other", false},
		{"a ?database= that overrides the path", "postgres://u:p@localhost/postgres?database=other", false},
		{"a key=value string", "host=localhost dbname=query", false},
		{"unset", "", false},
		{"blank", "  ", false},
		{"Neon", "postgres://u:p@ep-cool-rain-123456-pooler.us-east-2.aws.neon.tech/neondb", false},
		{"Neon behind a local-looking host", "postgres://u:p@localhost/neondb?options=neon.tech", false},
		{"another host", "postgres://u:p@db.internal:5432/query", false},
		{"not a URL", "%zz", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if err := testdb.Guard(c.url); (err == nil) != c.ok {
				t.Errorf("Guard(%q) = %v, want ok = %v", c.url, err, c.ok)
			}
		})
	}
}

// A URL with no host dials what pgx defaults to: PGHOST, else localhost or a
// unix socket. Both are judged like any other host.
func TestGuardJudgesTheHostPGHOSTSupplies(t *testing.T) {
	t.Setenv("PGHOST", "db.example.com")
	if err := testdb.Guard("postgres:///query"); err == nil {
		t.Error("Guard accepted a hostless URL while PGHOST names a remote host")
	}
	t.Setenv("PGHOST", "127.0.0.1")
	if err := testdb.Guard("postgres:///query"); err != nil {
		t.Errorf("Guard refused a hostless URL while PGHOST is 127.0.0.1: %v", err)
	}
}

func TestNewClonesTheSchemaAndDropsItAfter(t *testing.T) {
	var dbURL string
	t.Run("test", func(t *testing.T) {
		pool, u := testdb.New(t)
		dbURL = u
		var tables, version int
		err := pool.QueryRow(t.Context(),
			"SELECT count(*) FROM pg_tables WHERE schemaname = 'public' AND tablename <> 'goose_db_version'").Scan(&tables)
		if err != nil || tables != 73 {
			t.Fatalf("tables in the clone: %d, %v; want 73", tables, err)
		}
		if err := pool.QueryRow(t.Context(), "SELECT max(version_id) FROM goose_db_version").Scan(&version); err != nil || version != latestMigration(t) {
			t.Fatalf("version in the clone: %d, %v; want %d", version, err, latestMigration(t))
		}
		// Rows written here must not reach the next test's copy.
		if _, err := pool.Exec(t.Context(), `INSERT INTO "user" (id, email) VALUES ('u1', 'a@example.test')`); err != nil {
			t.Fatal(err)
		}
		other, otherURL := testdb.New(t)
		if otherURL == u {
			t.Fatal("two tests got the same database")
		}
		var users int
		if err := other.QueryRow(t.Context(), `SELECT count(*) FROM "user"`).Scan(&users); err != nil || users != 0 {
			t.Fatalf("users in a second clone: %d, %v; want 0", users, err)
		}
	})
	if dbURL == "" {
		return // skipped
	}
	conn, err := pgx.Connect(t.Context(), dbURL)
	if err == nil {
		_ = conn.Close(t.Context())
		t.Fatal("the test database is still there after its test")
	}
}

func TestDrizzleHasTheSchemaAndNoLedger(t *testing.T) {
	t.Parallel()
	conn, err := pgx.Connect(t.Context(), testdb.Drizzle(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(t.Context()) }()
	var tables, ledger int
	err = conn.QueryRow(t.Context(), `SELECT
		count(*) FILTER (WHERE tablename <> 'goose_db_version'),
		count(*) FILTER (WHERE tablename = 'goose_db_version')
		FROM pg_tables WHERE schemaname = 'public'`).Scan(&tables, &ledger)
	// The Drizzle database is the baseline: 72 tables, before any later migration.
	if err != nil || tables != 72 || ledger != 0 {
		t.Fatalf("tables %d, ledger %d, %v; want 72 and none", tables, ledger, err)
	}
}

func TestEmptyHasNothing(t *testing.T) {
	t.Parallel()
	conn, err := pgx.Connect(t.Context(), testdb.Empty(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(t.Context()) }()
	var tables int
	if err := conn.QueryRow(t.Context(), "SELECT count(*) FROM pg_tables WHERE schemaname = 'public'").Scan(&tables); err != nil || tables != 0 {
		t.Fatalf("tables = %d, %v; want 0", tables, err)
	}
}

func TestCountQueriesCountsRoundTrips(t *testing.T) {
	t.Parallel()
	pool, _ := testdb.New(t)

	// A query that starts after another ended is one more trip.
	ctx, trips := testdb.CountQueries(t.Context())
	for range 3 {
		if _, err := pool.Exec(ctx, "SELECT 1"); err != nil {
			t.Fatal(err)
		}
	}
	if got := trips(); got != 3 {
		t.Errorf("three queries in a row = %d round trips, want 3", got)
	}

	// Queries that overlap share one.
	ctx, trips = testdb.CountQueries(t.Context())
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if _, err := pool.Exec(ctx, "SELECT pg_sleep(0.2)"); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if got := trips(); got != 1 {
		t.Errorf("four queries at once = %d round trips, want 1", got)
	}

	// A wave of two, then one that waited for it, is two.
	ctx, trips = testdb.CountQueries(t.Context())
	wg = sync.WaitGroup{}
	for range 2 {
		wg.Go(func() {
			if _, err := pool.Exec(ctx, "SELECT pg_sleep(0.1)"); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if _, err := pool.Exec(ctx, "SELECT 1"); err != nil {
		t.Fatal(err)
	}
	if got := trips(); got != 2 {
		t.Errorf("a wave of two then one = %d round trips, want 2", got)
	}

	// A call made with another context is not counted.
	_, trips = testdb.CountQueries(t.Context())
	if _, err := pool.Exec(t.Context(), "SELECT 1"); err != nil {
		t.Fatal(err)
	}
	if got := trips(); got != 0 {
		t.Errorf("a query outside the count = %d round trips, want 0", got)
	}

	// CountQueriesWithDelay keeps fast parallel queries overlapping while
	// still counting sequential ones apart.
	ctx, trips = testdb.CountQueriesWithDelay(t.Context(), 25*time.Millisecond)
	wg = sync.WaitGroup{}
	for range 3 {
		wg.Go(func() {
			if _, err := pool.Exec(ctx, "SELECT 1"); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if _, err := pool.Exec(ctx, "SELECT 1"); err != nil {
		t.Fatal(err)
	}
	if got := trips(); got != 2 {
		t.Errorf("delayed wave of three then one = %d round trips, want 2", got)
	}
}
