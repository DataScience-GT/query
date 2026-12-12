// ports: sites/mainweb/app/api/csp-report/route.test.ts
package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/DataScience-GT/query/sites/backend/internal/auth"
	"github.com/DataScience-GT/query/sites/backend/internal/testdb"
)

func report(t *testing.T, engine http.Handler, ip, body string) int {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/csp-report", strings.NewReader(body))
	req.Header.Set(auth.ClientIPHeader, ip)
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)
	return rec.Code
}

func TestCSPReportAnswers204AndLimitsPerAddress(t *testing.T) {
	engine := newEngine(nil)
	mountCSPReport(engine)
	for range 40 {
		if got := report(t, engine, "198.51.100.2", `{"csp-report":{"a":1}}`); got != 204 {
			t.Fatalf("got %d", got)
		}
	}
	if got := report(t, engine, "198.51.100.3", `{}`); got != 204 {
		t.Fatalf("another address: %d", got)
	}
}

func TestCSPReportRefusesOversizedBodies(t *testing.T) {
	engine := newEngine(nil)
	mountCSPReport(engine)
	if got := report(t, engine, "198.51.100.4", strings.Repeat("x", maxCSPReportBytes+1)); got != 413 {
		t.Fatalf("got %d", got)
	}
}

// Without a bucket the resume routes still judge who may first.
func TestResumeRoutesWithoutABucket(t *testing.T) {
	pool, _ := testdb.New(t)
	for _, sql := range []string{
		`INSERT INTO "user" (id, email) VALUES ('member', 'm@gatech.edu')`,
		`INSERT INTO session ("sessionToken", "userId", expires) VALUES ('member-token', 'member', now() + interval '1 hour')`,
	} {
		if _, err := pool.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	engine := newEngine(nil)
	mountResume(engine, pool, nil, env(nil))
	for _, tc := range []struct {
		method, path, token string
		status              int
	}{
		{http.MethodPost, "/files/resume", "", 401},
		{http.MethodPost, "/files/resume", "member-token", 503},
		{http.MethodGet, "/files/resume/me", "member-token", 404},
		{http.MethodGet, "/files/resume-book", "member-token", 404},
		{http.MethodGet, "/files/resume-book", "", 401},
		{http.MethodDelete, "/files/resume", "member-token", 200},
	} {
		req := httptest.NewRequestWithContext(t.Context(), tc.method, tc.path, strings.NewReader("x"))
		if tc.token != "" {
			req.Header.Set(auth.SessionHeader, tc.token)
		}
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		if rec.Code != tc.status {
			t.Errorf("%s %s %q: got %d", tc.method, tc.path, tc.token, rec.Code)
		}
	}
}
