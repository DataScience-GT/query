// ports: packages/api/src/services/judging/repo-check.test.ts (runRepoCheck, repoCheckIfDue), packages/api/src/.internal-tests/repo-check-decisions.test.ts
package intake

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
)

// A run's edition: hacking starts on Feb 7 at midnight UTC, so submissions close 36
// hours later, on Feb 8 at noon (deadline).
func (w *world) repoEdition(grace int) string {
	h := w.hackathonStarting("Hack "+strconv.FormatInt(next(), 10), at("2026-02-07T00:00:00Z"))
	w.config(h)
	w.exec(`UPDATE judging_config SET repo_check_grace_minutes = $2 WHERE hackathon_id = $1`, h, grace)
	return h
}

// repoEntry is a project whose demo link is link.
func (w *world) repoEntry(h, title, link string) string {
	if link == "" {
		return w.entry(h, title)
	}
	return w.entry(h, title, link)
}

type storedCheck struct {
	outcome, decision string
	checkedAt         time.Time
	decidedAt         *time.Time
	removedEntry      bool
	removedDeletedAt  *time.Time
	pushedAt          *time.Time
}

func (c storedCheck) insert() (string, []any) {
	return `INSERT INTO judging_repo_check (entry_id, hackathon_id, repo_owner, repo_name, outcome, pushed_at, evidence, checked_at, decision, decided_by_id, decided_at, note, removed_entry, removed_deleted_at, repos, last_outcome)
		VALUES ($1, $2, 'team', 'app', $3, $4, '{"commits":[],"pushes":[]}', $5, $6, NULL, $7, 'agreed with the team', $8, $9, '[]', $3)`,
		[]any{c.outcome, c.pushedAt, c.checkedAt, c.decision, c.decidedAt, c.removedEntry, c.removedDeletedAt}
}

func (w *world) putCheck(h, entry string, c storedCheck) {
	w.t.Helper()
	sql, args := c.insert()
	w.exec(sql, append([]any{entry, h}, args...)...)
}

// cleared is a check an organiser cleared at 15:00 on Feb 8, after a late push.
func cleared() storedCheck {
	return storedCheck{outcome: OutcomeLate, decision: DecisionCleared, checkedAt: at("2026-02-08T14:00:00Z"), decidedAt: new(at("2026-02-08T15:00:00Z")), pushedAt: new(at("2026-02-08T13:00:00Z"))}
}

type checkOf struct {
	outcome, decision string
	owner, name       *string
}

// checks are the edition's repo checks by project title.
func (w *world) checks(h string) map[string]checkOf {
	w.t.Helper()
	rows, err := w.pool.Query(w.t.Context(), `SELECT e.title, c.outcome, c.decision, c.repo_owner, c.repo_name FROM judging_repo_check c JOIN judging_entry e ON e.id = c.entry_id WHERE c.hackathon_id = $1`, h)
	if err != nil {
		w.t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]checkOf{}
	for rows.Next() {
		var title string
		var c checkOf
		if err := rows.Scan(&title, &c.outcome, &c.decision, &c.owner, &c.name); err != nil {
			w.t.Fatal(err)
		}
		out[title] = c
	}
	return out
}

func newChecker(w *world, srv *httptest.Server) *RepoChecker {
	c := NewRepoChecker(w.pool, "")
	c.api = srv.URL
	return c
}

