// ports: apps/web/app/(portal)/api/cron/application-reminders/route.test.ts
package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/DataScience-GT/query/apps/api/internal/auth"
	"github.com/DataScience-GT/query/apps/api/internal/reminders"
	"github.com/DataScience-GT/query/apps/api/internal/testdb"
)

const cronSecret = "s3cret-token-value"

// fakeJobs counts the calls of the three jobs of the run.
type fakeJobs struct {
	reminded, swept, cleaned atomic.Int32
	cleanedBeforeMail        atomic.Bool
	fail                     bool
	jobs                     *cronJobs
}

func newFakeJobs() *fakeJobs {
	f := &fakeJobs{}
	f.jobs = &cronJobs{
		reminders: func(context.Context) (reminders.Run, error) {
			f.reminded.Add(1)
			f.cleanedBeforeMail.Store(f.cleaned.Load() > 0)
			if f.fail {
				return reminders.Run{}, errors.New("connection string postgres://secret")
			}
			return reminders.Run{Claimed: 3, Sent: 2, Failed: 1}, nil
		},
		sweep: func(context.Context) (int, int) { f.swept.Add(1); return 2, 1 },
		cleanup: func(context.Context) map[string]int64 {
			f.cleaned.Add(1)
			return map[string]int64{"sessions": 4, "drafts": 0}
		},
	}
	return f
}

func cronEngine(vars map[string]string, jobs *cronJobs) *gin.Engine {
	engine := newEngine(nil)
	mountCron(engine, env(vars), jobs)
	return engine
}

var cronAddresses atomic.Int32

// noAddress is a call that carries no client address.
const noAddress = "-"

// cronPost is a call to the route. Each call gets its own address unless told
// otherwise, so the limiter never crosses cases.
func cronPost(t *testing.T, engine *gin.Engine, authorization, ip string) *httptest.ResponseRecorder {
	t.Helper()
	if ip == "" {
		ip = fmt.Sprintf("198.51.100.%d", cronAddresses.Add(1))
	}
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/cron/application-reminders", nil)
	if ip != noAddress {
		req.Header.Set(auth.ClientIPHeader, ip)
	}
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)
	return rec
}

func TestTheCronRouteAnswers404WhenCronSecretIsNotSetEvenWithAToken(t *testing.T) {
	f := newFakeJobs()
	engine := cronEngine(nil, f.jobs)
	if rec := cronPost(t, engine, "Bearer "+cronSecret, ""); rec.Code != http.StatusNotFound || rec.Body.String() != "Not found" {
		t.Errorf("%d %q", rec.Code, rec.Body)
	}
	if f.reminded.Load() != 0 || f.swept.Load() != 0 || f.cleaned.Load() != 0 {
		t.Error("a job ran")
	}
}

func TestTheCronRouteAnswers401WithoutATokenWithAWrongOneAndWithTheWrongScheme(t *testing.T) {
	f := newFakeJobs()
	engine := cronEngine(map[string]string{"CRON_SECRET": cronSecret}, f.jobs)
	for _, authorization := range []string{"", "Bearer wrong", "Bearer " + cronSecret + "x", "Bearer " + cronSecret[:len(cronSecret)-1], "Basic " + cronSecret, cronSecret, "bearer " + cronSecret, "Bearer"} {
		rec := cronPost(t, engine, authorization, "")
		if rec.Code != http.StatusUnauthorized || rec.Header().Get("WWW-Authenticate") != "Bearer" || rec.Header().Get("Cache-Control") != "no-store" || !strings.Contains(rec.Body.String(), `"Unauthorized"`) {
			t.Errorf("%q: %d %v %q", authorization, rec.Code, rec.Header(), rec.Body)
		}
	}
	if f.reminded.Load() != 0 || f.swept.Load() != 0 || f.cleaned.Load() != 0 {
		t.Error("a job ran without a good token")
	}
}

func TestTheCronRouteRunsTheRemindersAndReportsTheCountsOnAGoodToken(t *testing.T) {
	f := newFakeJobs()
	engine := cronEngine(map[string]string{"CRON_SECRET": cronSecret}, f.jobs)
	rec := cronPost(t, engine, "Bearer "+cronSecret, "")
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" || !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("%d %v", rec.Code, rec.Header())
	}
	if got, want := strings.TrimSpace(rec.Body.String()), `{"claimed":3,"cleanup":{"drafts":0,"sessions":4},"discord":{"checked":2,"synced":1},"failed":1,"sent":2}`; got != want {
		t.Errorf("body %s, want %s", got, want)
	}
	if f.reminded.Load() != 1 || f.swept.Load() != 1 || f.cleaned.Load() != 1 {
		t.Errorf("reminders ran %d times, the sweep %d and the cleanup %d", f.reminded.Load(), f.swept.Load(), f.cleaned.Load())
	}
	if !f.cleanedBeforeMail.Load() {
		t.Error("the mail went before the cleanup, which a hung mail server could then starve")
	}
}

