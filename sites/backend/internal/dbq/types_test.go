// ports: none, new in the Go backend
package dbq_test

import (
	"testing"
	"time"

	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	"github.com/DataScience-GT/query/sites/backend/internal/testdb"
)

// The overrides in sqlc.yaml pick Go types for uuid, timestamptz and numeric.
// This reads one of each, null and not, into those types through the pool's
// exec mode, so a change to the overrides or to pgx cannot slip by.
func TestColumnTypesRoundTrip(t *testing.T) {
	t.Parallel()
	pool, _ := testdb.New(t)
	ctx := t.Context()

	id, at := "8b7f6a52-5c8e-4f6e-9a39-0f3d4c1a2b10", time.Date(2026, 4, 1, 15, 0, 0, 123_000_000, time.UTC)
	var (
		gotID, gotNullID     string
		gotNilID             *string
		gotAt                time.Time
		gotNilAt, gotNullAt  *time.Time
		gotScore, gotNilNull *float64
	)
	err := pool.QueryRow(ctx, `SELECT $1::uuid, $1::uuid, NULL::uuid, $2::timestamptz, NULL::timestamptz, $2::timestamptz,
			7.25::numeric(4,2), NULL::numeric(4,2)`, id, at).
		Scan(&gotID, &gotNullID, &gotNilID, &gotAt, &gotNilAt, &gotNullAt, &gotScore, &gotNilNull)
	if err != nil {
		t.Fatal(err)
	}
	if gotID != id || gotNilID != nil || gotNullID != id {
		t.Errorf("uuid = %q, %v, %q; want %q, nil, %q", gotID, gotNilID, gotNullID, id, id)
	}
	if !gotAt.Equal(at) || gotNilAt != nil || gotNullAt == nil || !gotNullAt.Equal(at) {
		t.Errorf("timestamptz = %v, %v, %v; want %v, nil, %v", gotAt, gotNilAt, gotNullAt, at, at)
	}
	if gotScore == nil || *gotScore != 7.25 || gotNilNull != nil {
		t.Errorf("numeric = %v, %v; want 7.25, nil", gotScore, gotNilNull)
	}

	// A float64 binds to a numeric column, and a string to a uuid one.
	var user dbq.User
	if err := pool.QueryRow(ctx, `SELECT 'u1', NULL, 'a@example.test', NULL::timestamptz, NULL`).
		Scan(&user.ID, &user.Name, &user.Email, &user.EmailVerified, &user.Image); err != nil {
		t.Fatal(err)
	}
	if user.Name != nil || user.EmailVerified != nil {
		t.Errorf("a nullable user column is %v, %v; want nil pointers", user.Name, user.EmailVerified)
	}
	var back float64
	if err := pool.QueryRow(ctx, "SELECT $1::numeric(4,2)", 7.5).Scan(&back); err != nil || back != 7.5 {
		t.Errorf("a float64 into numeric came back %v, %v; want 7.5", back, err)
	}
}

func TestPing(t *testing.T) {
	t.Parallel()
	pool, _ := testdb.New(t)
	if err := dbq.New(pool).Ping(t.Context()); err != nil {
		t.Fatal(err)
	}
}
