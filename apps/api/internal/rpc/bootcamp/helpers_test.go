package bootcamp_test

import (
	"net/http"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/apps/api/internal/gen/query/v1/queryv1connect"
	"github.com/DataScience-GT/query/apps/api/internal/membership"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/bootcamp"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/rpctest"
	"github.com/DataScience-GT/query/apps/api/internal/testdb"
)

const day = 24 * time.Hour

// midFall and midSpring are instants inside 2026-fall and 2027-spring.
const (
	midFall   = "2026-09-10T12:00:00-04:00"
	midSpring = "2027-03-01T12:00:00-05:00"
)

// instant reads an RFC 3339 string.
func instant(t *testing.T, s string) time.Time {
	t.Helper()
	v, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// clock is a clock stopped at the instant s.
func clock(t *testing.T, s string) func() time.Time {
	t.Helper()
	now := instant(t, s)
	return func() time.Time { return now }
}

// thisTerm, nextTerm and lastTerm are the bootcamp running, the one staff are
// preparing and one long past.
var (
	thisTerm = membership.CurrentTerm(time.Now())
	nextTerm = membership.NextTerm(thisTerm)
	lastTerm = "1999-fall"
)

// rig is the bootcamp service behind the real mux, over a fresh database.
type rig struct {
	pool *pgxpool.Pool
	srv  *rpctest.Server
	svc  *bootcamp.Service
}

func newRig(t *testing.T) *rig {
	t.Helper()
	pool, _ := testdb.New(t)
	svc := bootcamp.New(pool)
	srv := rpctest.Start(t, pool, func(opts ...connect.HandlerOption) (string, http.Handler) {
		return queryv1connect.NewBootcampServiceHandler(svc, opts...)
	})
	return &rig{pool: pool, srv: srv, svc: svc}
}

// as is a client that calls as the user id, or anonymously when it is empty.
func (r *rig) as(id string) queryv1connect.BootcampServiceClient {
	var opts []connect.ClientOption
	if id != "" {
		opts = append(opts, rpctest.As(id))
	}
	return queryv1connect.NewBootcampServiceClient(http.DefaultClient, r.srv.URL, opts...)
}

func (r *rig) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := r.pool.Exec(t.Context(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func (r *rig) admin(t *testing.T, id, role string) string {
	t.Helper()
	rpctest.User(t, r.pool, id)
	rpctest.Admin(t, r.pool, id, role)
	return id
}

// member is a user with a member row of the given name, enrolled in term (nil: not
// enrolled).
func (r *rig) member(t *testing.T, id, first, last string, term *string) {
	t.Helper()
	rpctest.User(t, r.pool, id)
	r.exec(t, `INSERT INTO member (user_id, first_name, last_name, school, bootcamp_term, membership_start_date, membership_end_date)
		VALUES ($1, $2, $3, 'Georgia Tech', $4, now() - interval '90 days', now() + interval '270 days')`, id, first, last, term)
}

// workshop inserts a workshop of week in term and returns its id.
func (r *rig) workshop(t *testing.T, term string, week int, title string, published bool) string {
	t.Helper()
	var id string
	err := r.pool.QueryRow(t.Context(), `INSERT INTO bootcamp_workshop (term, week, title, is_published) VALUES ($1, $2, $3, $4) RETURNING id`, term, week, title, published).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// session inserts a bootcamp session of week in term, dated d, and returns its id.
func (r *rig) session(t *testing.T, term string, week int, title string, d time.Time) string {
	t.Helper()
	r.exec(t, `INSERT INTO "user" (id, email) VALUES ('officer', 'officer@gatech.edu') ON CONFLICT DO NOTHING`)
	var id string
	err := r.pool.QueryRow(t.Context(), `INSERT INTO event (title, event_date, qr_code, created_by_id, bootcamp_week, bootcamp_term, bootcamp_only, location)
		VALUES ($1, $2, gen_random_uuid()::text, 'officer', $3, $4, true, 'Klaus 1443') RETURNING id`, title, d, week, term).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}
