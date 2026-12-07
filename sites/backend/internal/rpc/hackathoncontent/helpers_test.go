package hackathoncontent_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	validate "buf.build/gen/go/bufbuild/protovalidate/protocolbuffers/go/buf/validate"
	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/sites/backend/internal/auth"
	"github.com/DataScience-GT/query/sites/backend/internal/cache"
	"github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1/queryv1connect"
	"github.com/DataScience-GT/query/sites/backend/internal/mail/mailtest"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/hackathoncontent"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/rpctest"
	"github.com/DataScience-GT/query/sites/backend/internal/testdb"
)

// rig is the service behind the real mux, over a fresh database. Unlike
// rpctest.Start, its mux has a cache, so what a read keeps and what a write evicts
// can be seen.
type rig struct {
	pool  *pgxpool.Pool
	cache *cache.Cache
	mail  *mailtest.Outbox
	svc   *hackathoncontent.Service
	url   string

	mu    sync.Mutex
	trips func() int
}

func newRig(t *testing.T) *rig {
	t.Helper()
	pool, _ := testdb.New(t)
	r := &rig{pool: pool, cache: cache.New(cache.Options{}), mail: &mailtest.Outbox{}}
	t.Cleanup(r.cache.Close)
	r.svc = hackathoncontent.New(pool, r.mail)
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
		return queryv1connect.NewHackathonContentServiceHandler(r.svc, opts...)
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
func (r *rig) as(id string) queryv1connect.HackathonContentServiceClient {
	var opts []connect.ClientOption
	if id != "" {
		opts = append(opts, rpctest.As(id))
	}
	return queryv1connect.NewHackathonContentServiceClient(http.DefaultClient, r.url, opts...)
}

// roundTrips is how many database round trips the last call of a client from
// counted made.
func (r *rig) roundTrips() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.trips()
}

// counted is a client that calls as id and has its round trips recorded.
func (r *rig) counted(id string) queryv1connect.HackathonContentServiceClient {
	return queryv1connect.NewHackathonContentServiceClient(http.DefaultClient, r.url, rpctest.As(id),
		connect.WithInterceptors(connect.UnaryInterceptorFunc(func(next connect.UnaryFunc) connect.UnaryFunc {
			return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
				req.Header().Set("x-test-count", "1")
				return next(ctx, req)
			}
		})))
}

// post sends JSON text as the user id, for what a generated client cannot say: a
// key the message does not have.
func (r *rig) post(t *testing.T, procedure, id, body string) (status int, reply map[string]any) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, r.url+procedure, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-test-caller", id)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	reply = map[string]any{}
	if err := json.NewDecoder(res.Body).Decode(&reply); err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, reply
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

func (r *rig) user(t *testing.T, id string) string {
	t.Helper()
	return rpctest.User(t, r.pool, id)
}

func (r *rig) admin(t *testing.T, id, role string) {
	t.Helper()
	r.user(t, id)
	rpctest.Admin(t, r.pool, id, role)
}

// hackathon inserts an edition and returns its id.
func (r *rig) hackathon(t *testing.T, name, status string) string {
	t.Helper()
	return query[string](t, r, `INSERT INTO hackathon (name, status, start_date, end_date) VALUES ($1, $2, now() + interval '10 days', now() + interval '11 days') RETURNING id`, name, status)
}

// hackathon2 is a second, open edition.
func (r *rig) hackathon2(t *testing.T) string {
	t.Helper()
	return r.hackathon(t, "Another", "open")
}

// register gives the user a registration with the status and returns its id.
func (r *rig) register(t *testing.T, hackathonID, userID, status string, teamID *string) string {
	t.Helper()
	return query[string](t, r, `INSERT INTO hackathon_participant (hackathon_id, user_id, registration_status, team_id) VALUES ($1, $2, $3, $4) RETURNING id`, hackathonID, userID, status, teamID)
}

// team inserts a team and returns its id.
func (r *rig) team(t *testing.T, hackathonID, name, captainID string) string {
	t.Helper()
	return query[string](t, r, `INSERT INTO hackathon_team (hackathon_id, name, captain_id) VALUES ($1, $2, $3) RETURNING id`, hackathonID, name, captainID)
}

// project inserts a project, filed by a team or by a solo participant, submitted
// the given time ago, and returns its id.
func (r *rig) project(t *testing.T, hackathonID, name, status string, teamID, participantID *string, age time.Duration) string {
	t.Helper()
	return query[string](t, r, `INSERT INTO hackathon_project (hackathon_id, team_id, submitted_by_id, name, description, status, submitted_at)
		VALUES ($1, $2, $3, $4, 'a description', $5, now() - make_interval(secs => $6)) RETURNING id`,
		hackathonID, teamID, participantID, name, status, age.Seconds())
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