// Every job runs whatever the others do, and what fails stays in the log.
func TestTheCronRouteStillSweepsAndCleansUpWhenTheRemindersFailAndShowsNoErrorText(t *testing.T) {
	f := newFakeJobs()
	f.fail = true
	engine := cronEngine(map[string]string{"CRON_SECRET": cronSecret}, f.jobs)
	rec := cronPost(t, engine, "Bearer "+cronSecret, "")
	if rec.Code != http.StatusInternalServerError || rec.Header().Get("Cache-Control") != "no-store" || strings.Contains(rec.Body.String(), "postgres") || !strings.Contains(rec.Body.String(), `"Run failed"`) {
		t.Errorf("%d %v %q", rec.Code, rec.Header(), rec.Body)
	}
	if f.swept.Load() != 1 || f.cleaned.Load() != 1 {
		t.Errorf("the sweep ran %d times and the cleanup %d", f.swept.Load(), f.cleaned.Load())
	}
}

// The limit comes before the token is looked at, so wrong guesses count.
func TestTheCronRouteLimitsAnAddressWrongGuessesIncludedAndLeavesOthersAlone(t *testing.T) {
	f := newFakeJobs()
	engine := cronEngine(map[string]string{"CRON_SECRET": cronSecret}, f.jobs)
	var codes []int
	for range 12 {
		codes = append(codes, cronPost(t, engine, "Bearer nope", "203.0.113.9").Code)
	}
	for i, code := range codes {
		want := http.StatusUnauthorized
		if i >= 10 {
			want = http.StatusTooManyRequests
		}
		if code != want {
			t.Errorf("call %d answered %d, want %d", i+1, code, want)
		}
	}
	if rec := cronPost(t, engine, "Bearer "+cronSecret, "203.0.113.10"); rec.Code != http.StatusOK {
		t.Errorf("another address: %d", rec.Code)
	}
	// A call that names no address shares the one bucket of "unknown".
	for range 10 {
		cronPost(t, engine, "Bearer nope", noAddress)
	}
	if rec := cronPost(t, engine, "Bearer nope", noAddress); rec.Code != http.StatusTooManyRequests {
		t.Errorf("no address: %d", rec.Code)
	}
}

func TestTheCronRouteAnswers503WhenThereIsNoDatabaseBehindAGoodToken(t *testing.T) {
	engine := cronEngine(map[string]string{"CRON_SECRET": cronSecret}, nil)
	if rec := cronPost(t, engine, "Bearer "+cronSecret, ""); rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"Database unavailable"`) {
		t.Errorf("%d %q", rec.Code, rec.Body)
	}
	// A wrong token is still refused first.
	if rec := cronPost(t, engine, "Bearer nope", ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("%d", rec.Code)
	}
}

func TestTheCronRouteTakesPostOnly(t *testing.T) {
	engine := cronEngine(map[string]string{"CRON_SECRET": cronSecret}, newFakeJobs().jobs)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/cron/application-reminders", nil)
	req.Header.Set("Authorization", "Bearer "+cronSecret)
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET answered %d", rec.Code)
	}
}

// The real jobs, on a database with one expired session and nothing else to do.
func TestTheCronRouteRunsTheRealJobsOnADatabase(t *testing.T) {
	pool, _ := testdb.New(t)
	if _, err := pool.Exec(t.Context(), `WITH u AS (INSERT INTO "user" (id, email) VALUES ('u', 'u@example.test') RETURNING id)
		INSERT INTO session ("sessionToken", "userId", expires) SELECT 'old', id, now() - interval '8 days' FROM u`); err != nil {
		t.Fatal(err)
	}
	vars := map[string]string{"CRON_SECRET": cronSecret}
	engine := cronEngine(vars, newCronJobs(pool, env(vars)))
	rec := cronPost(t, engine, "Bearer "+cronSecret, "")
	if got, want := strings.TrimSpace(rec.Body.String()), `{"claimed":0,"cleanup":{"codes":0,"drafts":0,"resumes":0,"sessions":1,"throttles":0},"discord":{"checked":0,"synced":0},"failed":0,"sent":0}`; rec.Code != http.StatusOK || got != want {
		t.Errorf("%d %s", rec.Code, got)
	}
	if newCronJobs(nil, env(vars)) != nil {
		t.Error("jobs without a database")
	}
}
