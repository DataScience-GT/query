package member_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	validate "buf.build/gen/go/bufbuild/protovalidate/protocolbuffers/go/buf/validate"
	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/sites/backend/internal/audit"
	"github.com/DataScience-GT/query/sites/backend/internal/auth"
	"github.com/DataScience-GT/query/sites/backend/internal/cache"
	"github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1/queryv1connect"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/member"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/rpctest"
	"github.com/DataScience-GT/query/sites/backend/internal/testdb"
)

const day = 24 * time.Hour

// rig is the member service behind the real mux, over a fresh database.
type rig struct {
	pool *pgxpool.Pool
	srv  *rpctest.Server
	// cache is what the mux caches through, or nil for a rig that caches nothing.
	cache *cache.Cache
}

// newRig serves the service on a mux with no cache, so every read is a fresh one.
func newRig(t *testing.T) *rig {
	t.Helper()
	return start(t, nil)
}

// newCachedRig serves the service on a mux with a cache, which rpctest does not
// give.
func newCachedRig(t *testing.T) *rig {
	t.Helper()
	c := cache.New(cache.Options{})
	t.Cleanup(c.Close)
	return start(t, c)
}

func start(t *testing.T, c *cache.Cache) *rig {
	t.Helper()
	pool, _ := testdb.New(t)
	m := rpc.NewMux(rpc.Config{
		Store: auth.NewStore(pool),
		Cache: c,
		Authenticate: func(_ context.Context, h http.Header) (*auth.User, error) {
			if id := h.Get("x-test-caller"); id != "" {
				return &auth.User{ID: id, Email: id + "@gatech.edu"}, nil
			}
			return nil, nil
		},
	})
	if err := m.Register(func(opts ...connect.HandlerOption) (string, http.Handler) {
		return queryv1connect.NewMemberServiceHandler(member.New(pool, audit.New(pool)), opts...)
	}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(m)
	t.Cleanup(srv.Close)
	return &rig{pool: pool, srv: &rpctest.Server{URL: srv.URL + rpc.Prefix}, cache: c}
}

// as is a client that calls as the user id, or anonymously when it is empty.
func (r *rig) as(id string) queryv1connect.MemberServiceClient {
	var opts []connect.ClientOption
	if id != "" {
		opts = append(opts, rpctest.As(id))
	}
	return queryv1connect.NewMemberServiceClient(http.DefaultClient, r.srv.URL, opts...)
}

func (r *rig) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := r.pool.Exec(t.Context(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func (r *rig) scan(t *testing.T, sql string, args ...any) func(dest ...any) {
	t.Helper()
	return func(dest ...any) {
		t.Helper()
		if err := r.pool.QueryRow(t.Context(), sql, args...).Scan(dest...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
}

func (r *rig) count(t *testing.T, sql string, args ...any) int {
	t.Helper()
	var n int
	r.scan(t, sql, args...)(&n)
	return n
}

// users makes users with these ids, whose email is "<id>@gatech.edu".
func (r *rig) users(t *testing.T, ids ...string) {
	t.Helper()
	for _, id := range ids {
		rpctest.User(t, r.pool, id)
	}
}

// staff makes the user an admin of that role.
func (r *rig) staff(t *testing.T, id, role string) {
	t.Helper()
	r.users(t, id)
	rpctest.Admin(t, r.pool, id, role)
}

// member gives the user a member row, active or not, whose term ends at end, or has
// no end when end is nil.
func (r *rig) member(t *testing.T, id string, active bool, end *time.Time) {
	t.Helper()
	r.exec(t, `INSERT INTO member (user_id, first_name, last_name, is_active, membership_start_date, membership_end_date)
		VALUES ($1, 'Ada', 'Lovelace', $2, now() - interval '1 year', $3)`, id, active, end)
}

// in is a term that ends d from now, in the whole milliseconds a JavaScript Date
// holds.
func in(d time.Duration) *time.Time {
	t := time.Now().Add(d).UTC().Truncate(time.Millisecond)
	return &t
}

// violations are the messages of the buf.validate.Violations detail of err, in
// order: what the client reads for a request that broke a rule.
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

// invalid fails the test unless err is an invalid-argument error one of whose
// violations says want.
func invalid(t *testing.T, what string, err error, want string) {
	t.Helper()
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("%s: got %v, want invalid argument", what, err)
		return
	}
	for _, got := range violations(err) {
		if got == want {
			return
		}
	}
	t.Errorf("%s: violations %q, want %q", what, violations(err), want)
}

// rejected fails the test unless err is an invalid-argument error, whatever it says.
func rejected(t *testing.T, what string, err error) {
	t.Helper()
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("%s: got %v, want invalid argument", what, err)
	}
}
