// ports: packages/api/src/services/judging/config.test.ts
package judging_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	"github.com/DataScience-GT/query/apps/api/internal/judging"
)

// beforeQuery runs hook ahead of the nth QueryRow the code under test makes (from
// 1), as if another request had committed in between.
type beforeQuery struct {
	dbq.DBTX
	n, at int
	hook  func()
}

func (b *beforeQuery) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	if b.n++; b.n == b.at {
		b.hook()
	}
	return b.DBTX.QueryRow(ctx, sql, args...)
}

// noRows is a database that finds nothing and takes every write as a no-op.
type noRows struct{}

func (noRows) Exec(context.Context, string, ...any) (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, nil
}
func (noRows) Query(context.Context, string, ...any) (pgx.Rows, error) { return nil, pgx.ErrNoRows }
func (noRows) QueryRow(context.Context, string, ...any) pgx.Row        { return noRow{} }

type noRow struct{}

func (noRow) Scan(...any) error { return pgx.ErrNoRows }

func code(err error) connect.Code { return connect.CodeOf(err) }

func TestEnsureConfig(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ctx := t.Context()

	t.Run("reads the row and writes nothing when it already exists", func(t *testing.T) {
		hackathon := w.hackathon()
		w.exec(`INSERT INTO judging_config (hackathon_id, state) VALUES ($1, 'open')`, hackathon)
		got, err := judging.EnsureConfig(ctx, w.pool, hackathon)
		if err != nil || got.State != "open" {
			t.Errorf("got %+v, %v", got, err)
		}
	})

	t.Run("creates the row on a miss", func(t *testing.T) {
		hackathon := w.hackathon()
		got, err := judging.EnsureConfig(ctx, w.pool, hackathon)
		if err != nil || got.HackathonID != hackathon || got.State != "draft" || got.InventoryLockedAt != nil {
			t.Errorf("got %+v, %v", got, err)
		}
		if n := w.count(`SELECT count(*)::int FROM judging_config WHERE hackathon_id = $1`, hackathon); n != 1 {
			t.Errorf("rows: %d", n)
		}
	})

	t.Run("reads the winner's row when a concurrent insert beat it", func(t *testing.T) {
		hackathon := w.hackathon()
		// The read misses; then another caller writes before this one's insert.
		db := &beforeQuery{DBTX: w.pool, at: 2, hook: func() {
			w.exec(`INSERT INTO judging_config (hackathon_id, state) VALUES ($1, 'open')`, hackathon)
		}}
		got, err := judging.EnsureConfig(ctx, db, hackathon)
		if err != nil || got.State != "open" {
			t.Errorf("got %+v, %v", got, err)
		}
		if db.n != 3 {
			t.Errorf("a read, an insert and a read: %d queries", db.n)
		}
	})

	t.Run("is NotFound when neither insert nor read finds a row", func(t *testing.T) {
		_, err := judging.EnsureConfig(ctx, noRows{}, w.hackathon())
		if code(err) != connect.CodeNotFound {
			t.Errorf("got %v", err)
		}
	})
}

func TestLockInventory(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ctx := t.Context()
	now := time.Now()
	officer := w.user("officer")

	t.Run("keeps the first lock", func(t *testing.T) {
		hackathon := w.hackathon()
		first := now.Add(-time.Hour).Truncate(time.Millisecond)
		w.exec(`INSERT INTO judging_config (hackathon_id, inventory_locked_at) VALUES ($1, $2)`, hackathon, first)
		got, err := judging.LockInventory(ctx, w.pool, hackathon, &officer, now)
		if err != nil || got.InventoryLockedAt == nil || !got.InventoryLockedAt.Equal(first) || got.InventoryLockedByID != nil {
			t.Errorf("got %+v, %v", got, err)
		}
	})

	t.Run("locks an unlocked inventory", func(t *testing.T) {
		hackathon := w.hackathon()
		got, err := judging.LockInventory(ctx, w.pool, hackathon, &officer, now)
		if err != nil || got.InventoryLockedAt == nil || got.InventoryLockedByID == nil || *got.InventoryLockedByID != officer {
			t.Errorf("got %+v, %v", got, err)
		}
	})

	t.Run("a lock no person made has no author", func(t *testing.T) {
		got, err := judging.LockInventory(ctx, w.pool, w.hackathon(), nil, now)
		if err != nil || got.InventoryLockedAt == nil || got.InventoryLockedByID != nil {
			t.Errorf("got %+v, %v", got, err)
		}
	})

	t.Run("returns the winner's lock when another caller got there first", func(t *testing.T) {
		hackathon := w.hackathon()
		rival := w.user("rival")
		// EnsureConfig's read finds the unlocked row; then the rival locks it before
		// this caller's update.
		db := &beforeQuery{DBTX: w.pool, at: 2, hook: func() {
			w.exec(`UPDATE judging_config SET inventory_locked_at = now(), inventory_locked_by_id = $2 WHERE hackathon_id = $1`, hackathon, rival)
		}}
		w.exec(`INSERT INTO judging_config (hackathon_id) VALUES ($1)`, hackathon)
		got, err := judging.LockInventory(ctx, db, hackathon, &officer, now)
		if err != nil || got.InventoryLockedByID == nil || *got.InventoryLockedByID != rival {
			t.Errorf("got %+v, %v", got, err)
		}
	})
}

func TestAssertHackathonExists(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ctx := t.Context()
	hackathon := w.hackathon()

	got, err := judging.AssertHackathonExists(ctx, w.pool, hackathon)
	if err != nil || got.ID != hackathon || got.Name == "" || got.StartDate.IsZero() || got.EndDate.IsZero() {
		t.Errorf("returns the edition: %+v, %v", got, err)
	}

	_, err = judging.AssertHackathonExists(ctx, w.pool, "6f1d2c3b-4a5e-4f60-8a7b-9c0d1e2f3a4b")
	var ce *connect.Error
	if !errors.As(err, &ce) || ce.Code() != connect.CodeNotFound ||
		ce.Message() != "That hackathon does not exist. Pick an edition from the judging page and try again." {
		t.Fatalf("is NotFound for a missing edition: %v", err)
	}
}
