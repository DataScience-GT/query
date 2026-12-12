// ports: none, the helpers of the tests in this package
package judgingresults_test

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/sites/backend/internal/auth"
	"github.com/DataScience-GT/query/sites/backend/internal/cache"
	"github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1/queryv1connect"
	"github.com/DataScience-GT/query/sites/backend/internal/mail/mailtest"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/judgingresults"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/rpctest"
	"github.com/DataScience-GT/query/sites/backend/internal/testdb"
)

var update = flag.Bool("update", false, "rewrite testdata/access.golden")

// rig is the service behind the real mux, over a fresh database. Unlike rpctest.Start
// its mux has a cache, so what a read keeps and what a write evicts can be seen.
type rig struct {
	t      *testing.T
	pool   *pgxpool.Pool
	cache  *cache.Cache
	outbox *mailtest.Outbox
	svc    *judgingresults.Service
	url    string
}

// clock is the instant every call of a test reads as now.
var clock = time.Date(2027, 2, 6, 18, 0, 0, 123_000_000, time.UTC)

func newRig(t *testing.T) *rig {
	t.Helper()
	pool, _ := testdb.New(t)
	r := &rig{t: t, pool: pool, cache: cache.New(cache.Options{}), outbox: &mailtest.Outbox{}}
	t.Cleanup(r.cache.Close)
	env := map[string]string{"AUTH_URL": "https://portal.example.test/"}
	r.svc = judgingresults.New(pool, r.outbox, func(k string) string { return env[k] })
	r.svc.SetClock(func() time.Time { return clock })
	m := rpc.NewMux(rpc.Config{
		Store: auth.NewStore(pool),
		Cache: r.cache,
		Authenticate: func(_ context.Context, h http.Header) (*auth.User, error) {
			id := h.Get("x-test-caller")
			if id == "" {
				return nil, nil
			}
			return &auth.User{ID: id, Email: id + "@gatech.edu"}, nil
		},
	})
	if err := m.Register(func(opts ...connect.HandlerOption) (string, http.Handler) {
		return queryv1connect.NewJudgingResultsServiceHandler(r.svc, opts...)
	}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(m)
	t.Cleanup(srv.Close)
	r.url = srv.URL + rpc.Prefix
	return r
}

// as is a client that calls as the user, or anonymously when it is empty.
func (r *rig) as(user string) queryv1connect.JudgingResultsServiceClient {
	var opts []connect.ClientOption
	if user != "" {
		opts = append(opts, rpctest.As(user))
	}
	return queryv1connect.NewJudgingResultsServiceClient(http.DefaultClient, r.url, opts...)
}

// organiser is a user with an admin row.
func (r *rig) organiser(id string) queryv1connect.JudgingResultsServiceClient {
	return r.staff(id, "admin")
}

func (r *rig) staff(id, role string) queryv1connect.JudgingResultsServiceClient {
	r.t.Helper()
	rpctest.User(r.t, r.pool, id)
	rpctest.Admin(r.t, r.pool, id, role)
	return r.as(id)
}

func (r *rig) exec(sql string, args ...any) {
	r.t.Helper()
	if _, err := r.pool.Exec(r.t.Context(), sql, args...); err != nil {
		r.t.Fatalf("%s: %v", sql, err)
	}
}

// id runs an INSERT ... RETURNING id.
func (r *rig) id(sql string, args ...any) string { return one[string](r, sql, args...) }

func one[T any](r *rig, sql string, args ...any) T {
	r.t.Helper()
	var v T
	if err := r.pool.QueryRow(r.t.Context(), sql, args...).Scan(&v); err != nil {
		r.t.Fatalf("%s: %v", sql, err)
	}
	return v
}

func (r *rig) count(sql string, args ...any) int { return one[int](r, sql, args...) }

// audited is one audit row.
type audited struct {
	userID, resourceID, severity string
	metadata                     map[string]any
}

// audits are the audit rows of an action, newest last.
func (r *rig) audits(action string) []audited {
	r.t.Helper()
	rows, err := r.pool.Query(r.t.Context(), `SELECT coalesce(user_id, ''), coalesce(resource_id, ''), severity::text, metadata FROM audit_logs WHERE action = $1 ORDER BY created_at, id`, action)
	if err != nil {
		r.t.Fatal(err)
	}
	defer rows.Close()
	var out []audited
	for rows.Next() {
		var a audited
		if err := rows.Scan(&a.userID, &a.resourceID, &a.severity, &a.metadata); err != nil {
			r.t.Fatal(err)
		}
		out = append(out, a)
	}
	return out
}

func (r *rig) hackathon(name string) string {
	start := time.Now().Add(24 * time.Hour)
	return r.id(`INSERT INTO hackathon (name, start_date, end_date, hacking_start_time) VALUES ($1, $2, $3, $2) RETURNING id`, name, start, start.Add(48*time.Hour))
}

func (r *rig) challenge(hackathon, label string, order int) string {
	return r.id(`INSERT INTO judging_challenge (hackathon_id, label, display_order) VALUES ($1, $2, $3) RETURNING id`, hackathon, label, order)
}

func (r *rig) entry(hackathon, title string) string {
	return r.id(`INSERT INTO judging_entry (hackathon_id, source, title, demo_links, technologies, universities, prize_categories, participant_count)
		VALUES ($1, 'devpost', $2, '{}', '{}', '{}', '{}', 1) RETURNING id`, hackathon, title)
}

func (r *rig) ratingItem(hackathon, label string, order int) string {
	return r.id(`INSERT INTO judging_rubric_item (hackathon_id, kind, label, display_order, required) VALUES ($1, 'rating', $2, $3, true) RETURNING id`, hackathon, label, order)
}

func (r *rig) responseItem(hackathon, label string, order int) string {
	return r.id(`INSERT INTO judging_rubric_item (hackathon_id, kind, label, display_order, required, member_visibility, guest_visibility) VALUES ($1, 'response', $2, $3, false, 'public', 'public') RETURNING id`, hackathon, label, order)
}

// judge is a guest judge, who needs no account.
func (r *rig) judge(hackathon, name string) string {
	return r.id(`INSERT INTO judging_judge (hackathon_id, kind, display_name) VALUES ($1, 'guest', $2) RETURNING id`, hackathon, name)
}

// evaluation is a judge's evaluation of an entry in a challenge, holding the ratings
// given by rubric item id.
func (r *rig) evaluation(hackathon, judge, entry, challenge string, appointment *string, ratings map[string]int) string {
	id := r.id(`INSERT INTO judging_evaluation (hackathon_id, judge_id, entry_id, challenge_id, appointment_id, is_complete, revision) VALUES ($1, $2, $3, $4, $5, true, 1) RETURNING id`,
		hackathon, judge, entry, challenge, appointment)
	for item, value := range ratings {
		r.exec(`INSERT INTO judging_evaluation_rating (evaluation_id, item_id, value) VALUES ($1, $2, $3)`, id, item, value)
	}
	return id
}

// refused asserts err is the Connect error with code and message.
func refused(t *testing.T, what string, err error, code connect.Code, message string) {
	t.Helper()
	rpctest.Refused(t, what, err, code, message)
}

func code(err error) connect.Code {
	if err == nil {
		return 0
	}
	return connect.CodeOf(err)
}

func uuidOf(n int) string { return fmt.Sprintf("%08x-0000-4000-8000-000000000000", n) }

func ptr[T any](v T) *T { return &v }

func writeGolden(t *testing.T, path, got string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(got), 0o600); err != nil {
		t.Fatal(err)
	}
}
