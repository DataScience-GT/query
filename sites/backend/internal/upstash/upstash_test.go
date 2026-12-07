// ports: packages/api/src/.internal-tests/shared-redis.test.ts (shared Redis: configuration, the real client's replies, off until UPSTASH_REDIS_FROM)
package upstash_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/DataScience-GT/query/sites/backend/internal/upstash"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestRedisIsOffUnlessBothVariablesAreSet(t *testing.T) {
	for name, vars := range map[string]map[string]string{
		"neither": {}, "only the URL": {"UPSTASH_REDIS_REST_URL": "https://x"}, "only the token": {"UPSTASH_REDIS_REST_TOKEN": "t"},
	} {
		if upstash.FromEnv(env(vars)) != nil {
			t.Errorf("%s: got a link, want none", name)
		}
	}
	// Building the client touches no network.
	if upstash.FromEnv(env(map[string]string{"UPSTASH_REDIS_REST_URL": "https://example.invalid", "UPSTASH_REDIS_REST_TOKEN": "t"})) == nil {
		t.Error("both set: got no link")
	}
}

func TestKeysAreNamespacedPerBackend(t *testing.T) {
	link := func(vars map[string]string) *upstash.Link {
		vars["UPSTASH_REDIS_REST_URL"], vars["UPSTASH_REDIS_REST_TOKEN"] = "https://x", "t"
		return upstash.FromEnv(env(vars))
	}
	for want, vars := range map[string]map[string]string{
		"query:query-preview:": {"K_SERVICE": "query-preview"},
		"query:x:":             {"CACHE_PREFIX": "x", "K_SERVICE": "y"},
		"query:dev:":           {},
	} {
		if got := link(vars).Prefix; got != want {
			t.Errorf("%v: got %q, want %q", vars, got, want)
		}
	}
}

func TestRedisStartsAtUPSTASHREDISFROM(t *testing.T) {
	start := time.Date(2027, 2, 26, 17, 0, 0, 0, time.FixedZone("EST", -5*3600))
	link := func(from string) *upstash.Link {
		l := upstash.FromEnv(env(map[string]string{"UPSTASH_REDIS_REST_URL": "https://x", "UPSTASH_REDIS_REST_TOKEN": "t", "UPSTASH_REDIS_FROM": from}))
		l.Now = func() time.Time { return start }
		return l
	}
	if !link("").Live() {
		t.Error("unset: Redis should be on now")
	}
	if !link("2027-02-26T17:00:00-05:00").Live() {
		t.Error("at the start time: Redis should be on")
	}
	if link("2027-02-26T17:00:01-05:00").Live() {
		t.Error("before the start time: Redis should be off")
	}
	if link("soon").Live() {
		t.Error("a value that does not parse keeps Redis off")
	}
	var off *upstash.Link
	if off.Live() {
		t.Error("a nil link is Redis off")
	}
}

// The real client over a stub server, so the reply shapes are the ones the REST
// API sends and not the fake's.
func TestClientReplies(t *testing.T) {
	var sent []string
	var path []string
	var auth string
	var reply string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		sent, path, auth = append(sent, string(body)), append(path, r.URL.Path), r.Header.Get("Authorization")
		_, _ = io.WriteString(w, reply)
	}))
	defer srv.Close()
	link := upstash.FromEnv(env(map[string]string{"UPSTASH_REDIS_REST_URL": srv.URL, "UPSTASH_REDIS_REST_TOKEN": "secret"}))

	reply = `{"result":[["1700000000000-0",["n","abc","p","member:1"]],["1700000000001-0",["n","def","p","events:*"]]]}`
	entries, err := link.Redis.Range(t.Context(), "s", "(0-0", 200)
	if err != nil {
		t.Fatal(err)
	}
	if sent[0] != `["XRANGE","s","(0-0","+","COUNT",200]` || auth != "Bearer secret" {
		t.Errorf("sent %s with %q", sent[0], auth)
	}
	if len(entries) != 2 || entries[0].ID != "1700000000000-0" || entries[0].Fields["p"] != "member:1" || entries[1].Fields["n"] != "def" {
		t.Errorf("got %+v", entries)
	}

	reply = `{"result":[]}`
	if entries, err = link.Redis.Range(t.Context(), "s", "(0-0", 200); err != nil || len(entries) != 0 {
		t.Errorf("empty range: got %v, %v", entries, err)
	}

	reply = `[{"result":3},{"result":1}]`
	n, err := link.Redis.Incr(t.Context(), "k", 1, time.Second)
	if err != nil || n != 3 || path[len(path)-1] != "/pipeline" || sent[len(sent)-1] != `[["INCRBY","k",1],["PEXPIRE","k",1000]]` {
		t.Errorf("incr: got %d, %v, sent %s to %s", n, err, sent[len(sent)-1], path[len(path)-1])
	}

	reply = `{"result":"1700000000002-0"}`
	if err := link.Redis.Add(t.Context(), "s", 500, "n", "x", "p", "a:*"); err != nil || sent[len(sent)-1] != `["XADD","s","MAXLEN","~",500,"*","n","x","p","a:*"]` {
		t.Errorf("add: got %v, sent %s", err, sent[len(sent)-1])
	}

	reply = `{"error":"ERR wrong"}`
	if err := link.Redis.Add(t.Context(), "s", 500, "n", "x"); err == nil || !strings.Contains(err.Error(), "ERR wrong") {
		t.Errorf("an error reply: got %v", err)
	}
}

// A failure is logged once a minute, however many calls fail.
func TestFailuresAreLoggedOncePerInterval(t *testing.T) {
	var out bytes.Buffer
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	link := &upstash.Link{Log: slog.New(slog.NewTextHandler(&out, nil)), Now: func() time.Time { return now }}
	fail := func(context.Context) error { return errors.New("down") }
	for range 5 {
		if err := link.Do(t.Context(), "rate limit", fail); err == nil {
			t.Fatal("the failure was swallowed")
		}
	}
	if got := strings.Count(out.String(), "\n"); got != 1 {
		t.Errorf("%d lines logged in a minute, want 1:\n%s", got, out.String())
	}
	now = now.Add(61 * time.Second)
	_ = link.Do(t.Context(), "rate limit", fail)
	if got := strings.Count(out.String(), "\n"); got != 2 {
		t.Errorf("%d lines after the interval, want 2", got)
	}
}

// A call that outlives the timeout ends, and its caller gets an error.
func TestDoEndsASlowCall(t *testing.T) {
	link := &upstash.Link{Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	started := time.Now()
	err := link.Do(t.Context(), "slow", func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() })
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(started) > time.Second {
		t.Errorf("got %v after %v, want a deadline error within a second", err, time.Since(started))
	}
}
