// ports: packages/api/src/.internal-tests/hackathon-admin-edge.test.ts (Day-of dashboard)
package admin_test

import (
	"fmt"
	"testing"

	"connectrpc.com/connect"

	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
)

// hackathon makes an edition in the status and returns its id.
func (r *rig) hackathon(t *testing.T, name, status string) string {
	t.Helper()
	var id string
	r.scan(t, `INSERT INTO hackathon (name, start_date, end_date, status) VALUES ($1, now(), now() + interval '2 days', $2) RETURNING id`, name, status)(&id)
	return id
}

// participants registers n new people to the edition with the registration status,
// and returns their ids.
func (r *rig) participants(t *testing.T, hackathon, status string, n int) []string {
	t.Helper()
	ids := make([]string, n)
	for i := range ids {
		user := fmt.Sprintf("p-%s-%s-%d", hackathon[:8], status, i)
		r.user(t, user)
		r.scan(t, `INSERT INTO hackathon_participant (hackathon_id, user_id, registration_status) VALUES ($1, $2, $3) RETURNING id`, hackathon, user, status)(&ids[i])
	}
	return ids
}

func TestTheOverviewCountsEachKindOfCheckInApartAndTodayOnly(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "staff", "admin")
	r.user(t, "p")
	r.user(t, "p2")
	open, running := r.hackathon(t, "Open", "open"), r.hackathon(t, "Running", "in_progress")
	r.hackathon(t, "Closed", "closed")
	r.hackathon(t, "Done", "completed")
	people := r.participants(t, open, "approved", 3)
	r.participants(t, running, "pending", 1)

	// A hackathon badge scan lands in hackathon_event_attendee: three today, one two days ago.
	var scanEvent string
	r.scan(t, `INSERT INTO hackathon_event (hackathon_id, name, type, location, start_time, end_time) VALUES ($1, 'Lunch', 'meal', 'hall', now(), now()) RETURNING id`, open)(&scanEvent)
	for _, p := range people {
		r.exec(t, `INSERT INTO hackathon_event_attendee (event_id, participant_id) VALUES ($1, $2)`, scanEvent, p)
	}
	var oldEvent string
	r.scan(t, `INSERT INTO hackathon_event (hackathon_id, name, type, location, start_time, end_time) VALUES ($1, 'Old', 'meal', 'hall', now(), now()) RETURNING id`, open)(&oldEvent)
	r.exec(t, `INSERT INTO hackathon_event_attendee (event_id, participant_id, checked_in_at) VALUES ($1, $2, now() - interval '2 days')`, oldEvent, people[0])

	// A club door check-in lands in event_check_in: two today, one two days ago. Bootcamp sessions are not club events.
	var club, bootcamp string
	r.scan(t, `INSERT INTO event (title, event_date, qr_code, created_by_id) VALUES ('Club', now(), 'qr-club', 'staff') RETURNING id`)(&club)
	r.scan(t, `INSERT INTO event (title, event_date, qr_code, created_by_id, bootcamp_term) VALUES ('Session', now(), 'qr-boot', 'staff', '2026-fall') RETURNING id`)(&bootcamp)
	// Not held yet, so not counted.
	r.exec(t, `INSERT INTO event (title, event_date, qr_code, created_by_id) VALUES ('Later', now() + interval '1 day', 'qr-later', 'staff')`)
	r.exec(t, `INSERT INTO event_check_in (event_id, user_id) VALUES ($1, 'staff'), ($2, 'staff')`, club, bootcamp)
	r.exec(t, `INSERT INTO event_check_in (event_id, user_id, checked_in_at) VALUES ($1, 'p', now() - interval '2 days')`, club)

	get := func() *queryv1.AdminServiceAnalyticsOverviewResponse {
		res, err := r.as("staff").AnalyticsOverview(t.Context(), connect.NewRequest(&queryv1.AdminServiceAnalyticsOverviewRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg
	}
	got := get()
	if got.TotalParticipants != 4 || got.TotalEvents != 1 || got.TotalHackathons != 2 || got.BadgeScansToday != 3 || got.DoorCheckinsToday != 2 || got.CheckinsToday != 5 {
		t.Errorf("got %v", got)
	}

	// The page polls, so the numbers are kept 15 seconds.
	r.exec(t, `INSERT INTO event_check_in (event_id, user_id) VALUES ($1, 'p2')`, club)
	if again := get(); again.DoorCheckinsToday != 2 {
		t.Errorf("the overview was not kept: %v", again)
	}
}

func TestTheLiveEditionsCarryEachRegistrationStatusAndLeaveOutAFinishedOne(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "staff", "moderator")
	open, done := r.hackathon(t, "Hacklytics Open", "open"), r.hackathon(t, "Hacklytics Done", "completed")
	people := r.participants(t, open, "approved", 2)
	r.participants(t, open, "pending", 1)
	r.participants(t, done, "approved", 5)
	r.exec(t, `INSERT INTO judging_config (hackathon_id, state) VALUES ($1, 'open')`, open)
	r.exec(t, `INSERT INTO hackathon_project (hackathon_id, name, description, status) VALUES ($1, 'a', 'd', 'submitted'), ($1, 'b', 'd', 'draft')`, open)
	var event string
	r.scan(t, `INSERT INTO hackathon_event (hackathon_id, name, type, location, start_time, end_time) VALUES ($1, 'Lunch', 'meal', 'hall', now(), now()) RETURNING id`, open)(&event)
	r.exec(t, `INSERT INTO hackathon_event_attendee (event_id, participant_id) VALUES ($1, $2)`, event, people[0])

	res, err := r.as("staff").HackathonLive(t.Context(), connect.NewRequest(&queryv1.AdminServiceHackathonLiveRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Msg.Items) != 1 {
		t.Fatalf("got %v, want the open edition alone", res.Msg)
	}
	e := res.Msg.Items[0]
	want := map[string]int32{"pending": 1, "approved": 2, "rejected": 0, "waitlisted": 0, "checked_in": 0}
	if e.Edition != "Hacklytics Open" || e.Phase != "open" || !e.JudgingActive || e.Projects != 1 || e.CheckinsToday != 1 || e.JudgingProjects != 0 || e.Votes != 0 {
		t.Errorf("got %v", e)
	}
	for status, n := range want {
		if got, ok := e.Participants[status]; !ok || got != n {
			t.Errorf("%s: got %d (present: %v), want %d", status, got, ok, n)
		}
	}
	if len(e.Participants) != len(want) {
		t.Errorf("participants %v", e.Participants)
	}
}

func TestGrowthIsServedAndKeptFiveMinutes(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "staff", "admin")
	join := func(id string) {
		r.user(t, id)
		r.exec(t, `INSERT INTO member (user_id, first_name, last_name, membership_start_date, membership_end_date, bootcamp_member) VALUES ($1, 'A', 'B', now(), now() + interval '30 days', true)`, id)
	}
	get := func() *queryv1.AdminServiceGrowthResponse {
		res, err := r.as("staff").Growth(t.Context(), connect.NewRequest(&queryv1.AdminServiceGrowthRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg
	}
	join("m1")
	join("m2")
	got := get()
	if now := got.Months[11]; len(got.Months) != 12 || now.Joined != 2 || now.JoinedBootcamp != 2 || now.Members != 2 || got.Totals.Members != 2 || got.Totals.ActiveMembers != 2 {
		t.Errorf("got %v", got)
	}
	join("m3")
	if again := get(); again.Totals.Members != 2 {
		t.Errorf("the numbers were not kept: %v", again.Totals)
	}
}
