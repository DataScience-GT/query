// ports: none, new in the Go backend
package testdb_test

import (
	"sync"
	"testing"
	"time"

	"github.com/DataScience-GT/query/apps/api/internal/testdb"
)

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
