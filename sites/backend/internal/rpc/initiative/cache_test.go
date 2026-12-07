// ports: packages/api/src/trpc.ts (CACHE_INVALIDATION_MAP, the initiative entries) and packages/api/src/middleware/cache.ts (clearProjectLeaderCaches); no TS test
package initiative_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/DataScience-GT/query/sites/backend/internal/auth"
	"github.com/DataScience-GT/query/sites/backend/internal/cache"
	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1/queryv1connect"
	"github.com/DataScience-GT/query/sites/backend/internal/mail/mailtest"
	"github.com/DataScience-GT/query/sites/backend/internal/portalctx"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/initiative"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/rpctest"
	"github.com/DataScience-GT/query/sites/backend/internal/testdb"
)

// cached serves the service on a mux with a cache, which rpctest does not give,
// and calls as the user an As client names.
func cached(t *testing.T) (*rig, *cache.Cache) {
	t.Helper()
	pool, _ := testdb.New(t)
	c := cache.New(cache.Options{})
	t.Cleanup(c.Close)
	out := &mailtest.Outbox{}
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
		return queryv1connect.NewInitiativeServiceHandler(initiative.New(pool, out), opts...)
	}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(m)
	t.Cleanup(srv.Close)
	return &rig{pool: pool, srv: &rpctest.Server{URL: srv.URL + rpc.Prefix}, out: out}, c
}

// A leader's decision evicts initiative:*, and a read does not.
func TestWritesEvictTheInitiativeNamespace(t *testing.T) {
	t.Parallel()
	r, c := cached(t)
	r.users(t, "lead", "a")
	r.leader(t, "lead")
	id := r.initiative(t, "lead", "open", 3)
	r.apply(t, id, "a", "pending")
	c.Set("initiative:list:60", "kept", time.Minute)
	c.Set("hackathon:list", "kept", time.Minute)

	if _, err := r.as("lead").ListMine(t.Context(), connect.NewRequest(&queryv1.InitiativeServiceListMineRequest{})); err != nil {
		t.Fatal(err)
	}
	if _, ok := cache.Get[string](c, "initiative:list:60"); !ok {
		t.Fatal("a read evicted the namespace")
	}
	if _, err := r.as("lead").Decide(t.Context(), connect.NewRequest(&queryv1.InitiativeServiceDecideRequest{InitiativeId: id, UserId: "a", Decision: "accepted"})); err != nil {
		t.Fatal(err)
	}
	if _, ok := cache.Get[string](c, "initiative:list:60"); ok {
		t.Error("the decision left initiative:* in the cache")
	}
	if _, ok := cache.Get[string](c, "hackathon:list"); !ok {
		t.Error("the decision evicted another namespace")
	}
}

// The role gate caches for a minute and the sidebar reads the portal context.
// Appointing and revoking clear both, or the change shows up late.
func TestSetLeaderClearsTheGateAndThePortalContext(t *testing.T) {
	t.Parallel()
	r, c := cached(t)
	r.users(t, "m", "super")
	rpctest.Admin(t, r.pool, "super", "super_admin")
	r.leader(t, "m")
	list := func() error {
		_, err := r.as("m").ListMine(t.Context(), connect.NewRequest(&queryv1.InitiativeServiceListMineRequest{}))
		return err
	}
	if err := list(); err != nil {
		t.Fatal(err)
	}
	c.Set(portalctx.Key("m"), "stale", time.Minute)

	if _, err := r.as("super").SetLeader(t.Context(), connect.NewRequest(&queryv1.InitiativeServiceSetLeaderRequest{UserId: "m", IsLeader: false})); err != nil {
		t.Fatal(err)
	}
	// The cached "is a leader" answer is gone, so the revocation shows at once.
	rpctest.Refused(t, "revoked", list(), connect.CodePermissionDenied, notLeader)
	if _, ok := cache.Get[string](c, portalctx.Key("m")); ok {
		t.Error("the portal context survived")
	}
}
