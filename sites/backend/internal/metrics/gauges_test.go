// ports: packages/api/src/services/hackathon-metrics.test.ts
package metrics_test

import (
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	"github.com/DataScience-GT/query/sites/backend/internal/jstime"
	"github.com/DataScience-GT/query/sites/backend/internal/metrics"
	"github.com/DataScience-GT/query/sites/backend/internal/testdb"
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

// editionRows builds one edition with users, participants, projects, a check-in
// event, judging projects and votes. The counts a gauge should show are in the
// test; what a gauge must leave out is here too: a draft and a withdrawn project,
// a scan from before midnight Eastern, a withdrawn judging project and its vote.
func editionRows(t *testing.T, pool *pgxpool.Pool, edition, status string) string {
	t.Helper()
	var id string
	err := pool.QueryRow(t.Context(),
		`INSERT INTO hackathon (name, start_date, end_date, status, judging_active) VALUES ($1, now(), now() + interval '2 days', $2, true) RETURNING id`,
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
	exec(t, pool, `INSERT INTO "user" (id, email) VALUES ($1, $2)`, "judge"+id, "judge"+id+"@example.com")
	var judge string
	if err := pool.QueryRow(t.Context(), `INSERT INTO judge (user_id, hackathon_id) VALUES ($1, $2) RETURNING id`, "judge"+id, id).Scan(&judge); err != nil {
		t.Fatal(err)
	}
	for table, withdrawn := range []string{"NULL", "NULL", "now()"} {
		var project string
		if err := pool.QueryRow(t.Context(),
			`INSERT INTO judging_project (hackathon_id, name, table_number, withdrawn_at) VALUES ($1, 'j', $2, `+withdrawn+`) RETURNING id`,
			id, table+1).Scan(&project); err != nil {
			t.Fatal(err)
		}
		exec(t, pool, `INSERT INTO judge_vote (judge_id, project_id, score) VALUES ($1, $2, 8)`, judge, project)
	}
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

func TestRefreshWithNoLiveEditionIsEmptyNotAnError(t *testing.T) {
	pool, _ := testdb.New(t)
	live, err := metrics.LiveHackathons(t.Context(), dbq.New(pool), time.Now())
	if err != nil || len(live) != 0 {
		t.Errorf("got %v, %v", live, err)
	}
}

func TestRefreshSetsTheMembershipAndPaymentGauges(t *testing.T) {
	pool, _ := testdb.New(t)
	year := time.Now().In(jstime.Eastern).Year()
	// Two with a running term, one lapsed, one with no end date (counted by
	// neither). Three in each of two terms: only the current one has a series.
	for i, m := range []struct{ end, term string }{
		{"now() + interval '30 days'", "-spring"},
		{"now() + interval '30 days'", "-spring"},
		{"now() - interval '1 day'", "-spring"},
		{"NULL", "-fall"},
	} {
		id := string(rune('a' + i))
		exec(t, pool, `INSERT INTO "user" (id, email) VALUES ($1, $2)`, id, id+"@example.com")
		exec(t, pool, `INSERT INTO member (user_id, first_name, last_name, membership_start_date, membership_end_date, bootcamp_term) VALUES ($1, 'f', 'l', now(), `+m.end+`, $2)`, id, itoa(year)+m.term)
	}
	// Plan rides on the payment's metadata: none is a year, so is JSON with no
	// plan; text that is not JSON is left out; a pending or linked payment is not
	// unlinked.
	for i, p := range []struct{ status, linked, metadata string }{
		{"paid", "NULL", "NULL"},
		{"paid", "NULL", `'{"plan":"semester"}'`},
		{"paid", "NULL", `'{}'`},
		{"paid", "'a'", `'{"plan":"semester"}'`},
		{"paid", "NULL", `'not json'`},
		{"pending", "NULL", `'{"plan":"semester"}'`},
	} {
		exec(t, pool, `INSERT INTO stripe_payment (stripe_session_id, customer_email, payment_status, linked_user_id, metadata) VALUES ($1, 'c@example.com', $2, `+p.linked+`, `+p.metadata+`)`, itoa(i), p.status)
	}
	exec(t, pool, `INSERT INTO member_resume (user_id, storage_key, file_name, size_bytes) VALUES ('a', 'k1', 'a.pdf', 100), ('b', 'k2', 'b.pdf', 50)`)

	metrics.NewRefresher(pool).Refresh(t.Context())

	wantGauge(t, "dsgt_members_active", nil, 2)
	wantGauge(t, "dsgt_members_lapsed", nil, 1)
	wantGauge(t, "dsgt_payments_unlinked", nil, 4)
	wantGauge(t, "dsgt_payments_by_plan", map[string]string{"plan": "annual"}, 2)
	wantGauge(t, "dsgt_payments_by_plan", map[string]string{"plan": "semester"}, 2)
	wantGauge(t, "dsgt_resumes_stored", nil, 2)
	wantGauge(t, "dsgt_resume_bytes_stored", nil, 150)
	// The term is read in Eastern time: whichever is current, it is the only series.
	spring := metric(t, "dsgt_bootcamp_enrolled", map[string]string{"term": itoa(year) + "-spring"})
	fall := metric(t, "dsgt_bootcamp_enrolled", map[string]string{"term": itoa(year) + "-fall"})
	if (spring == nil) == (fall == nil) {
		t.Fatalf("want one term's series, got spring %v and fall %v", spring, fall)
	}
	if spring != nil && spring.GetGauge().GetValue() != 3 || fall != nil && fall.GetGauge().GetValue() != 1 {
		t.Errorf("enrolled: spring %v, fall %v", spring, fall)
	}
}

// Stale gauges beat a 500 on the scrape endpoint: a failed refresh leaves the
// previous values and counts the failure. One unparseable object fails it.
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

	exec(t, pool, `INSERT INTO stripe_payment (stripe_session_id, customer_email, payment_status, metadata) VALUES ('bad', 'c@example.com', 'paid', '{oops')`)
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

func itoa(n int) string { return strconv.Itoa(n) }
