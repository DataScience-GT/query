// Package migrate runs the goose migrations, and adopts a database that Drizzle
// built before goose took over.
//
// goose keeps its ledger in public.goose_db_version. Drizzle's own ledger lives in
// the drizzle schema and is left as it is.
package migrate

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/database"
	"github.com/pressly/goose/v3/lock"

	"github.com/DataScience-GT/query/sites/backend/db/migrations"
	"github.com/DataScience-GT/query/sites/backend/internal/db"
)

const (
	// Ledger is goose's version table.
	Ledger = "public.goose_db_version"
	// baseline is the version of 00001_baseline.sql, the whole schema as Drizzle
	// left it. Adopting a database records it as applied.
	baseline = 1
)

var (
	// ErrUnadopted is Up's refusal of a database that Drizzle built.
	ErrUnadopted = errors.New("the database has tables but goose has not recorded the baseline, so Drizzle built it and goose has not adopted it")
	// ErrMismatch is Adopt's refusal of a schema that is not the baseline's.
	ErrMismatch = errors.New("the database schema is not the one the baseline makes")
)

// statementTimeout is the longest a statement of a migration may run: a finite
// value, so a statement stuck behind another session's lock fails the build
// rather than holds it. lockTimeout is the longest a migration waits for a lock
// another session holds, so a change to a table the app is using gives up and
// says so (55P03) rather than queue behind its transactions; run it again at a
// quieter moment.
const (
	statementTimeout = "10min"
	lockTimeout      = "3s"
)

// Open is a handle on the database for migrating it. A migration holds a
// session-level lock, so rawURL is the direct endpoint, never a pooler.
func Open(rawURL string) (*sql.DB, error) {
	cfg, err := db.MigrationConfig(rawURL)
	if err != nil {
		return nil, err
	}
	return stdlib.OpenDB(*cfg, stdlib.OptionAfterConnect(func(ctx context.Context, c *pgx.Conn) error {
		_, err := c.Exec(ctx, "SET statement_timeout = '"+statementTimeout+"'; SET lock_timeout = '"+lockTimeout+"'")
		return err
	})), nil
}

func provider(conn *sql.DB, opts ...goose.ProviderOption) (*goose.Provider, error) {
	return goose.NewProvider(goose.DialectPostgres, conn, migrations.FS, append(opts, goose.WithTableName(Ledger))...)
}

// Up applies every pending migration, one at a time under a lock, so two runs at
// once take turns and the second finds nothing to do. It returns the migrations
// it applied.
func Up(ctx context.Context, conn *sql.DB) ([]*goose.MigrationResult, error) {
	if err := refuseUnadopted(ctx, conn); err != nil {
		return nil, err
	}
	locker, err := lock.NewPostgresSessionLocker()
	if err != nil {
		return nil, err
	}
	p, err := provider(conn, goose.WithSessionLocker(locker))
	if err != nil {
		return nil, err
	}
	return p.Up(ctx)
}

// Status lists every migration with whether the database has applied it.
func Status(ctx context.Context, conn *sql.DB) ([]*goose.MigrationStatus, error) {
	if err := refuseUnadopted(ctx, conn); err != nil {
		return nil, err
	}
	p, err := provider(conn)
	if err != nil {
		return nil, err
	}
	return p.Status(ctx)
}