func TestRunRepoCheck(t *testing.T) {
	t.Parallel()
	now := at("2026-02-09T00:00:00Z")

	t.Run("records ok, late, no_repo and unreadable per project", func(t *testing.T) {
		w := newWorld(t)
		h := w.repoEdition(0)
		w.repoEntry(h, "a", "https://github.com/t/ok")
		w.repoEntry(h, "b", "https://github.com/t/late")
		w.repoEntry(h, "c", "")
		w.repoEntry(h, "d", "https://github.com/t/gone")
		g := newFakeGitHub(t,
			answer("/repos/t/ok", repoReply("2026-02-08T11:00:00Z")),
			answer("/repos/t/late", repoReply("2026-02-08T12:30:00Z")),
			answer("/repos/t/gone", reply{status: 404}))
		newChecker(w, g.srv).Run(t.Context(), h, now)

		got := w.checks(h)
		if len(got) != 4 {
			t.Fatalf("%d checks, want 4: %v", len(got), got)
		}
		if got["a"].outcome != OutcomeOK || got["a"].decision != DecisionPending {
			t.Errorf("a = %+v", got["a"])
		}
		if got["b"].outcome != OutcomeLate || *got["b"].name != "late" {
			t.Errorf("b = %+v", got["b"])
		}
		if got["c"].outcome != OutcomeNoRepo || got["c"].owner != nil {
			t.Errorf("c = %+v", got["c"])
		}
		if got["d"].outcome != OutcomeUnreadable {
			t.Errorf("d = %+v", got["d"])
		}
	})

	t.Run("uses the submission close time and the edition's grace", func(t *testing.T) {
		w := newWorld(t)
		h := w.repoEdition(30)
		w.repoEntry(h, "a", "https://github.com/t/a")
		g := newFakeGitHub(t, answer("/repos/t/a", repoReply("2026-02-08T12:30:00Z")))
		newChecker(w, g.srv).Run(t.Context(), h, time.Now())
		if got := w.checks(h)["a"].outcome; got != OutcomeOK {
			t.Errorf("outcome = %s, want ok", got)
		}
	})

	t.Run("never has more than 5 requests in flight", func(t *testing.T) {
		w := newWorld(t)
		h := w.repoEdition(0)
		for i := range 23 {
			w.repoEntry(h, "e"+strconv.Itoa(i), "https://github.com/t/r"+strconv.Itoa(i))
		}
		var inFlight, peak atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) {
			n := inFlight.Add(1)
			for {
				p := peak.Load()
				if n <= p || peak.CompareAndSwap(p, n) {
					break
				}
			}
			time.Sleep(20 * time.Millisecond)
			inFlight.Add(-1)
			_, _ = rw.Write([]byte(`{"pushed_at":null}`))
		}))
		t.Cleanup(srv.Close)
		newChecker(w, srv).Run(t.Context(), h, now)
		if peak.Load() != 5 {
			t.Errorf("peak = %d, want 5", peak.Load())
		}
		if len(w.checks(h)) != 23 {
			t.Errorf("%d checks, want 23", len(w.checks(h)))
		}
	})

	t.Run("marks the rest error once the rate limit is hit, and spares decided ones", func(t *testing.T) {
		w := newWorld(t)
		h := w.repoEdition(0)
		var decidedEntry string
		for i := range 12 {
			id := w.repoEntry(h, "e"+strconv.Itoa(i), "https://github.com/t/r"+strconv.Itoa(i))
			if i == 11 {
				decidedEntry = id
			}
		}
		w.putCheck(h, decidedEntry, cleared())
		var served atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) {
			if served.Add(1) > 3 {
				rw.Header().Set("x-ratelimit-remaining", "0")
				rw.WriteHeader(http.StatusForbidden)
				_, _ = rw.Write([]byte(`{}`))
				return
			}
			_, _ = rw.Write([]byte(`{"pushed_at":null}`))
		}))
		t.Cleanup(srv.Close)
		newChecker(w, srv).Run(t.Context(), h, now)

		var ok, failed int
		for title, c := range w.checks(h) {
			switch c.outcome {
			case OutcomeOK:
				ok++
			case OutcomeError:
				failed++
			}
			if title == "e11" && (c.decision != DecisionCleared || c.outcome != OutcomeLate) {
				t.Errorf("the decided project changed: %+v", c)
			}
		}
		if ok != 3 || failed == 0 {
			t.Errorf("%d ok and %d error, want 3 ok and some error", ok, failed)
		}
		// Only requests already in flight when the limit hit were made.
		if served.Load() > 3+5 {
			t.Errorf("%d requests", served.Load())
		}
	})

	t.Run("does not look at removed projects, except disqualified ones", func(t *testing.T) {
		w := newWorld(t)
		h := w.repoEdition(0)
		x := w.repoEntry(h, "x", "https://github.com/t/x")
		y := w.repoEntry(h, "y", "https://github.com/t/y")
		w.exec(`UPDATE judging_entry SET deleted_at = now() WHERE id = ANY($1)`, []string{x, y})
		c := cleared()
		c.decision = DecisionDisqualified
		w.putCheck(h, y, c)
		g := newFakeGitHub(t, answer("/repos", repoReply("")))
		newChecker(w, g.srv).Run(t.Context(), h, now)
		if got := g.urls(); !slices.Equal(got, []string{"/repos/t/y"}) {
			t.Errorf("requests = %q", got)
		}
	})

	t.Run("reopens a cleared project that was pushed to after it was cleared", func(t *testing.T) {
		w := newWorld(t)
		h := w.repoEdition(0)
		e := w.repoEntry(h, "e1", "https://github.com/t/a")
		w.putCheck(h, e, cleared())
		g := newFakeGitHub(t, answer("/repos/t/a", repoReply("2026-02-08T15:00:01Z")))
		newChecker(w, g.srv).Run(t.Context(), h, now)
		if got := w.checks(h)["e1"]; got.decision != DecisionPending || got.outcome != OutcomeLate {
			t.Errorf("e1 = %+v", got)
		}
	})

	t.Run("keeps a decision an organiser makes while the run is in flight", func(t *testing.T) {
		w := newWorld(t)
		h := w.repoEdition(0)
		e1 := w.repoEntry(h, "e1", "https://github.com/t/a")
		w.repoEntry(h, "e2", "https://github.com/t/b")
		// GitHub answers late for both; while it does, e1 is disqualified.
		var once sync.Once
		g := newFakeGitHub(t, rule{"/repos/t/a", func() reply {
			once.Do(func() {
				c := cleared()
				c.decision, c.removedEntry, c.decidedAt = DecisionDisqualified, true, new(at("2026-02-09T00:00:00Z"))
				sql, args := c.insert()
				if _, err := w.pool.Exec(t.Context(), sql, append([]any{e1, h}, args...)...); err != nil {
					t.Error(err)
				}
			})
			return repoReply("2026-02-08T13:00:00Z")
		}}, answer("/repos/t/b", repoReply("2026-02-08T13:00:00Z")))
		newChecker(w, g.srv).Run(t.Context(), h, at("2026-02-09T00:00:01Z"))

		got := w.checks(h)
		if got["e1"].decision != DecisionDisqualified {
			t.Errorf("e1 = %+v, want the organiser's decision kept", got["e1"])
		}
		if got["e2"].outcome != OutcomeLate || got["e2"].decision != DecisionPending {
			t.Errorf("e2 = %+v", got["e2"])
		}
	})

	t.Run("settles against the grace as it is when the result is saved", func(t *testing.T) {
		w := newWorld(t)
		h := w.repoEdition(0)
		w.repoEntry(h, "e1", "https://github.com/t/a")
		// 30 minutes after the deadline; an organiser allows an hour meanwhile.
		g := newFakeGitHub(t, rule{"/repos/t/a", func() reply {
			if _, err := w.pool.Exec(t.Context(), `UPDATE judging_config SET repo_check_grace_minutes = 60 WHERE hackathon_id = $1`, h); err != nil {
				t.Error(err)
			}
			return repoReply("2026-02-08T12:30:00Z")
		}})
		newChecker(w, g.srv).Run(t.Context(), h, now)
		if got := w.checks(h)["e1"].outcome; got != OutcomeOK {
			t.Errorf("outcome = %s, want ok", got)
		}
	})

	t.Run("checks the longest unchecked first", func(t *testing.T) {
		w := newWorld(t)
		h := w.repoEdition(0)
		fresh := w.repoEntry(h, "fresh", "https://github.com/t/fresh")
		w.repoEntry(h, "never", "https://github.com/t/never")
		stale := w.repoEntry(h, "stale", "https://github.com/t/stale")
		for entry, checkedAt := range map[string]string{fresh: "2026-02-08T19:00:00Z", stale: "2026-02-08T13:00:00Z"} {
			w.putCheck(h, entry, storedCheck{outcome: OutcomeOK, decision: DecisionPending, checkedAt: at(checkedAt)})
		}
		g := newFakeGitHub(t, answer("/repos", repoReply("")))
		c := newChecker(w, g.srv)
		c.parallel = 1 // one at a time, so the order of requests is the order of the work
		c.Run(t.Context(), h, now)
		if got, want := g.urls(), []string{"/repos/t/never", "/repos/t/stale", "/repos/t/fresh"}; !slices.Equal(got, want) {
			t.Errorf("requests = %q, want %q", got, want)
		}
	})

	t.Run("does not run twice at once", func(t *testing.T) {
		w := newWorld(t)
		h := w.repoEdition(0)
		w.repoEntry(h, "a", "https://github.com/t/a")
		g := newFakeGitHub(t, rule{"/repos/t/a", func() reply { time.Sleep(100 * time.Millisecond); return repoReply("") }})
		c := newChecker(w, g.srv)
		var wg sync.WaitGroup
		for range 2 {
			wg.Go(func() { c.Run(t.Context(), h, now) })
		}
		wg.Wait()
		if len(g.urls()) != 1 {
			t.Errorf("%d requests, want 1", len(g.urls()))
		}
		if c.Running(h) {
			t.Error("the run is still marked as going")
		}
	})

	t.Run("does nothing for an edition with no config", func(t *testing.T) {
		w := newWorld(t)
		h := w.hackathon()
		g := newFakeGitHub(t)
		newChecker(w, g.srv).Run(t.Context(), h, now)
		if len(g.urls()) != 0 {
			t.Errorf("requests = %q", g.urls())
		}
	})
}

