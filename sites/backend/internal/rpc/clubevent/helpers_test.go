package clubevent_test

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/sites/backend/internal/auth"
	"github.com/DataScience-GT/query/sites/backend/internal/cache"
	"github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1/queryv1connect"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/clubevent"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/rpctest"
	"github.com/DataScience-GT/query/sites/backend/internal/testdb"
)

const (
	hour = time.Hour
	day  = 24 * hour
)

// failureLog collects the error lines of the calls and prints them only if the
// test fails, which is when the reason for an "unexpected error" is wanted.
func failureLog(t *testing.T) io.Writer {
	var mu sync.Mutex
	var log bytes.Buffer
	t.Cleanup(func() {
		if t.Failed() {
			t.Log(log.String())
		}
	})
	return writerFunc(func(p []byte) (int, error) {
		mu.Lock()
		defer mu.Unlock()
		return log.Write(p)
	})
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

// rig is the club event service behind the real mux, over a fresh database. Its
// mux has a cache, which rpctest.Start does not give.
type rig struct {
	pool *pgxpool.Pool
	mux  *rpc.Mux
	url  string
}

func newRig(t *testing.T) *rig {
	t.Helper()
	pool, _ := testdb.New(t)
	c := cache.New(cache.Options{})
	t.Cleanup(c.Close)
	m := rpc.NewMux(rpc.Config{Log: failureLog(t),
		Store: auth.NewStore(pool),
		Cache: c,
		// The header rpctest.As sets.
		Authenticate: func(_ context.Context, h http.Header) (*auth.User, error) {
			id := h.Get("x-test-caller")
			if id == "" {
				return nil, nil
			}
			return &auth.User{ID: id, Email: id + "@gatech.edu"}, nil
		},
	})
	if err := m.Register(func(opts ...connect.HandlerOption) (string, http.Handler) {
		return queryv1connect.NewClubEventServiceHandler(clubevent.New(pool), opts...)
	}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(m)
	t.Cleanup(srv.Close)
	r := &rig{pool: pool, mux: m, url: srv.URL + rpc.Prefix}
	r.user(t, "officer")
	return r
}

// as is a client that calls as the user id, or anonymously when it is empty.
func (r *rig) as(id string) queryv1connect.ClubEventServiceClient {
	var opts []connect.ClientOption
	if id != "" {
		opts = append(opts, rpctest.As(id))
	}
	return queryv1connect.NewClubEventServiceClient(http.DefaultClient, r.url, opts...)
}

func (r *rig) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := r.pool.Exec(t.Context(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func (r *rig) user(t *testing.T, id string) string { return rpctest.User(t, r.pool, id) }

// admin is a user with an admin row of role.
func (r *rig) admin(t *testing.T, id, role string) string {
	t.Helper()
	r.user(t, id)
	rpctest.Admin(t, r.pool, id, role)
	return id
}

// member gives the user a member row that has nine months to run.
func (r *rig) member(t *testing.T, id string, active bool, bootcampTerm *string) string {
	t.Helper()
	r.user(t, id)
	var memberID string
	err := r.pool.QueryRow(t.Context(), `INSERT INTO member (user_id, first_name, last_name, is_active, bootcamp_term, membership_start_date, membership_end_date)
		VALUES ($1, 'Ada', 'Lovelace', $2, $3, now() - interval '90 days', now() + interval '270 days') RETURNING id`, id, active, bootcampTerm).Scan(&memberID)
	if err != nil {
		t.Fatal(err)
	}
	return memberID
}

// seed is an event to insert. The zero value is a club meeting that began just
// now, with its door open and no cap.
type seed struct {
	title, qr    string
	date         time.Time
	closed       bool
	cap          *int
	week         *int
	term         *string
	bootcampOnly bool
	location     *string
}

func ptr[T any](v T) *T { return &v }

// event inserts s, made by the officer, and returns its id and QR code.
func (r *rig) event(t *testing.T, s seed) (id, qr string) {
	t.Helper()
	if s.title == "" {
		s.title = "General Meeting"
	}
	if s.date.IsZero() {
		s.date = time.Now()
	}
	qr = s.qr
	if qr == "" {
		if err := r.pool.QueryRow(t.Context(), `SELECT gen_random_uuid()::text`).Scan(&qr); err != nil {
			t.Fatal(err)
		}
	}
	err := r.pool.QueryRow(t.Context(), `INSERT INTO event (title, event_date, qr_code, check_in_enabled, max_check_ins, bootcamp_week, bootcamp_term, bootcamp_only, location, created_by_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, 'officer') RETURNING id`,
		s.title, s.date, qr, !s.closed, s.cap, s.week, s.term, s.bootcampOnly, s.location).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id, qr
}

// checkIns is how many rows the event has.
func (r *rig) checkIns(t *testing.T, eventID string) int {
	t.Helper()
	var n int
	if err := r.pool.QueryRow(t.Context(), `SELECT count(*) FROM event_check_in WHERE event_id = $1`, eventID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// call posts body to procedure as the user id on the mux directly, with ctx, which
// is how a test counts the queries one call makes (testdb.CountQueries).
func (r *rig) call(ctx context.Context, t *testing.T, procedure, id, body string) *httptest.ResponseRecorder {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rpc.Prefix+procedure, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if id != "" {
		req.Header.Set("x-test-caller", id)
	}
	rec := httptest.NewRecorder()
	r.mux.ServeHTTP(rec, req)
	return rec
}
