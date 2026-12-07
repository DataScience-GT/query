package judging_test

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

	"github.com/DataScience-GT/query/sites/backend/internal/testdb"
)

// world is a test database with the rows a judging test needs, made one at a time.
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

var counter atomic.Int64

func next() int64 { return counter.Add(1) }

func (w *world) user(id string) string {
	w.exec(`INSERT INTO "user" (id, email, name) VALUES ($1, $2, $3)`, id, id+"@example.test", strings.ToUpper(id[:1])+id[1:])
	return id
}

func (w *world) admin(userID, role string) {
	w.exec(`INSERT INTO admin (user_id, role) VALUES ($1, $2)`, userID, role)
}

func (w *world) hackathon() string {
	return w.id(`INSERT INTO hackathon (name, start_date, end_date) VALUES ($1, now() + interval '1 day', now() + interval '2 days') RETURNING id`,
		fmt.Sprintf("Edition %d", next()))
}

func (w *world) challenge(hackathon, label, mode string, parent *string) string {
	return w.id(`INSERT INTO judging_challenge (hackathon_id, label, mode, parent_id) VALUES ($1, $2, $3, $4) RETURNING id`, hackathon, label, mode, parent)
}

func (w *world) room(hackathon, challenge, name string) string {
	return w.id(`INSERT INTO judging_room (hackathon_id, challenge_id, name) VALUES ($1, $2, $3) RETURNING id`, hackathon, challenge, name)
}

func (w *world) link(hackathon, room string) string {
	return w.id(`INSERT INTO judging_room_link (hackathon_id, room_id) VALUES ($1, $2) RETURNING id`, hackathon, room)
}

// rosterJudge puts the user on the edition's judge roster, active, and checked in
// when checkedIn.
func (w *world) rosterJudge(hackathon, userID, name string, checkedIn bool) string {
	var at *time.Time
	if checkedIn {
		now := time.Now()
		at = &now
	}
	return w.id(`INSERT INTO judge (user_id, hackathon_id, name, is_active, checked_in_at) VALUES ($1, $2, $3, true, $4) RETURNING id`, userID, hackathon, name, at)
}

func (w *world) entry(hackathon, title string, participants int) string {
	return w.id(`INSERT INTO judging_entry (hackathon_id, source, title, demo_links, technologies, universities, prize_categories, participant_count)
		VALUES ($1, 'devpost', $2, '{}', '{}', '{}', '{}', $3) RETURNING id`, hackathon, title, participants)
}

func (w *world) member(hackathon, entry, name, email string, userID *string) string {
	return w.id(`INSERT INTO judging_entry_member (hackathon_id, entry_id, name, email, user_id) VALUES ($1, $2, $3, $4, $5) RETURNING id`,
		hackathon, entry, name, email, userID)
}

// seatsOf are the rooms the judge has an open seat in.
func (w *world) seatsOf(judgeID string) []string {
	w.t.Helper()
	rows, err := w.pool.Query(w.t.Context(), `SELECT room_id FROM judging_presence WHERE judge_id = $1 AND left_at IS NULL ORDER BY room_id`, judgeID)
	if err != nil {
		w.t.Fatal(err)
	}
	seats, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		w.t.Fatal(err)
	}
	return seats
}

func (w *world) count(sql string, args ...any) int {
	w.t.Helper()
	var n int
	if err := w.pool.QueryRow(w.t.Context(), sql, args...).Scan(&n); err != nil {
		w.t.Fatal(err)
	}
	return n
}

// ptr is &v.
func ptr[T any](v T) *T { return &v }

// asConnect is errors.As for a *connect.Error.
func asConnect(err error, target **connect.Error) bool { return errors.As(err, target) }