func TestRepoCheckIfDue(t *testing.T) {
	t.Parallel()
	t0 := at("2026-02-08T20:00:00Z")
	// enable switches the check on, with judging open.
	enable := func(w *world, h string) {
		w.exec(`UPDATE judging_config SET repo_check_enabled = true, state = 'open' WHERE hackathon_id = $1`, h)
	}
	lastRun := func(w *world, h string) *time.Time {
		var at *time.Time
		if err := w.pool.QueryRow(t.Context(), `SELECT repo_check_last_run_at FROM judging_config WHERE hackathon_id = $1`, h).Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at
	}
	wait := func(t *testing.T, done <-chan struct{}) {
		t.Helper()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatal("the run did not end")
		}
	}

	t.Run("starts a run when the claim on the config row succeeds", func(t *testing.T) {
		w := newWorld(t)
		h := w.repoEdition(0)
		enable(w, h)
		w.repoEntry(h, "a", "https://github.com/t/a")
		g := newFakeGitHub(t, answer("/repos", repoReply("")))
		done := newChecker(w, g.srv).IfDue(t.Context(), h, t0)
		if done == nil {
			t.Fatal("no run started")
		}
		wait(t, done)
		if got := lastRun(w, h); got == nil || !got.Equal(t0) {
			t.Errorf("last run = %v, want %v", got, t0)
		}
		if len(w.checks(h)) != 1 {
			t.Errorf("%d checks, want 1", len(w.checks(h)))
		}
	})

	t.Run("does not start one when another instance holds the claim, or it is off", func(t *testing.T) {
		w := newWorld(t)
		held := w.repoEdition(0)
		enable(w, held)
		w.exec(`UPDATE judging_config SET repo_check_last_run_at = $2 WHERE hackathon_id = $1`, held, t0.Add(-time.Minute))
		off := w.repoEdition(0)
		closed := w.repoEdition(0)
		w.exec(`UPDATE judging_config SET repo_check_enabled = true WHERE hackathon_id = $1`, closed) // still a draft
		for _, h := range []string{held, off, closed} {
			w.repoEntry(h, "a", "https://github.com/t/a")
		}
		g := newFakeGitHub(t, answer("/repos", repoReply("")))
		c := newChecker(w, g.srv)
		for _, h := range []string{held, off, closed} {
			if done := c.IfDue(t.Context(), h, t0); done != nil {
				t.Errorf("a run started for %s", h)
			}
		}
		if len(g.urls()) != 0 {
			t.Errorf("requests = %q", g.urls())
		}
	})

	t.Run("asks at most once every 15 minutes in this process", func(t *testing.T) {
		w := newWorld(t)
		h := w.repoEdition(0)
		enable(w, h)
		g := newFakeGitHub(t, answer("/repos", repoReply("")))
		c := newChecker(w, g.srv)
		wait(t, c.IfDue(t.Context(), h, t0))
		// Free in the database, so only this process's own throttle can refuse.
		w.exec(`UPDATE judging_config SET repo_check_last_run_at = NULL WHERE hackathon_id = $1`, h)
		if done := c.IfDue(t.Context(), h, t0.Add(RepoCheckEvery-time.Millisecond)); done != nil {
			t.Error("asked again inside the interval")
		}
		again := c.IfDue(t.Context(), h, t0.Add(RepoCheckEvery))
		if again == nil {
			t.Fatal("did not ask again after the interval")
		}
		wait(t, again)
		if got := lastRun(w, h); got == nil || !got.Equal(t0.Add(RepoCheckEvery)) {
			t.Errorf("last run = %v", got)
		}
	})

	t.Run("keeps the throttle per edition", func(t *testing.T) {
		w := newWorld(t)
		one, two := w.repoEdition(0), w.repoEdition(0)
		enable(w, one)
		enable(w, two)
		c := newChecker(w, newFakeGitHub(t).srv)
		for _, h := range []string{one, two} {
			done := c.IfDue(t.Context(), h, t0)
			if done == nil {
				t.Fatalf("no run for %s", h)
			}
			wait(t, done)
		}
	})

	t.Run("does not wait for GitHub", func(t *testing.T) {
		w := newWorld(t)
		h := w.repoEdition(0)
		enable(w, h)
		w.repoEntry(h, "a", "https://github.com/t/a")
		gate := make(chan struct{})
		g := newFakeGitHub(t, rule{"/repos/t/a", func() reply { <-gate; return repoReply("") }})
		done := newChecker(w, g.srv).IfDue(t.Context(), h, t0)
		if done == nil {
			t.Fatal("no run started")
		}
		select {
		case <-done:
			t.Fatal("the run ended before GitHub answered")
		default:
		}
		close(gate)
		wait(t, done)
	})

	t.Run("outlives the request that asked", func(t *testing.T) {
		w := newWorld(t)
		h := w.repoEdition(0)
		enable(w, h)
		w.repoEntry(h, "a", "https://github.com/t/a")
		gate := make(chan struct{})
		g := newFakeGitHub(t, rule{"/repos/t/a", func() reply { <-gate; return repoReply("") }})
		ctx, cancel := context.WithCancel(t.Context())
		done := newChecker(w, g.srv).IfDue(ctx, h, t0)
		if done == nil {
			t.Fatal("no run started")
		}
		cancel() // the request is over while GitHub is still answering
		close(gate)
		wait(t, done)
		if len(w.checks(h)) != 1 {
			t.Errorf("%d checks, want 1: the run died with the request", len(w.checks(h)))
		}
	})

	t.Run("never fails", func(t *testing.T) {
		w := newWorld(t)
		h := w.repoEdition(0)
		enable(w, h)
		c := newChecker(w, newFakeGitHub(t).srv)
		w.pool.Close()
		if done := c.IfDue(t.Context(), h, t0); done != nil {
			t.Error("a run started on a closed pool")
		}
	})
}

