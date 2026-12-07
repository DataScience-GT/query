// ports: none, the database the store tests run against
package grade_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/sites/backend/internal/judging"
	"github.com/DataScience-GT/query/sites/backend/internal/testdb"
)

// world is a test database with one edition, judging open, and the rows a test needs,
// made one at a time.
type world struct {
	t    *testing.T
	pool *pgxpool.Pool
	hack string
}

var counter atomic.Int64

func newWorld(t *testing.T) *world {
	t.Helper()
	pool, _ := testdb.New(t)
	w := &world{t: t, pool: pool}
	w.hack = w.id(`INSERT INTO hackathon (name, start_date, end_date) VALUES ($1, now() + interval '1 day', now() + interval '2 days') RETURNING id`,
		fmt.Sprintf("Edition %d", counter.Add(1)))
	w.exec(`INSERT INTO judging_config (hackathon_id, state) VALUES ($1, 'open')`, w.hack)
	return w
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

func (w *world) user(id string) string {
	w.exec(`INSERT INTO "user" (id, email, name) VALUES ($1, $2, $1)`, id, id+"@example.test")
	return id
}

func (w *world) challenge(label, mode string, general bool, parent *string) string {
	return w.id(`INSERT INTO judging_challenge (hackathon_id, label, mode, is_general, is_group, parent_id) VALUES ($1, $2, $3, $4, false, $5) RETURNING id`,
		w.hack, label, mode, general, parent)
}

func (w *world) entry(title string, challenges ...string) string {
	id := w.id(`INSERT INTO judging_entry (hackathon_id, source, title, demo_links, technologies, universities, prize_categories)
		VALUES ($1, 'devpost', $2, '{}', '{}', '{}', '{}') RETURNING id`, w.hack, title)
	for _, c := range challenges {
		w.enter(id, c)
	}
	return id
}

func (w *world) enter(entry, challenge string) {
	w.exec(`INSERT INTO judging_entry_challenge (entry_id, challenge_id, hackathon_id) VALUES ($1, $2, $3)`, entry, challenge, w.hack)
}

func (w *world) judge(kind, name string) string {
	return w.id(`INSERT INTO judging_judge (hackathon_id, kind, display_name) VALUES ($1, $2, $3) RETURNING id`, w.hack, kind, name)
}

func (w *world) rubric(kind, label string, required bool, guestVisibility *string, order int) string {
	return w.id(`INSERT INTO judging_rubric_item (hackathon_id, kind, label, required, guest_visibility, display_order) VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`,
		w.hack, kind, label, required, guestVisibility, order)
}

func (w *world) schedule(setup, judging int) string {
	return w.id(`INSERT INTO judging_schedule (hackathon_id, window_start, window_end, setup_minutes, judging_minutes)
		VALUES ($1, now() - interval '30 days', now() + interval '30 days', $2, $3) RETURNING id`, w.hack, setup, judging)
}

func (w *world) room(challenge, name string) string {
	return w.id(`INSERT INTO judging_room (hackathon_id, challenge_id, name) VALUES ($1, $2, $3) RETURNING id`, w.hack, challenge, name)
}

func (w *world) appointment(schedule, entry, challenge, room string, startsAt, deadlineAt time.Time, assigned *string) string {
	return w.id(`INSERT INTO judging_appointment (schedule_id, hackathon_id, entry_id, challenge_id, room_id, starts_at, deadline_at, ends_at, assigned_judge_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $7, $8) RETURNING id`, schedule, w.hack, entry, challenge, room, startsAt, deadlineAt, assigned)
}

func (w *world) sit(judge, room string) {
	w.exec(`INSERT INTO judging_presence (judge_id, room_id, hackathon_id) VALUES ($1, $2, $3)`, judge, room, w.hack)
}

// draftOf is an unsubmitted draft. ratings and responses are jsonb text.
type draftOf struct {
	judge, entry, challenge string
	appointment             *string
	ratings, responses      string
	deadline                *time.Time
	revision                int
	updatedAt               time.Time
}

func (w *world) draft(d draftOf) string {
	if d.ratings == "" {
		d.ratings = "{}"
	}
	if d.responses == "" {
		d.responses = "{}"
	}
	if d.updatedAt.IsZero() {
		d.updatedAt = time.Now()
	}
	return w.id(`INSERT INTO judging_evaluation_draft (hackathon_id, judge_id, entry_id, challenge_id, appointment_id, ratings, responses, deadline_at, revision, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6::jsonb, $7::jsonb, $8, $9, $10) RETURNING id`,
		w.hack, d.judge, d.entry, d.challenge, d.appointment, d.ratings, d.responses, d.deadline, d.revision, d.updatedAt)
}

func (w *world) evaluation(judge, entry, challenge string) string {
	return w.id(`INSERT INTO judging_evaluation (hackathon_id, judge_id, entry_id, challenge_id) VALUES ($1, $2, $3, $4) RETURNING id`,
		w.hack, judge, entry, challenge)
}

func (w *world) rate(evaluation, item string, value int) {
	w.exec(`INSERT INTO judging_evaluation_rating (evaluation_id, item_id, value) VALUES ($1, $2, $3)`, evaluation, item, value)
}

// statement is one SQL statement a recorded transaction ran.
type statement struct {
	sql  string
	args []any
}

// recorder keeps every statement run through the transactions of a recordingDB, in
// order, as the TypeScript tests kept the events of their fake database.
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

// recordingTx is a transaction that records what runs in it.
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
