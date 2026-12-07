// ports: none, new in the Go backend
package main

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/DataScience-GT/query/sites/backend/internal/db"
	"github.com/DataScience-GT/query/sites/backend/internal/testdb"
)

func init() { gin.SetMode(gin.TestMode) }

func serve(t *testing.T, checkDB func(context.Context) error, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	newEngine(checkDB).ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), method, path, nil))
	return rec
}

func TestHealthzAnswersGetAndHead(t *testing.T) {
	t.Parallel()
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		rec := serve(t, func(context.Context) error { return errors.New("not asked") }, method, "/healthz")
		if rec.Code != http.StatusOK {
			t.Errorf("%s /healthz = %d, want 200", method, rec.Code)
		}
		// A recorder keeps the body of a HEAD, which a server would drop.
		if method == http.MethodGet && rec.Body.String() != "ok" {
			t.Errorf("GET /healthz body = %q, want ok", rec.Body.String())
		}
	}
}

func TestHealthzIsPickyAboutMethodAndPath(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		method, path string
		want         int
	}{
		{http.MethodPost, "/healthz", http.StatusMethodNotAllowed},
		{http.MethodPost, "/healthz/db", http.StatusMethodNotAllowed},
		{http.MethodGet, "/healthz/", http.StatusNotFound},
		{http.MethodGet, "/nope", http.StatusNotFound},
	} {
		if rec := serve(t, nil, c.method, c.path); rec.Code != c.want {
			t.Errorf("%s %s = %d, want %d", c.method, c.path, rec.Code, c.want)
		}
	}
}

func TestHealthzDBFollowsTheProbe(t *testing.T) {
	t.Parallel()
	rec := serve(t, func(context.Context) error { return nil }, http.MethodGet, "/healthz/db")
	if rec.Code != http.StatusOK || rec.Body.String() != "ok" {
		t.Errorf("a healthy database = %d %q, want 200 ok", rec.Code, rec.Body.String())
	}
	rec = serve(t, func(context.Context) error { return errors.New("dial tcp 10.0.0.9:5432: connect: refused") }, http.MethodGet, "/healthz/db")
	if rec.Code != http.StatusServiceUnavailable || strings.Contains(rec.Body.String(), "10.0.0.9") {
		t.Errorf("a down database = %d %q, want 503 without the cause", rec.Code, rec.Body.String())
	}
}

func TestHealthzDBOnARealDatabase(t *testing.T) {
	t.Parallel()
	pool, _ := testdb.New(t)
	rec := serve(t, func(ctx context.Context) error { return db.Check(ctx, pool, dbTimeout) }, http.MethodGet, "/healthz/db")
	if rec.Code != http.StatusOK {
		t.Errorf("/healthz/db = %d, want 200", rec.Code)
	}
}

func TestProbeRunsOncePerTTL(t *testing.T) {
	t.Parallel()
	var runs atomic.Int32
	now := time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC)
	p := &probe{
		run: func(context.Context) error { runs.Add(1); return nil },
		ttl: 15 * time.Second,
		now: func() time.Time { return now },
	}
	for range 5 {
		if err := p.check(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if got := runs.Load(); got != 1 {
		t.Errorf("five checks ran the probe %d times, want 1", got)
	}
	now = now.Add(14 * time.Second)
	_ = p.check(t.Context())
	if got := runs.Load(); got != 1 {
		t.Errorf("a check 14 s later ran the probe %d times, want 1", got)
	}
	now = now.Add(time.Second)
	_ = p.check(t.Context())
	if got := runs.Load(); got != 2 {
		t.Errorf("a check 15 s later ran the probe %d times, want 2", got)
	}
}

func TestProbeCachesAFailureToo(t *testing.T) {
	t.Parallel()
	var runs atomic.Int32
	down := errors.New("down")
	p := &probe{
		run: func(context.Context) error { runs.Add(1); return down },
		ttl: 15 * time.Second,
		now: time.Now,
	}
	for range 3 {
		if err := p.check(t.Context()); !errors.Is(err, down) {
			t.Fatalf("check = %v, want %v", err, down)
		}
	}
	if got := runs.Load(); got != 1 {
		t.Errorf("three checks of a down database ran the probe %d times, want 1", got)
	}
}

// A caller that hangs up must not cancel the probe everyone else waits on, and
// so must not leave a failure behind for the next ttl.
func TestProbeSurvivesItsCallerHangingUp(t *testing.T) {
	t.Parallel()
	p := &probe{
		run: func(ctx context.Context) error { return ctx.Err() },
		ttl: 15 * time.Second,
		now: time.Now,
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := p.check(ctx); err != nil {
		t.Errorf("a probe started by a caller that hung up = %v, want it to run on its own", err)
	}
}

func TestRunServesUntilItsContextEnds(t *testing.T) {
	t.Parallel()
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- run(ctx, ln, newEngine(func(context.Context) error { return nil })) }()

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+ln.Addr().String()+"/healthz", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "ok" {
		t.Errorf("GET /healthz = %d %q, want 200 ok", resp.StatusCode, body)
	}

	stop()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("run returned %v after its context ended, want nil", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("run did not stop after its context ended")
	}
}
