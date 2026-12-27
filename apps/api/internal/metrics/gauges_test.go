// ports: packages/api/src/services/hackathon-metrics.test.ts
package metrics_test

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	"github.com/DataScience-GT/query/apps/api/internal/jstime"
	"github.com/DataScience-GT/query/apps/api/internal/membership"
	"github.com/DataScience-GT/query/apps/api/internal/metrics"
	"github.com/DataScience-GT/query/apps/api/internal/testdb"
)

func exec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), sql, args...); err != nil {
		t.Fatalf("%v\n%s", err, sql)
	}
}

// gaugeValue is the gauge name with these labels, or false when it has no series.
func gaugeValue(t *testing.T, name string, labels map[string]string) (float64, bool) {
	t.Helper()
	m := metric(t, name, labels)
	if m == nil {
		return 0, false
	}
	return m.GetGauge().GetValue(), true
}

func wantGauge(t *testing.T, name string, labels map[string]string, want float64) {
	t.Helper()
	if got, ok := gaugeValue(t, name, labels); !ok || got != want {
		t.Errorf("%s%v = %v (present %v), want %v", name, labels, got, ok, want)
	}
}

// newID runs an INSERT ... RETURNING id.
func newID(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) string {
	t.Helper()
	var id string
	if err := pool.QueryRow(t.Context(), sql, args...).Scan(&id); err != nil {
		t.Fatalf("%v\n%s", err, sql)
	}
	return id
}

func newEntry(t *testing.T, pool *pgxpool.Pool, hackathon string) string {
	t.Helper()
	return newID(t, pool, `INSERT INTO judging_entry (hackathon_id, source, title, demo_links, technologies, universities, prize_categories)
		VALUES ($1, 'devpost', 'j', '{}', '{}', '{}', '{}') RETURNING id`, hackathon)
}

// editionRows builds one edition with users, participants, projects, a check-in
// event, open judging, its entries and evaluations. The counts a gauge should
// show are in the test; what a gauge must leave out is here too: a draft and a
// withdrawn project, a scan from before midnight Eastern, a deleted entry and its
// evaluation, and an evaluation short of a rating.
func editionRows(t *testing.T, pool *pgxpool.Pool, edition, status string) string {
	t.Helper()
	var id string
	err := pool.QueryRow(t.Context(),
		`INSERT INTO hackathon (name, start_date, end_date, status) VALUES ($1, now(), now() + interval '2 days', $2) RETURNING id`,
		edition, status).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	participants := map[string]string{"p1": "approved", "p2": "approved", "p3": "checked_in", "p4": "pending", "p5": "rejected"}
	ids := map[string]string{}
	for user, registration := range participants {
		exec(t, pool, `INSERT INTO "user" (id, email) VALUES ($1, $2) ON CONFLICT DO NOTHING`, user+id, user+id+"@example.com")
		var pid string
		if err := pool.QueryRow(t.Context(),
			`INSERT INTO hackathon_participant (hackathon_id, user_id, registration_status) VALUES ($1, $2, $3) RETURNING id`,
			id, user+id, registration).Scan(&pid); err != nil {
			t.Fatal(err)
		}
		ids[user] = pid
	}
	for _, p := range []struct{ status, withdrawn string }{{"submitted", "NULL"}, {"submitted", "NULL"}, {"draft", "NULL"}, {"submitted", "now()"}} {
		exec(t, pool, `INSERT INTO hackathon_project (hackathon_id, name, description, status, withdrawn_by_admin_at) VALUES ($1, 'p', 'd', $2, `+p.withdrawn+`)`, id, p.status)
	}
	var event string
	if err := pool.QueryRow(t.Context(),
		`INSERT INTO hackathon_event (hackathon_id, name, type, location, start_time, end_time) VALUES ($1, 'e', 'meal', 'hall', now(), now()) RETURNING id`,
		id).Scan(&event); err != nil {
		t.Fatal(err)
	}
	// Two scans today and one from before midnight Eastern.
	start := jstime.StartOfEasternDay(time.Now())
	for who, at := range map[string]time.Time{"p1": start.Add(time.Second), "p2": time.Now(), "p3": start.Add(-time.Hour)} {
		exec(t, pool, `INSERT INTO hackathon_event_attendee (event_id, participant_id, checked_in_at) VALUES ($1, $2, $3)`, event, ids[who], at)
	}
	exec(t, pool, `INSERT INTO judging_config (hackathon_id, state) VALUES ($1, 'open')`, id)
	challenge := newID(t, pool, `INSERT INTO judging_challenge (hackathon_id, label) VALUES ($1, 'c') RETURNING id`, id)
	judge := func() string {
		return newID(t, pool, `INSERT INTO judging_judge (hackathon_id, kind, display_name) VALUES ($1, 'guest', 'j') RETURNING id`, id)
	}
	first, second := judge(), judge()
	item := func(kind, label string) string {
		return newID(t, pool, `INSERT INTO judging_rubric_item (hackathon_id, kind, label) VALUES ($1, $2, $3) RETURNING id`, id, kind, label)
	}
	ratings := []string{item("rating", "Impact"), item("rating", "Craft")}
	// No evaluation here has its response, which is required.
	item("response", "Feedback")
	evaluate := func(judge, entry string, complete bool, rated []string) {
		evaluation := newID(t, pool, `INSERT INTO judging_evaluation (hackathon_id, judge_id, entry_id, challenge_id, is_complete) VALUES ($1, $2, $3, $4, $5) RETURNING id`,
			id, judge, entry, challenge, complete)
		for _, item := range rated {
			exec(t, pool, `INSERT INTO judging_evaluation_rating (evaluation_id, item_id, value) VALUES ($1, $2, 4)`, evaluation, item)
		}
	}
	kept, other, deleted := newEntry(t, pool, id), newEntry(t, pool, id), newEntry(t, pool, id)
	exec(t, pool, `UPDATE judging_entry SET deleted_at = now() WHERE id = $1`, deleted)
	// Every rating and a blank response, as a submit at the deadline leaves it: counts.
	evaluate(first, kept, false, ratings)
	evaluate(first, other, true, ratings)
	evaluate(first, deleted, true, ratings)
	// A rating missing: does not count, whatever the flag says.
	evaluate(second, kept, true, ratings[:1])
	return id
}

