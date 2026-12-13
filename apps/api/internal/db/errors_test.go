// ports: packages/api/src/middleware/db-errors.ts (the TS side has no test of its own)
package db_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/DataScience-GT/query/apps/api/internal/db"
	"github.com/DataScience-GT/query/apps/api/internal/testdb"
)

func TestSQLStateHelpers(t *testing.T) {
	t.Parallel()
	unique := &pgconn.PgError{Code: "23505"}
	for name, tc := range map[string]struct {
		err        error
		wantUnique bool
	}{
		"a unique violation":         {unique, true},
		"a wrapped unique violation": {fmt.Errorf("insert: %w", unique), true},
		"a foreign key violation":    {&pgconn.PgError{Code: "23503"}, false},
		"another SQLSTATE":           {&pgconn.PgError{Code: "40001"}, false},
		"not a Postgres error":       {errors.New("23505"), false},
		"nil":                        {nil, false},
	} {
		if got := db.IsUniqueViolation(tc.err); got != tc.wantUnique {
			t.Errorf("%s: IsUniqueViolation = %v, want %v", name, got, tc.wantUnique)
		}
	}
}

// What the pool returns is what the helper reads.
func TestSQLStateHelpersReadAPoolError(t *testing.T) {
	t.Parallel()
	pool, _ := testdb.New(t)
	ctx := t.Context()
	const insert = `INSERT INTO "user" (id, email) VALUES ('u1', 'a@example.test')`
	if _, err := pool.Exec(ctx, insert); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, insert); !db.IsUniqueViolation(err) {
		t.Errorf("a duplicate id = %v, want a unique violation", err)
	}
}
