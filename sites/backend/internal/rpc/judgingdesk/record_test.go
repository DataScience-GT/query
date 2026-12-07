// ports: none, helpers for the tests of this package
package judgingdesk_test

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/sites/backend/internal/judging"
	"github.com/DataScience-GT/query/sites/backend/internal/testdb"
)

// The TypeScript desk tests kept every statement their stand-in database was given,
// in order, to say what a call read and wrote and which locks it took. These tests
// serve the desk on a recordingDB for the same.

// statement is one SQL statement the desk ran.
type statement struct {
	sql  string
	args []any
}

// recorder keeps every statement run through a recordingDB and its transactions, in
// order.
type recorder struct {
	mu   sync.Mutex
	list []statement
}

// add keeps the statement without sqlc's name comment and with its white space evened out.
func (r *recorder) add(sql string, args []any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var lines []string
	for line := range strings.Lines(sql) {
		if !strings.HasPrefix(line, "--") {
			lines = append(lines, line)
		}
	}
	r.list = append(r.list, statement{strings.Join(strings.Fields(strings.Join(lines, " ")), " "), args})
}

func (r *recorder) statements() []statement {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]statement(nil), r.list...)
}

// reset drops what was recorded, so a test records only the call it is about.
func (r *recorder) reset() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.list = nil
}

// lockKeys are the grading locks taken, in order.
func (r *recorder) lockKeys() []string {
	var keys []string
	for _, s := range r.statements() {
		if strings.Contains(s.sql, "pg_advisory_xact_lock") {
			keys = append(keys, s.args[0].(string))
		}
	}
	return keys
}

// ran is how many statements contain text, such as a table name.
func (r *recorder) ran(text string) int {
	n := 0
	for _, s := range r.statements() {
		if strings.Contains(s.sql, text) {
			n++
		}
	}
	return n
}

type recordingTx struct {
	pgx.Tx
	r *recorder
}

func (t recordingTx) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	t.r.add(sql, args)
	return t.Tx.Exec(ctx, sql, args...)
}

func (t recordingTx) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	t.r.add(sql, args)
	return t.Tx.Query(ctx, sql, args...)
}

func (t recordingTx) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	t.r.add(sql, args)
	return t.Tx.QueryRow(ctx, sql, args...)
}

// recordingDB records the statements of the pool and of every transaction it begins.
type recordingDB struct {
	*pgxpool.Pool
	r      *recorder
	begins atomic.Int32
}

func newRecordingDB(pool *pgxpool.Pool) *recordingDB { return &recordingDB{Pool: pool, r: &recorder{}} }

var _ judging.DB = (*recordingDB)(nil)

func (d *recordingDB) Begin(ctx context.Context) (pgx.Tx, error) {
	d.begins.Add(1)
	tx, err := d.Pool.Begin(ctx)
	return recordingTx{tx, d.r}, err
}

func (d *recordingDB) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	d.r.add(sql, args)
	return d.Pool.Exec(ctx, sql, args...)
}

func (d *recordingDB) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	d.r.add(sql, args)
	return d.Pool.Query(ctx, sql, args...)
}

func (d *recordingDB) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	d.r.add(sql, args)
	return d.Pool.QueryRow(ctx, sql, args...)
}

// newRecordedRig is a rig whose desk runs on a recordingDB.
func newRecordedRig(t *testing.T) (*rig, *recorder) {
	t.Helper()
	pool, _ := testdb.New(t)
	db := newRecordingDB(pool)
	return newRigOn(t, pool, db), db.r
}
