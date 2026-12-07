// ports: packages/api/src/middleware/db-errors.ts (the TS side has no test of its own)
package db_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/DataScience-GT/query/sites/backend/internal/db"
	"github.com/DataScience-GT/query/sites/backend/internal/testdb"
)

func TestSQLStateHelpers(t *testing.T) {
	t.Parallel()
	unique := &pgconn.PgError{Code: "23505"}
	foreign := &pgconn.PgError{Code: "23503"}
	for name, tc := range map[string]struct {
		err            error
		wantUnique, fk bool
	}{
		"a unique violation":         {unique, true, false},
		"a wrapped unique violation": {fmt.Errorf("insert: %w", unique), true, false},
		"a foreign key violation":    {foreign, false, true},
		"another SQLSTATE":           {&pgconn.PgError{Code: "40001"}, false, false},
		"not a Postgres error":       {errors.New("23505"), false, false},
		"nil":                        {nil, false, false},
	} {
		if got := db.IsUniqueViolation(tc.err); got != tc.wantUnique {
			t.Errorf("%s: IsUniqueViolation = %v, want %v", name, got, tc.wantUnique)
		}
		if got := db.IsForeignKeyViolation(tc.err); got != tc.fk {
			t.Errorf("%s: IsForeignKeyViolation = %v, want %v", name, got, tc.fk)
		}
	}
}

// What the pool returns is what the helpers read.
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
	_, err := pool.Exec(ctx, `INSERT INTO account ("userId", type, provider, "providerAccountId") VALUES ('nobody', 'oauth', 'x', 'y')`)
	if !db.IsForeignKeyViolation(err) {
		t.Errorf("an account for no user = %v, want a foreign key violation", err)
	}
}
