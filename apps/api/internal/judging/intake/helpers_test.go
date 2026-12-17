package intake

import (
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/apps/api/internal/testdb"
)

// world is a test database with the rows an intake test needs, made one at a time.
type world struct {
	t    *testing.T
	pool *pgxpool.Pool
}

func newWorld(t *testing.T) *world {
	t.Helper()
	pool, _ := testdb.New(t)
	return &world{t: t, pool: pool}
}

func (w *world) exec(sql string, args ...any) {
	w.t.Helper()
	if _, err := w.pool.Exec(w.t.Context(), sql, args...); err != nil {
		w.t.Fatalf("%s: %v", sql, err)
	}
}

// id runs an INSERT ... RETURNING id.
func (w *world) id(sql string, args ...any) string {
	w.t.Helper()
	var id string
	if err := w.pool.QueryRow(w.t.Context(), sql, args...).Scan(&id); err != nil {
		w.t.Fatalf("%s: %v", sql, err)
	}
	return id
}

func (w *world) count(sql string, args ...any) int {
	w.t.Helper()
	var n int
	if err := w.pool.QueryRow(w.t.Context(), sql, args...).Scan(&n); err != nil {
		w.t.Fatalf("%s: %v", sql, err)
	}
	return n
}

// strings runs a query that selects one text column.
func (w *world) strings(sql string, args ...any) []string {
	w.t.Helper()
	rows, err := w.pool.Query(w.t.Context(), sql, args...)
	if err != nil {
		w.t.Fatalf("%s: %v", sql, err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		w.t.Fatalf("%s: %v", sql, err)
	}
	return out
}

var counter atomic.Int64

func next() int64 { return counter.Add(1) }

// hackathonStarting is an edition whose hacking starts at start, so its submissions
// close 36 hours later.
func (w *world) hackathonStarting(name string, start time.Time) string {
	return w.id(`INSERT INTO hackathon (name, start_date, end_date, hacking_start_time) VALUES ($1, $2, $3, $2) RETURNING id`,
		name, start, start.Add(48*time.Hour))
}

func (w *world) hackathon() string {
	return w.hackathonStarting(fmt.Sprintf("Edition %d", next()), time.Now().Add(24*time.Hour))
}

func (w *world) user(id string) string {
	w.exec(`INSERT INTO "user" (id, email, name) VALUES ($1, $2, $3)`, id, id+"@example.test", strings.ToUpper(id[:1])+id[1:])
	return id
}

func (w *world) challenge(hackathon, label, mode string, parent *string) string {
	return w.id(`INSERT INTO judging_challenge (hackathon_id, label, mode, parent_id) VALUES ($1, $2, $3, $4) RETURNING id`, hackathon, label, mode, parent)
}

func (w *world) group(hackathon, label, match string) string {
	return w.id(`INSERT INTO judging_challenge (hackathon_id, label, is_group, import_label_match) VALUES ($1, $2, true, NULLIF($3, '')) RETURNING id`, hackathon, label, match)
}

func (w *world) room(hackathon, challenge, name string) string {
	return w.id(`INSERT INTO judging_room (hackathon_id, challenge_id, name) VALUES ($1, $2, $3) RETURNING id`, hackathon, challenge, name)
}

func (w *world) entry(hackathon, title string, demoLinks ...string) string {
	return w.id(`INSERT INTO judging_entry (hackathon_id, source, title, demo_links, technologies, universities, prize_categories, participant_count)
		VALUES ($1, 'devpost', $2, $3, '{}', '{}', '{}', 1) RETURNING id`, hackathon, title, append([]string{}, demoLinks...))
}

func (w *world) member(hackathon, entry, email string, userID *string) string {
	return w.id(`INSERT INTO judging_entry_member (hackathon_id, entry_id, name, email, user_id) VALUES ($1, $2, 'Member', $3, $4) RETURNING id`, hackathon, entry, email, userID)
}

func (w *world) config(hackathon string) {
	w.exec(`INSERT INTO judging_config (hackathon_id) VALUES ($1) ON CONFLICT DO NOTHING`, hackathon)
}

// challenges are the edition's challenge labels in display order.
func (w *world) challengeLabels(hackathon string) []string {
	return w.strings(`SELECT label FROM judging_challenge WHERE hackathon_id = $1 ORDER BY display_order, created_at, id`, hackathon)
}

// refusal is the connect error err is, or nil.
func refusal(err error) *connect.Error {
	if ce := new(connect.Error); asConnect(err, &ce) {
		return ce
	}
	return nil
}

//go:fix inline
func ptr[T any](v T) *T { return new(v) }

// asConnect is errors.As for a *connect.Error.
func asConnect(err error, target **connect.Error) bool { return errors.As(err, target) }
