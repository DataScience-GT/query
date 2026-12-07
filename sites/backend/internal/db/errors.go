package db

import (
	"errors"

	"github.com/jackc/pgx/v5/pgconn"
)

func hasSQLState(err error, code string) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == code
}

// IsUniqueViolation reports a unique_violation (23505), the signal the TS code
// leans on for idempotency and double taps. It ports isUniqueViolation in
// packages/api/src/middleware/db-errors.ts.
func IsUniqueViolation(err error) bool { return hasSQLState(err, "23505") }

// IsForeignKeyViolation reports a foreign_key_violation (23503), raised when an
// ON DELETE RESTRICT reference still points at the row being deleted.
func IsForeignKeyViolation(err error) bool { return hasSQLState(err, "23503") }