func TestRefreshCountsALiveEditionAndDropsOneNoLongerLive(t *testing.T) {
	pool, _ := testdb.New(t)
	live := map[string]string{"edition": "Hacklytics 2027", "phase": "in_progress"}
	done := map[string]string{"edition": "Hacklytics 2026", "phase": "completed"}
	editionRows(t, pool, "Hacklytics 2027", "in_progress")
	editionRows(t, pool, "Hacklytics 2026", "completed")

	metrics.NewRefresher(pool).Refresh(t.Context())

	wantGauge(t, "dsgt_hackathon_projects", live, 2)
	wantGauge(t, "dsgt_hackathon_checkins_today", live, 2)
	wantGauge(t, "dsgt_hackathon_judging_projects", live, 2)
	wantGauge(t, "dsgt_hackathon_votes", live, 2)
	wantGauge(t, "dsgt_hackathon_judging_active", live, 1)
	for status, want := range map[string]float64{"approved": 2, "checked_in": 1, "pending": 1, "rejected": 1, "waitlisted": 0} {
		wantGauge(t, "dsgt_hackathon_participants", map[string]string{"edition": "Hacklytics 2027", "phase": "in_progress", "status": status}, want)
	}
	if _, ok := gaugeValue(t, "dsgt_hackathon_projects", done); ok {
		t.Error("a completed edition has a series")
	}

	// An edition that leaves the live set disappears on the next refresh, or the
	// dashboard keeps yesterday's registration count.
	exec(t, pool, `UPDATE hackathon SET status = 'completed' WHERE name = 'Hacklytics 2027'`)
	metrics.NewRefresher(pool).Refresh(t.Context())
	for _, name := range []string{"dsgt_hackathon_projects", "dsgt_hackathon_votes", "dsgt_hackathon_judging_active"} {
		if _, ok := gaugeValue(t, name, live); ok {
			t.Errorf("%s still has the edition that is no longer live", name)
		}
	}
	if m := metric(t, "dsgt_hackathon_participants", map[string]string{"edition": "Hacklytics 2027", "phase": "in_progress", "status": "approved"}); m != nil {
		t.Error("the participant gauge still has the edition that is no longer live")
	}
}

