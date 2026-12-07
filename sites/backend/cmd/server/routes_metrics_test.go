// ports: packages/api/src/services/latency.test.ts (what gets measured); the scrape rules are from sites/mainweb/app/(portal)/api/metrics/route.ts
package main

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"

	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/metrics"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc"
	"github.com/DataScience-GT/query/sites/backend/internal/testdb"
)

func env(vars map[string]string) func(string) string {
	return func(key string) string { return vars[key] }
}

func scrape(t *testing.T, engine *gin.Engine, method, authorization string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), method, "/metrics", nil)
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)
	return rec
}

func metricsEngine(vars map[string]string, pool *pgxpool.Pool) *gin.Engine {
	engine := newEngine(nil)
	mountMetrics(engine, pool, env(vars))
	return engine
}

// A token is mandatory, and a request without it gets a 404 rather than a 401, so
// the endpoint does not announce itself to anyone probing for it.
func TestMetricsRequireTheTokenAndHideBehindA404(t *testing.T) {
	engine := metricsEngine(map[string]string{"METRICS_TOKEN": "s3cret", "AUTH_URL": "https://datasciencegt.org"}, nil)
	for name, authorization := range map[string]string{ //nolint:gosec // dummy tokens
		"no header":        "",
		"wrong token":      "Bearer s3cret2",
		"a shorter token":  "Bearer s3cre",
		"no bearer prefix": "s3cret",
		"lowercase scheme": "bearer s3cret",
		"basic auth":       "Basic czNjcmV0",
	} {
		if rec := scrape(t, engine, http.MethodGet, authorization); rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "dsgt_") {
			t.Errorf("%s: got %d", name, rec.Code)
		}
	}
	rec := scrape(t, engine, http.MethodGet, "Bearer s3cret")
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/plain") ||
		!strings.Contains(rec.Body.String(), "dsgt_go_goroutines") {
		t.Errorf("with the token: %d %q %q", rec.Code, rec.Header(), rec.Body)
	}
}

// With no token the endpoint is shut, unless the server runs locally (AUTH_URL is
// http://), where a Prometheus pointed at it is the common case.
func TestMetricsWithNoTokenAreOpenOnlyLocally(t *testing.T) {
	for authURL, want := range map[string]int{
		"":                           http.StatusNotFound,
		"https://datasciencegt.org":  http.StatusNotFound,
		"http://localhost:13006":     http.StatusOK,
		"http://localhost:13006/foo": http.StatusOK,
	} {
		engine := metricsEngine(map[string]string{"AUTH_URL": authURL}, nil)
		if rec := scrape(t, engine, http.MethodGet, ""); rec.Code != want {
			t.Errorf("AUTH_URL %q: got %d, want %d", authURL, rec.Code, want)
		}
	}
	// A token that is set holds even locally.
	engine := metricsEngine(map[string]string{"AUTH_URL": "http://localhost:13006", "METRICS_TOKEN": "s3cret"}, nil)
	if rec := scrape(t, engine, http.MethodGet, ""); rec.Code != http.StatusNotFound {
		t.Errorf("a set token was skipped locally: %d", rec.Code)
	}
}

func TestMetricsAreReadOnly(t *testing.T) {
	engine := metricsEngine(map[string]string{"AUTH_URL": "http://localhost:13006"}, nil)
	if rec := scrape(t, engine, http.MethodPost, ""); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST: got %d", rec.Code)
	}
}

// After calls through the real mounts, the scrape shows the histogram for the
// procedure with its count, and the database gauges are refreshed on the scrape.
func TestScrapeShowsTheCallsTheServerServed(t *testing.T) {
	pool, _ := testdb.New(t)
	for _, q := range []string{
		`INSERT INTO "user" (id, email) VALUES ('u1', 'u1@example.com')`,
		`INSERT INTO session ("sessionToken", "userId", expires) VALUES ('tok', 'u1', now() + interval '1 day')`,
		`INSERT INTO member (user_id, first_name, last_name, membership_start_date, membership_end_date) VALUES ('u1', 'f', 'l', now(), now() + interval '30 days')`,
	} {
		if _, err := pool.Exec(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	engine := newEngine(nil)
	if _, err := mountRPC(engine, pool); err != nil {
		t.Fatal(err)
	}
	mountMetrics(engine, pool, env(map[string]string{"METRICS_TOKEN": "s3cret"}))

	count := func() int {
		body := scrape(t, engine, http.MethodGet, "Bearer s3cret").Body.String()
		m := regexp.MustCompile(`(?m)^dsgt_rpc_duration_seconds_count\{code="ok",procedure="/query\.v1\.UserService/Me"\} (\d+)$`).FindStringSubmatch(body)
		if m == nil {
			return 0
		}
		n, _ := strconv.Atoi(m[1])
		return n
	}
	before := count()
	for range 5 {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/rpc/query.v1.UserService/Me", strings.NewReader("{}"))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("x-query-session", "tok")
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("Me: %d %s", rec.Code, rec.Body)
		}
	}
	if got := count() - before; got != 5 {
		t.Errorf("five calls added %d to the histogram count", got)
	}
	if body := scrape(t, engine, http.MethodGet, "Bearer s3cret").Body.String(); !strings.Contains(body, "dsgt_members_active 1\n") {
		t.Errorf("the database gauges were not refreshed on the scrape:\n%s", body)
	}
}

// Every procedure the contract exposes is timed, so none is invisible in both p95
// and p99 however slow it is, and every label value is from a fixed set.
func TestEveryProcedureIsTimedUnderAFixedLabel(t *testing.T) {
	engine := rpcEngine(t)
	label := regexp.MustCompile(`^/[a-zA-Z0-9.]+/[a-zA-Z0-9]+$`)
	eachMethod(t, func(method string, level queryv1.Access) {
		if !label.MatchString(method) {
			t.Errorf("%s is not a bounded label value", method)
		}
		prefix := rpc.Prefix
		if level == queryv1.Access_ACCESS_INTERNAL {
			prefix = rpc.InternalPrefix
		}
		before := timed(t, method)
		post(t, engine, prefix+method)
		if timed(t, method) != before+1 {
			t.Errorf("%s was not timed", method)
		}
	})
}

// timed is how many calls of procedure the histogram holds, under any outcome.
func timed(t *testing.T, procedure string) uint64 {
	t.Helper()
	families, err := metrics.Registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	var n uint64
	for _, f := range families {
		if f.GetName() != "dsgt_rpc_duration_seconds" {
			continue
		}
		for _, m := range f.GetMetric() {
			for _, l := range m.GetLabel() {
				if l.GetName() == "procedure" && l.GetValue() == procedure {
					n += m.GetHistogram().GetSampleCount()
				}
			}
		}
	}
	return n
}
