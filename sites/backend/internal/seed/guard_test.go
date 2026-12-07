// ports: none, new in the Go backend (seed-local.ts was guarded by tooling/scripts/src/guard-local.ts)
package seed_test

import (
	"testing"

	"github.com/DataScience-GT/query/sites/backend/internal/seed"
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
		{"a unix socket directory", "postgres://postgres@%2Fvar%2Frun%2Fpostgresql/query", true},
		{"a Cloud SQL socket", "postgres://postgres@/query?host=%2Fcloudsql%2Fproj%3Aus-east1%3Adb", false},
		{"a ?host= that overrides the authority", "postgres://u:p@localhost/postgres?host=db.example.com", false},
		{"an encoded Neon ?host=", "postgres://u:p@localhost/postgres?host=x.neon%2Etech", false},
		{"a second host", "postgres://postgres:pw@localhost,db.internal/query", false},
		{"a userinfo that hides the real host", "postgres://localhost?:pw@evil/db", false},
		{"a key=value string", "host=db.internal dbname=query", false},
		{"unset", "", false},
		{"blank", "  ", false},
		{"Neon", "postgres://u:p@ep-cool-rain-123456-pooler.us-east-2.aws.neon.tech/neondb", false},
		{"Neon behind a local-looking host", "postgres://u:p@localhost/neondb?options=neon.tech", false},
		{"another host", "postgres://u:p@db.internal:5432/query", false},
		{"not a URL", "%zz", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if err := seed.Guard(c.url); (err == nil) != c.ok {
				t.Errorf("Guard(%q) = %v, want ok = %v", c.url, err, c.ok)
			}
		})
	}
}

// A URL with no host dials what pgx defaults to, PGHOST first. That host is
// judged like any other.
func TestGuardJudgesTheHostPGHOSTSupplies(t *testing.T) {
	t.Setenv("PGHOST", "db.example.com")
	if err := seed.Guard("postgres:///query"); err == nil {
		t.Error("Guard accepted a hostless URL while PGHOST names a remote host")
	}
	t.Setenv("PGHOST", "127.0.0.1")
	if err := seed.Guard("postgres:///query"); err != nil {
		t.Errorf("Guard refused a hostless URL while PGHOST is 127.0.0.1: %v", err)
	}
}
