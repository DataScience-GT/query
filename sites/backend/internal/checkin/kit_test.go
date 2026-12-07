package checkin_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/sites/backend/internal/audit"
	"github.com/DataScience-GT/query/sites/backend/internal/checkin"
	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	"github.com/DataScience-GT/query/sites/backend/internal/discord"
	"github.com/DataScience-GT/query/sites/backend/internal/points"
	"github.com/DataScience-GT/query/sites/backend/internal/testdb"
)

// kit seeds one test's database. Its desk has Discord off.
type kit struct {
	t         *testing.T
	pool      *pgxpool.Pool
	desk      *checkin.Desk
	hackathon string
	other     string
}

func newKit(t *testing.T) *kit {
	t.Helper()
	pool, _ := testdb.New(t)
	// The first audit row starts a prune in the background; let it finish before
	// the pool goes (cleanups run last in, first out).
	t.Cleanup(func() { time.Sleep(50 * time.Millisecond) })
	k := &kit{t: t, pool: pool, desk: checkin.New(pool, audit.New(pool), discord.New(pool, discord.Options{}))}
	k.hackathon, k.other = k.newHackathon(), k.newHackathon()
	return k
}

var counter atomic.Int64

func (k *kit) exec(sql string, args ...any) {
	k.t.Helper()
	if _, err := k.pool.Exec(context.Background(), sql, args...); err != nil {
		k.t.Fatalf("%s: %v", sql, err)
	}
}

func queryOne[T any](k *kit, sql string, args ...any) T {
	k.t.Helper()
	var v T
	if err := k.pool.QueryRow(context.Background(), sql, args...).Scan(&v); err != nil {
		k.t.Fatalf("%s: %v", sql, err)
	}
	return v
}

func (k *kit) count(sql string, args ...any) int { return queryOne[int](k, sql, args...) }

func (k *kit) newHackathon() string {
	k.t.Helper()
	return queryOne[string](k, `INSERT INTO hackathon (name, start_date, end_date) VALUES ($1, now(), now() + interval '2 days') RETURNING id`,
		fmt.Sprintf("Edition %d", counter.Add(1)))
}

// userNamed is an account with the account name given, or none for "".
func (k *kit) userNamed(tag, name string) string {
	k.t.Helper()
	id := fmt.Sprintf("ck-%s-%d", tag, counter.Add(1))
	k.exec(`INSERT INTO "user" (id, email, name) VALUES ($1, $2, NULLIF($3, ''))`, id, id+"@example.test", name)
	return id
}

func (k *kit) user(tag string) string { return k.userNamed(tag, "User "+tag) }

// holder is an account that holds the role.
func (k *kit) holder(tag, role string) string {
	k.t.Helper()
	id := k.user(tag)
	k.exec(`INSERT INTO admin (user_id, role) VALUES ($1, $2)`, id, role)
	return id
}

// judge is a roster row of the edition, active or not, with the roster name given
// (none for "") and an account of the account name given.
func (k *kit) judge(hackathon, tag, rosterName, accountName string, active bool) (judgeID, userID string) {
	k.t.Helper()
	userID = k.userNamed(tag, accountName)
	judgeID = queryOne[string](k, `INSERT INTO judge (user_id, hackathon_id, name, is_active) VALUES ($1, $2, NULLIF($3, ''), $4) RETURNING id`, userID, hackathon, rosterName, active)
	return judgeID, userID
}

// application is a volunteer application of a fresh account with the name given.
func (k *kit) application(hackathon, tag, name, status string) (appID, userID string) {
	k.t.Helper()
	userID = k.userNamed(tag, name)
	return k.applicationOf(hackathon, userID, status), userID
}

func (k *kit) applicationOf(hackathon, userID, status string) string {
	k.t.Helper()
	return queryOne[string](k, `INSERT INTO hackathon_volunteer_application (user_id, hackathon_id, status, mode, answers) VALUES ($1, $2, $3, 'in_person', '{"mode":"in_person"}') RETURNING id`, userID, hackathon, status)
}

type stamp struct {
	At *time.Time
	By *string
}

func (k *kit) judgeStamp(id string) stamp {
	k.t.Helper()
	var s stamp
	if err := k.pool.QueryRow(context.Background(), `SELECT checked_in_at, checked_in_by_id FROM judge WHERE id = $1`, id).Scan(&s.At, &s.By); err != nil {
		k.t.Fatal(err)
	}
	return s
}

func (k *kit) applicationStamp(id string) stamp {
	k.t.Helper()
	var s stamp
	if err := k.pool.QueryRow(context.Background(), `SELECT checked_in_at, checked_in_by_id FROM hackathon_volunteer_application WHERE id = $1`, id).Scan(&s.At, &s.By); err != nil {
		k.t.Fatal(err)
	}
	return s
}

// checkedInAt marks an application as seen at the desk, bypassing the rules.
func (k *kit) seen(applicationID, by string) {
	k.t.Helper()
	k.exec(`UPDATE hackathon_volunteer_application SET checked_in_at = now(), checked_in_by_id = $2 WHERE id = $1`, applicationID, by)
}

// logged is an audit row.
type logged struct {
	UserID   *string
	Metadata map[string]any
}

func (k *kit) audit(action, resourceID string) []logged {
	k.t.Helper()
	rows, err := k.pool.Query(context.Background(), `SELECT user_id, metadata FROM audit_logs WHERE action = $1 AND resource_id = $2 ORDER BY created_at, id`, action, resourceID)
	if err != nil {
		k.t.Fatal(err)
	}
	defer rows.Close()
	var out []logged
	for rows.Next() {
		var l logged
		var raw []byte
		if err := rows.Scan(&l.UserID, &raw); err != nil {
			k.t.Fatal(err)
		}
		if err := json.Unmarshal(raw, &l.Metadata); err != nil {
			k.t.Fatal(err)
		}
		out = append(out, l)
	}
	return out
}

func ptr[T any](v T) *T { return &v }

func code(err error) connect.Code {
	if err == nil {
		return 0
	}
	return connect.CodeOf(err)
}

func message(err error) string {
	var ce *connect.Error
	if errors.As(err, &ce) {
		return ce.Message()
	}
	return ""
}

// refused fails the test unless err is a refusal with the code and the text.
func refused(t *testing.T, err error, c connect.Code, msg string) {
	t.Helper()
	if code(err) != c || message(err) != msg {
		t.Errorf("got %v (%v), want %v %q", err, code(err), c, msg)
	}
}

func scan(id string) checkin.Actor { return checkin.Actor{ID: id, Role: "admin"} }

// results runs n calls at once and returns what each returned.
func results(n int, call func(i int) error) []error {
	out := make([]error, n)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range n {
		wg.Go(func() { <-start; out[i] = call(i) })
	}
	close(start)
	wg.Wait()
	return out
}

// beforeQuery runs a hook ahead of the nth QueryRow the code under test makes
// (from 1), as if another request had committed in between.
type beforeQuery struct {
	points.Conn
	n     int
	hooks map[int]func()
}

func (b *beforeQuery) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	b.n++
	if hook := b.hooks[b.n]; hook != nil {
		hook()
	}
	return b.Conn.QueryRow(ctx, sql, args...)
}

var _ dbq.DBTX = (*beforeQuery)(nil)
