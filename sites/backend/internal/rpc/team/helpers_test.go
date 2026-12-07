package team_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	validate "buf.build/gen/go/bufbuild/protovalidate/protocolbuffers/go/buf/validate"
	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/sites/backend/internal/auth"
	"github.com/DataScience-GT/query/sites/backend/internal/cache"
	"github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1/queryv1connect"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/rpctest"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/team"
	"github.com/DataScience-GT/query/sites/backend/internal/testdb"
)

const (
	hour = time.Hour
	ms   = time.Millisecond
)

// rig is the service behind the real mux, over a fresh database, with a clock the
// test holds still. Unlike rpctest.Start, its mux has a cache, so what a read keeps
// and what a write evicts can be seen.
type rig struct {
	pool  *pgxpool.Pool
	cache *cache.Cache
	url   string
	// now is the time the service reads.
	now time.Time

	mu    sync.Mutex
	trips func() int
}

func newRig(t *testing.T) *rig {
	t.Helper()
	pool, _ := testdb.New(t)
	r := &rig{pool: pool, cache: cache.New(cache.Options{}), now: time.Now().UTC().Truncate(ms)}
	t.Cleanup(r.cache.Close)
	svc := team.New(pool)
	svc.SetClock(func() time.Time { return r.now })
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
		return queryv1connect.NewTeamServiceHandler(svc, opts...)
	}); err != nil {
		t.Fatal(err)
	}
	// A call that asks to be counted has its database round trips recorded.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Header.Get("x-test-count") != "" {
			ctx, trips := testdb.CountQueries(req.Context())
			r.mu.Lock()
			r.trips = trips
			r.mu.Unlock()
			req = req.WithContext(ctx)
		}
		m.ServeHTTP(w, req)
	}))
	t.Cleanup(srv.Close)
	r.url = srv.URL + rpc.Prefix
	return r
}

// as is a client that calls as the user id, or anonymously when it is empty.
func (r *rig) as(id string) queryv1connect.TeamServiceClient {
	var opts []connect.ClientOption
	if id != "" {
		opts = append(opts, rpctest.As(id))
	}
	return queryv1connect.NewTeamServiceClient(http.DefaultClient, r.url, opts...)
}

// counted is a client that calls as id and has its round trips recorded.
func (r *rig) counted(id string) queryv1connect.TeamServiceClient {
	return queryv1connect.NewTeamServiceClient(http.DefaultClient, r.url, rpctest.As(id),
		connect.WithInterceptors(connect.UnaryInterceptorFunc(func(next connect.UnaryFunc) connect.UnaryFunc {
			return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
				req.Header().Set("x-test-count", "1")
				return next(ctx, req)
			}
		})))
}

// roundTrips is how many database round trips the last call of a counted client made.
func (r *rig) roundTrips() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.trips()
}

func (r *rig) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := r.pool.Exec(t.Context(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

// query runs sql for the single value it returns.
func query[T any](t *testing.T, r *rig, sql string, args ...any) T {
	t.Helper()
	var v T
	if err := r.pool.QueryRow(t.Context(), sql, args...).Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

// user makes the account, if there is not one yet. Its email is "<id>@gatech.edu",
// as the mux's callers have.
func (r *rig) user(t *testing.T, id string) {
	t.Helper()
	r.exec(t, `INSERT INTO "user" (id, email) VALUES ($1, $2) ON CONFLICT DO NOTHING`, id, id+"@gatech.edu")
}

// edition inserts an open edition whose hacking started offset ago, which is negative
// before kickoff, and returns its id.
func (r *rig) edition(t *testing.T, name string, offset time.Duration) string {
	t.Helper()
	start := r.now.Add(-offset)
	return query[string](t, r, `INSERT INTO hackathon (name, status, start_date, end_date, hacking_start_time, tracks, challenges)
		VALUES ($1, 'open', $2, $3, $2, '{Health,Climate}', '{Best Data}') RETURNING id`, name, start, start.Add(48*hour))
}

// at moves the clock to offset after the hacking started in edition.
func (r *rig) at(t *testing.T, edition string, offset time.Duration) {
	t.Helper()
	r.now = query[time.Time](t, r, `SELECT hacking_start_time FROM hackathon WHERE id = $1`, edition).Add(offset)
}

// register gives the user a registration with the status and returns its id.
func (r *rig) register(t *testing.T, edition, userID, status string) string {
	t.Helper()
	r.user(t, userID)
	return query[string](t, r, `INSERT INTO hackathon_participant (hackathon_id, user_id, registration_status) VALUES ($1, $2, $3) RETURNING id`, edition, userID, status)
}

// seat puts a registration on a team.
func (r *rig) seat(t *testing.T, participantID, teamID string) {
	t.Helper()
	r.exec(t, `UPDATE hackathon_participant SET team_id = $2 WHERE id = $1`, participantID, teamID)
}

// team inserts a team and returns its id.
func (r *rig) team(t *testing.T, edition, name, captain string) string {
	t.Helper()
	return query[string](t, r, `INSERT INTO hackathon_team (hackathon_id, name, captain_id) VALUES ($1, $2, $3) RETURNING id`, edition, name, captain)
}

// cacheHas reports whether the cache holds key.
func (r *rig) cacheHas(key string) (any, bool) { return cache.Get[any](r.cache, key) }

func ptr[T any](v T) *T { return &v }

// violations are the messages of the buf.validate.Violations detail of err.
func violations(err error) []string {
	var ce *connect.Error
	if !errors.As(err, &ce) {
		return nil
	}
	var messages []string
	for _, d := range ce.Details() {
		if v, err := d.Value(); err == nil {
			if vs, ok := v.(*validate.Violations); ok {
				for _, violation := range vs.GetViolations() {
					messages = append(messages, violation.GetMessage())
				}
			}
		}
	}
	return messages
}

// invalid fails the test unless err is an InvalidArgument whose violations are
// exactly want.
func invalid(t *testing.T, what string, err error, want ...string) {
	t.Helper()
	if connect.CodeOf(err) != connect.CodeInvalidArgument || !slices.Equal(violations(err), want) {
		t.Errorf("%s: got %v with violations %q, want invalid_argument with %q", what, err, violations(err), want)
	}
}
