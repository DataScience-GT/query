// ports: apps/web/app/(portal)/api/cron/application-reminders/route.test.ts
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/DataScience-GT/query/apps/api/internal/auth"
	"github.com/DataScience-GT/query/apps/api/internal/reminders"
	"github.com/DataScience-GT/query/apps/api/internal/testdb"
)

const cronSecret = "s3cret-token-value"

// fakeJobs counts the calls of the five jobs of the run.
type fakeJobs struct {
	reminded, swept, cleaned, approved, accepted atomic.Int32
	cleanedBeforeMail, acceptedLast              atomic.Bool
	acceptWithin                                 atomic.Int64
	fail, failApprovals, failAccept              bool
	unapproved                                   int
	jobs                                         *cronJobs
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
		approve: func(context.Context) (int, int, error) {
			f.approved.Add(1)
			if f.failApprovals {
				return 0, 0, errors.New("connection string postgres://secret")
			}
			return 5, f.unapproved, nil
		},
		accept: func(ctx context.Context) (reminders.Run, error) {
			f.accepted.Add(1)
			f.acceptedLast.Store(f.reminded.Load() > 0 && f.swept.Load() > 0 && f.cleaned.Load() > 0 && f.approved.Load() > 0)
			if deadline, ok := ctx.Deadline(); ok {
				f.acceptWithin.Store(int64(time.Until(deadline)))
			}
			if f.failAccept {
				return reminders.Run{}, errors.New("connection string postgres://secret")
			}
			return reminders.Run{Claimed: 7, Sent: 4, Failed: 3}, nil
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
	if got, want := strings.TrimSpace(rec.Body.String()), `{"claimed":3,"cleanup":{"drafts":0,"sessions":4},"discord":{"checked":2,"synced":1},"failed":1,"judges":{"approved":5,"failed":0},"sent":2,"spots":{"claimed":7,"failed":3,"sent":4}}`; got != want {
		t.Errorf("body %s, want %s", got, want)
	}
	if f.reminded.Load() != 1 || f.swept.Load() != 1 || f.cleaned.Load() != 1 || f.approved.Load() != 1 {
		t.Errorf("reminders ran %d times, the sweep %d, the cleanup %d and the approvals %d", f.reminded.Load(), f.swept.Load(), f.cleaned.Load(), f.approved.Load())
	}
	if !f.cleanedBeforeMail.Load() {
		t.Error("the mail went before the cleanup, which a hung mail server could then starve")
	}
	if within := time.Duration(f.acceptWithin.Load()); f.accepted.Load() != 1 || !f.acceptedLast.Load() || within <= 0 || within > acceptBy {
		t.Errorf("the reminders to accept ran %d times, after the others %v, with %v left", f.accepted.Load(), f.acceptedLast.Load(), within)
	}
}

func TestTheCronRouteAnswers500WhenTheRemindersToAcceptFailAndShowsNoErrorText(t *testing.T) {
	f := newFakeJobs()
	f.failAccept = true
	engine := cronEngine(map[string]string{"CRON_SECRET": cronSecret}, f.jobs)
	rec := cronPost(t, engine, "Bearer "+cronSecret, "")
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "postgres") || !strings.Contains(rec.Body.String(), `"Run failed"`) {
		t.Errorf("%d %q", rec.Code, rec.Body)
	}
	if !f.acceptedLast.Load() {
		t.Error("the other jobs did not all run first")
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
	if f.swept.Load() != 1 || f.cleaned.Load() != 1 || f.approved.Load() != 1 {
		t.Errorf("the sweep ran %d times, the cleanup %d and the approvals %d", f.swept.Load(), f.cleaned.Load(), f.approved.Load())
	}
}

func TestTheCronRouteRunsTheOtherJobsWhenTheApprovalsFailAndShowsNoErrorText(t *testing.T) {
	f := newFakeJobs()
	f.failApprovals = true
	engine := cronEngine(map[string]string{"CRON_SECRET": cronSecret}, f.jobs)
	rec := cronPost(t, engine, "Bearer "+cronSecret, "")
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "postgres") || !strings.Contains(rec.Body.String(), `"Run failed"`) {
		t.Errorf("%d %q", rec.Code, rec.Body)
	}
	if f.reminded.Load() != 1 || f.swept.Load() != 1 || f.cleaned.Load() != 1 {
		t.Errorf("reminders ran %d times, the sweep %d and the cleanup %d", f.reminded.Load(), f.swept.Load(), f.cleaned.Load())
	}
}