// refuseUnadopted is ErrUnadopted for a database that has tables and no baseline
// in the ledger: one that `up` would fail on halfway, or worse, one it would
// build a second copy of the schema in.
func refuseUnadopted(ctx context.Context, conn *sql.DB) error {
	recorded, err := baselineRecorded(ctx, conn)
	if err != nil || recorded {
		return err
	}
	var tables bool
	err = conn.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM pg_tables WHERE schemaname = 'public' AND tablename <> 'goose_db_version')`).Scan(&tables)
	if err != nil {
		return err
	}
	if tables {
		return fmt.Errorf("%w: run `queryctl migrate adopt` on it first", ErrUnadopted)
	}
	return nil
}

// baselineRecorded reports whether the ledger exists and has the baseline applied.
func baselineRecorded(ctx context.Context, conn *sql.DB) (bool, error) {
	var exists bool
	if err := conn.QueryRowContext(ctx, "SELECT to_regclass($1) IS NOT NULL", Ledger).Scan(&exists); err != nil || !exists {
		return false, err
	}
	var recorded bool
	// Ledger is a constant of this package.
	q := "SELECT EXISTS (SELECT 1 FROM " + Ledger + " WHERE version_id = $1 AND is_applied)"
	err := conn.QueryRowContext(ctx, q, baseline).Scan(&recorded) //nolint:gosec // G202: see above.
	return recorded, err
}

// Adopt records the baseline as applied on a database that Drizzle built,
// without running it, once it has checked that the database's schema is the one
// the baseline makes. rawURL is the URL conn was opened with: the check builds a
// scratch database from the baseline on the same server, reads the shape of both
// and refuses on any difference. It returns false when the baseline was already
// recorded, which changes nothing. Later migrations stay pending for Up.
func Adopt(ctx context.Context, conn *sql.DB, rawURL string) (adopted bool, err error) {
	recorded, err := baselineRecorded(ctx, conn)
	if err != nil || recorded {
		return false, err
	}
	var built bool
	if err := conn.QueryRowContext(ctx, "SELECT to_regclass('public.\"user\"') IS NOT NULL").Scan(&built); err != nil {
		return false, err
	}
	if !built {
		return false, errors.New("the database has no public.user, so there is nothing to adopt: run `queryctl migrate up`")
	}
	want, err := baselineShape(ctx, conn, rawURL)
	if err != nil {
		return false, err
	}
	got, err := shape(ctx, conn)
	if err != nil {
		return false, err
	}
	if d := diff(want, got); d != "" {
		return false, fmt.Errorf("%w, so nothing was recorded (`-` is only in the baseline, `+` only in the database):\n%s", ErrMismatch, strings.TrimSuffix(d, "\n"))
	}

	// What goose does for a first run: make the ledger with its version 0 row, then
	// record the baseline.
	store, err := database.NewStore(database.DialectPostgres, Ledger)
	if err != nil {
		return false, err
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	var ledger bool
	if err := tx.QueryRowContext(ctx, "SELECT to_regclass($1) IS NOT NULL", Ledger).Scan(&ledger); err != nil {
		return false, err
	}
	if !ledger {
		if err := store.CreateVersionTable(ctx, tx); err != nil {
			return false, err
		}
		if err := store.Insert(ctx, tx, database.InsertRequest{Version: 0}); err != nil {
			return false, err
		}
	}
	if err := store.Insert(ctx, tx, database.InsertRequest{Version: baseline}); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// baselineShape is the shape of a database that the baseline built, made as a
// scratch database on conn's server and dropped again.
func baselineShape(ctx context.Context, conn *sql.DB, rawURL string) (_ []string, err error) {
	suffix := make([]byte, 6)
	if _, err := rand.Read(suffix); err != nil {
		return nil, err
	}
	name := "query_adopt_" + hex.EncodeToString(suffix)
	scratchURL, err := db.WithDatabase(rawURL, name)
	if err != nil {
		return nil, err
	}
	quoted := pgx.Identifier{name}.Sanitize()
	if _, err := conn.ExecContext(ctx, "CREATE DATABASE "+quoted); err != nil {
		return nil, fmt.Errorf("make a scratch database to compare with: %w", err)
	}
	defer func() {
		_, derr := conn.ExecContext(context.WithoutCancel(ctx), "DROP DATABASE IF EXISTS "+quoted+" WITH (FORCE)")
		err = errors.Join(err, derr)
	}()
	scratch, err := Open(scratchURL)
	if err != nil {
		return nil, err
	}
	defer func() { _ = scratch.Close() }()
	// With no arguments Exec uses the simple protocol, which runs a whole script.
	if _, err := scratch.ExecContext(ctx, migrations.Baseline); err != nil {
		return nil, fmt.Errorf("run the baseline on the scratch database: %w", err)
	}
	return shape(ctx, scratch)
}

// shapeSQL lists one line for each column (type, nullability, default,
// generation), constraint, index and enum of the public schema, which is
// everything Drizzle makes there. The contype 'n' rows are the not-null
// constraints Postgres 18 lists and 17 does not: the columns already say that.
// The ledger is left out, so a database that has one compares like one that has not.
const shapeSQL = `
SELECT 'col ' || table_name || '.' || column_name || ' ' || udt_name || ' null=' || is_nullable
    || ' default=' || coalesce(column_default, '') || ' generated=' || coalesce(generation_expression, '')
  FROM information_schema.columns
  WHERE table_schema = 'public' AND table_name <> 'goose_db_version'
UNION ALL
SELECT 'con ' || conrelid::regclass::text || '.' || conname || ' ' || pg_get_constraintdef(oid)
  FROM pg_constraint
  WHERE connamespace = 'public'::regnamespace AND contype <> 'n' AND conrelid::regclass::text <> 'goose_db_version'
UNION ALL
SELECT 'idx ' || tablename || '.' || indexname || ' ' || indexdef
  FROM pg_indexes
  WHERE schemaname = 'public' AND tablename <> 'goose_db_version'
UNION ALL
SELECT 'enum ' || t.typname || ' ' || string_agg(e.enumlabel, ',' ORDER BY e.enumsortorder)
  FROM pg_type t JOIN pg_enum e ON e.enumtypid = t.oid
  WHERE t.typnamespace = 'public'::regnamespace
  GROUP BY t.typname`

func shape(ctx context.Context, conn *sql.DB) ([]string, error) {
	rows, err := conn.QueryContext(ctx, shapeSQL)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var lines []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			return nil, err
		}
		lines = append(lines, line)
	}
	return lines, rows.Err()
}

// diff lists the lines in only one of want and got, sorted, `-` for want and `+`
// for got. Each line starts with the name of what it describes, so a changed
// column shows as one of each.
func diff(want, got []string) string {
	var out strings.Builder
	for _, side := range []struct {
		prefix      string
		in, against []string
	}{{"- ", want, got}, {"+ ", got, want}} {
		other := make(map[string]bool, len(side.against))
		for _, line := range side.against {
			other[line] = true
		}
		var only []string
		for _, line := range side.in {
			if !other[line] {
				only = append(only, side.prefix+line)
			}
		}
		slices.Sort(only)
		for _, line := range only {
			out.WriteString(line + "\n")
		}
	}
	return out.String()
}
