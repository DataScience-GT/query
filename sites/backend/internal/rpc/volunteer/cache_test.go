// ports: packages/api/src/trpc.ts (the namespace fallback of CACHE_INVALIDATION_MAP for volunteer.*); no TS test
package volunteer_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/DataScience-GT/query/sites/backend/internal/audit"
	"github.com/DataScience-GT/query/sites/backend/internal/auth"
	"github.com/DataScience-GT/query/sites/backend/internal/cache"
	"github.com/DataScience-GT/query/sites/backend/internal/checkin"
	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1/queryv1connect"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/rpctest"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/volunteer"
)

// cached serves the service on a mux with a cache, which rpctest does not give.
func cached(t *testing.T) (*rig, *cache.Cache) {
	t.Helper()
	r := newRig(t)
	c := cache.New(cache.Options{})
	t.Cleanup(c.Close)
	m := rpc.NewMux(rpc.Config{
		Store: auth.NewStore(r.pool),
		Cache: c,
		Authenticate: func(_ context.Context, h http.Header) (*auth.User, error) {
			if id := h.Get("x-test-caller"); id != "" {
				return &auth.User{ID: id, Email: id + "@gatech.edu"}, nil
			}
			return nil, nil
		},
	})
	svc := volunteer.New(r.pool, checkin.New(r.pool, audit.New(r.pool), r.discord), r.discord, r.out, origin)
	if err := m.Register(func(opts ...connect.HandlerOption) (string, http.Handler) {
		return queryv1connect.NewVolunteerServiceHandler(svc, opts...)
	}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(m)
	t.Cleanup(srv.Close)
	r.srv = &rpctest.Server{URL: srv.URL + rpc.Prefix}
	return r, c
}

func TestAWriteEvictsTheVolunteerNamespaceAndAReadDoesNot(t *testing.T) {
	t.Parallel()
	r, c := cached(t)
	h, admin, u := r.edition(t, "namespace"), r.user(t, "admin", "admin"), r.user(t, "volunteer")
	c.Set("volunteer:roster", "kept", time.Minute)
	c.Set("judge:list", "kept", time.Minute)

	r.mine(t, u, h)
	r.list(t, admin, &queryv1.VolunteerServiceListRequest{HackathonId: h})
	if _, ok := cache.Get[string](c, "volunteer:roster"); !ok {
		t.Fatal("a read evicted the namespace")
	}
	r.apply(t, u, h, venue())
	if _, ok := cache.Get[string](c, "volunteer:roster"); ok {
		t.Error("the write left volunteer:* in the cache")
	}
	if _, ok := cache.Get[string](c, "judge:list"); !ok {
		t.Error("the write evicted another namespace")
	}
}