// A judge who could not be approved fails the run: it is reported as failed.
func TestTheCronRouteAnswers500WhenAnApprovalFails(t *testing.T) {
	f := newFakeJobs()
	f.unapproved = 1
	engine := cronEngine(map[string]string{"CRON_SECRET": cronSecret}, f.jobs)
	if rec := cronPost(t, engine, "Bearer "+cronSecret, ""); rec.Code != http.StatusInternalServerError {
		t.Errorf("%d %q", rec.Code, rec.Body)
	}
}

// Each run says what it did in one line, a run with a failed job too.
func TestTheCronRouteLogsTheCountsOfEveryRun(t *testing.T) {
	var logs bytes.Buffer
	was, out, flags := slog.Default(), log.Writer(), log.Flags()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	t.Cleanup(func() {
		slog.SetDefault(was)
		log.SetOutput(out)
		log.SetFlags(flags)
	})

	for _, failing := range []bool{false, true} {
		logs.Reset()
		f := newFakeJobs()
		f.failApprovals = failing
		rec := cronPost(t, cronEngine(map[string]string{"CRON_SECRET": cronSecret}, f.jobs), "Bearer "+cronSecret, "")

		var found []string
		for line := range strings.Lines(logs.String()) {
			var entry struct {
				Msg, Level string
				OK         bool
				Counts     json.RawMessage
			}
			if err := json.Unmarshal([]byte(line), &entry); err != nil {
				t.Fatalf("%v: %s", err, line)
			}
			if entry.Msg != "daily run finished" {
				continue
			}
			found = append(found, string(entry.Counts))
			if entry.Level != "INFO" || entry.OK == failing || strings.Contains(line, "postgres") {
				t.Errorf("failing %v: %s", failing, line)
			}
		}
		if len(found) != 1 || !strings.Contains(found[0], `"spots":{"claimed":7,"failed":3,"sent":4}`) {
			t.Fatalf("failing %v: lines %v", failing, found)
		}
		if body := strings.TrimSpace(rec.Body.String()); !failing && found[0] != body {
			t.Errorf("logged %s, answered %s", found[0], body)
		}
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

// Both mid-morning in Atlanta.
var (
	aTuesday = time.Date(2027, 1, 5, 15, 0, 0, 0, time.UTC)
	aMonday  = time.Date(2027, 1, 11, 15, 0, 0, 0, time.UTC)
)

// Atlanta's Monday, not UTC's: in January its midnight is 05:00 UTC.
func TestReminderDayIsMondayEastern(t *testing.T) {
	for _, c := range []struct {
		at   time.Time
		want bool
	}{
		{time.Date(2027, 1, 11, 4, 59, 0, 0, time.UTC), false}, // Sunday 23:59 Eastern
		{time.Date(2027, 1, 11, 5, 0, 0, 0, time.UTC), true},   // Monday 00:00
		{time.Date(2027, 1, 12, 4, 59, 0, 0, time.UTC), true},  // Monday 23:59
		{time.Date(2027, 1, 12, 5, 0, 0, 0, time.UTC), false},  // Tuesday 00:00
	} {
		if got := reminderDay(c.at); got != c.want {
			t.Errorf("%s: %v, want %v", c.at, got, c.want)
		}
	}
	for days := range 7 {
		if at := aMonday.AddDate(0, 0, days); reminderDay(at) != (days == 0) {
			t.Errorf("%s: %v", at.Weekday(), reminderDay(at))
		}
	}
}

// The real jobs, on a database with one expired session, one draft old enough to
// be nudged and one approved judge who has not accepted, on a fixed clock. No
// mail server listens, so the mail a run tries comes back as failed, and the
// judge's is tried again by the next. The failed approval fails each run, so the
// counts are read from its log line.
func TestTheCronRouteRunsTheRealJobsOnADatabaseAndMailsRemindersOnMondayOnly(t *testing.T) {
	pool, _ := testdb.New(t)
	// The edition ends far ahead, so the cleanup never takes the draft.
	if _, err := pool.Exec(t.Context(), `WITH u AS (INSERT INTO "user" (id, email) VALUES ('u', 'u@example.test') RETURNING id),
		h AS (INSERT INTO hackathon (name, start_date, end_date, status) VALUES ('Edition', '2099-03-01', '2099-03-03', 'open') RETURNING id),
		v AS (INSERT INTO "user" (id, email) VALUES ('v', 'v@example.test') RETURNING id),
		j AS (INSERT INTO judge (user_id, hackathon_id, email, is_active, approve_on) SELECT v.id, h.id, 'v@example.test', false, '2020-03-15' FROM v, h),
		w AS (INSERT INTO "user" (id, email) VALUES ('w', 'w@example.com') RETURNING id),
		k AS (INSERT INTO judge (user_id, hackathon_id, email, is_active, approved_at) SELECT w.id, h.id, 'w@example.com', true, '2020-03-15' FROM w, h),
		d AS (INSERT INTO hackathon_application_draft (user_id, hackathon_id, data, updated_at) SELECT u.id, h.id, '{}', '2027-01-01' FROM u, h)
		INSERT INTO session ("sessionToken", "userId", expires) SELECT 'old', id, now() - interval '8 days' FROM u`); err != nil {
		t.Fatal(err)
	}
	vars := map[string]string{"CRON_SECRET": cronSecret, "EMAIL_SERVER_HOST": "127.0.0.1", "EMAIL_SERVER_PORT": "1"}
	var logs bytes.Buffer
	was, out, flags := slog.Default(), log.Writer(), log.Flags()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	t.Cleanup(func() {
		slog.SetDefault(was)
		log.SetOutput(out)
		log.SetFlags(flags)
	})
	for _, c := range []struct {
		at   time.Time
		want string
	}{
		{aTuesday, `{"claimed":0,"cleanup":{"codes":0,"drafts":0,"resumes":0,"sessions":1,"throttles":0},"discord":{"checked":0,"synced":0},"failed":0,"judges":{"approved":0,"failed":1},"sent":0,"spots":{"claimed":1,"failed":1,"sent":0}}`},
		{aMonday, `{"claimed":1,"cleanup":{"codes":0,"drafts":0,"resumes":0,"sessions":0,"throttles":0},"discord":{"checked":0,"synced":0},"failed":1,"judges":{"approved":0,"failed":1},"sent":0,"spots":{"claimed":1,"failed":1,"sent":0}}`},
	} {
		engine := cronEngine(vars, newCronJobs(pool, nil, env(vars), func() time.Time { return c.at }))
		logs.Reset()
		rec := cronPost(t, engine, "Bearer "+cronSecret, "")
		if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), `"Run failed"`) {
			t.Errorf("%s: %d %s", c.at.Weekday(), rec.Code, rec.Body)
		}
		var found []string
		for line := range strings.Lines(logs.String()) {
			var entry struct {
				Msg    string
				Counts json.RawMessage
			}
			if err := json.Unmarshal([]byte(line), &entry); err != nil {
				t.Fatalf("%v: %s", err, line)
			}
			if entry.Msg == "daily run finished" {
				found = append(found, string(entry.Counts))
			}
		}
		if len(found) != 1 || found[0] != c.want {
			t.Errorf("%s: counts %v", c.at.Weekday(), found)
		}
	}
	if newCronJobs(nil, nil, env(vars), time.Now) != nil {
		t.Error("jobs without a database")
	}
}