func TestLiveHackathonsListsOnlyOpenClosedAndInProgress(t *testing.T) {
	pool, _ := testdb.New(t)
	for name, status := range map[string]string{"A": "open", "B": "closed", "C": "in_progress", "D": "completed", "E": "draft"} {
		editionRows(t, pool, name, status)
	}
	live, err := metrics.LiveHackathons(t.Context(), dbq.New(pool), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, e := range live {
		got[e.Edition] = e.Phase
		if e.Participants["waitlisted"] != 0 || e.Participants["approved"] != 2 || e.Projects != 2 || e.CheckinsToday != 2 || e.JudgingProjects != 2 || e.Votes != 2 || !e.JudgingActive {
			t.Errorf("%s: %+v", e.Edition, e)
		}
	}
	want := map[string]string{"A": "open", "B": "closed", "C": "in_progress"}
	if len(got) != len(want) || got["A"] != "open" || got["B"] != "closed" || got["C"] != "in_progress" {
		t.Errorf("got %v, want %v", got, want)
	}
}

// Judging is active while it is open, and with a saved schedule only from the
// first presentation on.
func TestJudgingIsActiveOnceItIsOpenAndTheFirstPresentationHasStarted(t *testing.T) {
	pool, _ := testdb.New(t)
	first := time.Date(2030, 3, 2, 15, 0, 0, 0, time.UTC)
	// edition returns the entry of each slot, in the order of starts.
	edition := func(name, state string, scheduled bool, starts ...time.Time) (entries []string) {
		id := newID(t, pool, `INSERT INTO hackathon (name, start_date, end_date, status) VALUES ($1, now(), now() + interval '2 days', 'in_progress') RETURNING id`, name)
		if state != "" {
			exec(t, pool, `INSERT INTO judging_config (hackathon_id, state) VALUES ($1, $2)`, id, state)
		}
		if !scheduled {
			return nil
		}
		schedule := newID(t, pool, `INSERT INTO judging_schedule (hackathon_id, window_start, window_end) VALUES ($1, $2, $3) RETURNING id`,
			id, first.Add(-time.Hour), first.Add(4*time.Hour))
		if len(starts) == 0 {
			return nil
		}
		challenge := newID(t, pool, `INSERT INTO judging_challenge (hackathon_id, label) VALUES ($1, 'c') RETURNING id`, id)
		room := newID(t, pool, `INSERT INTO judging_room (hackathon_id, challenge_id, name) VALUES ($1, $2, 'r') RETURNING id`, id, challenge)
		for _, at := range starts {
			entry := newEntry(t, pool, id)
			exec(t, pool, `INSERT INTO judging_appointment (schedule_id, hackathon_id, entry_id, challenge_id, room_id, starts_at, deadline_at, ends_at)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $7)`,
				schedule, id, entry, challenge, room, at, at.Add(8*time.Minute))
			entries = append(entries, entry)
		}
		return entries
	}
	edition("no config", "", false)
	edition("draft", "draft", false)
	edition("open", "open", false)
	edition("closed", "closed", false)
	edition("open, schedule with no slots", "open", true)
	edition("open, scheduled", "open", true, first.Add(time.Hour), first)
	edition("draft, scheduled", "draft", true, first)
	edition("closed, scheduled", "closed", true, first)
	// A deleted entry's slot is not a presentation.
	gone := edition("open, first entry deleted", "open", true, first, first.Add(time.Hour))
	exec(t, pool, `UPDATE judging_entry SET deleted_at = now() WHERE id = $1`, gone[0])

	for _, at := range []struct {
		name string
		now  time.Time
		want map[string]bool
	}{
		{"before the first slot", first.Add(-time.Second), map[string]bool{"open": true, "open, schedule with no slots": true}},
		{"at the first slot", first, map[string]bool{"open": true, "open, schedule with no slots": true, "open, scheduled": true}},
		{"after it", first.Add(2 * time.Hour), map[string]bool{"open": true, "open, schedule with no slots": true, "open, scheduled": true, "open, first entry deleted": true}},
	} {
		live, err := metrics.LiveHackathons(t.Context(), dbq.New(pool), at.now)
		if err != nil {
			t.Fatal(err)
		}
		if len(live) != 9 {
			t.Fatalf("%s: %d editions, want 9", at.name, len(live))
		}
		for _, e := range live {
			if e.JudgingActive != at.want[e.Edition] {
				t.Errorf("%s, %s: active %v, want %v", at.name, e.Edition, e.JudgingActive, at.want[e.Edition])
			}
		}
	}
}

func TestRefreshWithNoLiveEditionIsEmptyNotAnError(t *testing.T) {
	pool, _ := testdb.New(t)
	live, err := metrics.LiveHackathons(t.Context(), dbq.New(pool), time.Now())
	if err != nil || len(live) != 0 {
		t.Errorf("got %v, %v", live, err)
	}
}

func TestRefreshSetsTheMembershipGauges(t *testing.T) {
	pool, _ := testdb.New(t)
	term := membership.CurrentTerm(time.Now())
	next := membership.NextTerm(term)
	// Two with a running membership, one lapsed, one with no end date (counted by
	// neither). Three in the running semester and one in the next.
	for i, m := range []struct{ end, term string }{
		{"now() + interval '30 days'", term},
		{"now() + interval '30 days'", term},
		{"now() - interval '1 day'", term},
		{"NULL", next},
	} {
		id := string(rune('a' + i))
		exec(t, pool, `INSERT INTO "user" (id, email) VALUES ($1, $2)`, id, id+"@example.com")
		exec(t, pool, `INSERT INTO member (user_id, first_name, last_name, membership_start_date, membership_end_date, bootcamp_term) VALUES ($1, 'f', 'l', now(), `+m.end+`, $2)`, id, m.term)
	}
	exec(t, pool, `INSERT INTO member_resume (user_id, storage_key, file_name, size_bytes) VALUES ('a', 'k1', 'a.pdf', 100), ('b', 'k2', 'b.pdf', 50)`)

	metrics.NewRefresher(pool).Refresh(t.Context())

	wantGauge(t, "dsgt_members_active", nil, 2)
	wantGauge(t, "dsgt_members_lapsed", nil, 1)
	wantGauge(t, "dsgt_resumes_stored", nil, 2)
	wantGauge(t, "dsgt_resume_bytes_stored", nil, 150)
	// Only the running semester has a series.
	wantGauge(t, "dsgt_bootcamp_enrolled", map[string]string{"term": term}, 3)
	if other := metric(t, "dsgt_bootcamp_enrolled", map[string]string{"term": next}); other != nil {
		t.Errorf("the next semester has a series: %v", other)
	}
}

// Stale gauges beat a 500 on the scrape endpoint: a failed refresh leaves the
// previous values and counts the failure.
func TestAFailedRefreshKeepsTheLastValuesAndCountsTheFailure(t *testing.T) {
	pool, _ := testdb.New(t)
	exec(t, pool, `INSERT INTO "user" (id, email) VALUES ('a', 'a@example.com')`)
	exec(t, pool, `INSERT INTO member (user_id, first_name, last_name, membership_start_date, membership_end_date) VALUES ('a', 'f', 'l', now(), now() + interval '30 days')`)
	metrics.NewRefresher(pool).Refresh(t.Context())
	wantGauge(t, "dsgt_members_active", nil, 1)
	failures := func() float64 {
		m := metric(t, "dsgt_metrics_refresh_failures_total", nil)
		return m.GetCounter().GetValue()
	}
	before := failures()

	exec(t, pool, `ALTER TABLE member_resume RENAME TO member_resume_gone`)
	exec(t, pool, `UPDATE member SET membership_end_date = now() - interval '1 day'`)
	metrics.NewRefresher(pool).Refresh(t.Context())

	wantGauge(t, "dsgt_members_active", nil, 1)
	if got := failures() - before; got != 1 {
		t.Errorf("failures rose by %v, want 1", got)
	}
}

// A scrape loop must not become a query loop: a second refresh inside a minute
// reads nothing.
func TestRefreshRunsAtMostOncePerMinute(t *testing.T) {
	pool, _ := testdb.New(t)
	r := metrics.NewRefresher(pool)
	r.Refresh(t.Context())
	wantGauge(t, "dsgt_members_active", nil, 0)

	exec(t, pool, `INSERT INTO "user" (id, email) VALUES ('a', 'a@example.com')`)
	exec(t, pool, `INSERT INTO member (user_id, first_name, last_name, membership_start_date, membership_end_date) VALUES ('a', 'f', 'l', now(), now() + interval '30 days')`)
	r.Refresh(t.Context())
	wantGauge(t, "dsgt_members_active", nil, 0)

	metrics.NewRefresher(pool).Refresh(t.Context())
	wantGauge(t, "dsgt_members_active", nil, 1)
}

func TestHackathonRulesAlertOnIdleJudging(t *testing.T) {
	b, err := os.ReadFile("../../../../monitoring/rules/hackathon.yml")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"alert: HackathonJudgingIdle", "dsgt_hackathon_judging_active", "dsgt_hackathon_judging_projects", "dsgt_hackathon_votes", "for: 30m"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("hackathon.yml lacks %q", want)
		}
	}
}