func TestConfigureRepoCheck(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	h := w.repoEdition(0)
	other := w.repoEntry(h, "kept", "https://github.com/t/kept")
	flagged := w.repoEntry(h, "flagged", "https://github.com/t/flagged")
	removed := w.repoEntry(h, "removed", "https://github.com/t/removed")
	w.putCheck(h, flagged, storedCheck{outcome: OutcomeLate, decision: DecisionPending, checkedAt: at("2026-02-08T14:00:00Z")})
	w.putCheck(h, other, cleared())
	w.putCheck(h, removed, storedCheck{outcome: OutcomeLate, decision: DecisionPending, checkedAt: at("2026-02-08T14:00:00Z"), removedEntry: true})
	w.exec(`UPDATE judging_config SET repo_check_last_run_at = now() WHERE hackathon_id = $1`, h)

	c := NewRepoChecker(w.pool, "")
	c.throttle[h] = time.Now()
	if err := c.Configure(t.Context(), h, new(true), new(int32(15)), time.Now()); err != nil {
		t.Fatal(err)
	}

	var enabled bool
	var grace int32
	var last *time.Time
	if err := w.pool.QueryRow(t.Context(), `SELECT repo_check_enabled, repo_check_grace_minutes, repo_check_last_run_at FROM judging_config WHERE hackathon_id = $1`, h).Scan(&enabled, &grace, &last); err != nil {
		t.Fatal(err)
	}
	if !enabled || grace != 15 || last != nil {
		t.Errorf("config = %v, %d, %v; want on, 15, due at once", enabled, grace, last)
	}
	if _, held := c.throttle[h]; held {
		t.Error("the throttle still holds the edition back")
	}
	// The pending flags are worked out again with the new grace.
	got := w.checks(h)
	if _, ok := got["flagged"]; ok {
		t.Error("a pending flag survived a new grace")
	}
	if _, ok := got["kept"]; !ok {
		t.Error("a decided flag was dropped")
	}
	if _, ok := got["removed"]; !ok {
		t.Error("the flag of a project that is out was dropped")
	}

	// Only the switch: the grace stays and so do the flags.
	if err := c.Configure(t.Context(), h, new(false), nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := w.pool.QueryRow(t.Context(), `SELECT repo_check_enabled, repo_check_grace_minutes FROM judging_config WHERE hackathon_id = $1`, h).Scan(&enabled, &grace); err != nil {
		t.Fatal(err)
	}
	if enabled || grace != 15 {
		t.Errorf("config = %v, %d; want off, 15", enabled, grace)
	}
}

func TestStartNow(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	h := w.repoEdition(0)
	w.repoEntry(h, "a", "https://github.com/t/a")
	gate := make(chan struct{})
	g := newFakeGitHub(t, rule{"/repos/t/a", func() reply { <-gate; return repoReply("") }})
	c := newChecker(w, g.srv)

	done, started, err := c.StartNow(t.Context(), h, at("2026-02-09T00:00:00Z"))
	if err != nil || !started {
		t.Fatalf("StartNow = %v, %v", started, err)
	}
	// A second ask while the run goes does nothing.
	for !c.Running(h) {
		time.Sleep(time.Millisecond)
	}
	if again, started, err := c.StartNow(t.Context(), h, at("2026-02-09T00:00:01Z")); err != nil || started || again != nil {
		t.Errorf("a second StartNow = %v, %v, %v", again, started, err)
	}
	close(gate)
	<-done
	if len(w.checks(h)) != 1 {
		t.Errorf("%d checks, want 1", len(w.checks(h)))
	}

	_, _, err = c.StartNow(t.Context(), "00000000-0000-4000-8000-000000000000", time.Now())
	if ce := refusal(err); ce == nil || ce.Code() != connect.CodeNotFound {
		t.Errorf("an edition that is gone: err = %v", err)
	}
}
