// ports: packages/api/src/.internal-tests/club-attendance.test.ts
package clubevent_test

import (
	"testing"
	"time"

	"connectrpc.com/connect"

	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/clubevent"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/rpctest"
)

func metrics(t *testing.T, r *rig, as string, rng *string) (*queryv1.ClubEventServiceAttendanceMetricsResponse, error) {
	t.Helper()
	res, err := r.as(as).AttendanceMetrics(t.Context(), connect.NewRequest(&queryv1.ClubEventServiceAttendanceMetricsRequest{Range: rng}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

// attended is four check-ins at two held meetings, by three people: a member, an
// account that is no member, and an account with no name, and one more active
// member who came to nothing.
func attended(t *testing.T, r *rig) (kickoff, info string) {
	t.Helper()
	now := time.Now()
	kickoff, _ = r.event(t, seed{title: "Kickoff", date: now.Add(-3 * day), location: ptr("Klaus 1443"), cap: ptr(40)})
	info, _ = r.event(t, seed{title: "Info session", date: now.Add(-10 * day)})
	r.event(t, seed{title: "Next week", date: now.Add(7 * day)})
	r.event(t, seed{title: "Bootcamp week 1", date: now.Add(-2 * day), week: ptr(1), term: ptr("2026-fall"), bootcampOnly: true})

	r.member(t, "u1", true, nil)
	r.exec(t, `UPDATE "user" SET name = 'ada99', email = 'ada@example.com' WHERE id = 'u1'`)
	r.exec(t, `INSERT INTO "user" (id, email, name) VALUES ('u2', 'grace@example.com', 'Grace Hopper'), ('u3', 'anon@example.com', NULL)`)
	r.member(t, "u4", true, nil)
	for _, c := range [][2]string{{kickoff, "u1"}, {info, "u1"}, {kickoff, "u2"}, {kickoff, "u3"}} {
		r.exec(t, `INSERT INTO event_check_in (event_id, user_id) VALUES ($1, $2)`, c[0], c[1])
	}
	return kickoff, info
}

func TestAttendanceMetricsGivesAnAdminTheSummaryTheEventsAndThePeople(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.admin(t, "admin_user", "admin")
	kickoff, info := attended(t, r)

	got, err := metrics(t, r, "admin_user", ptr("all"))
	if err != nil {
		t.Fatal(err)
	}
	if got.From != nil {
		t.Errorf("from = %v, want none for all", got.From)
	}
	want := &queryv1.ClubEventServiceAttendanceSummary{EventsHeld: 2, CheckIns: 4, UniqueAttendees: 3, AveragePerEvent: 2, ActiveMembers: 2, ActiveMembersAttended: 1}
	if got.Summary.String() != want.String() {
		t.Errorf("summary %v, want %v", got.Summary, want)
	}
	// Newest first, with the turnout of each, and neither the future meeting nor the
	// bootcamp session.
	if len(got.Events) != 2 || got.Events[0].Id != kickoff || got.Events[1].Id != info || got.Events[0].CheckIns != 3 || got.Events[1].CheckIns != 1 ||
		got.Events[0].GetLocation() != "Klaus 1443" || got.Events[0].GetMaxCheckIns() != 40 || got.Events[1].Location != nil {
		t.Errorf("events %v", got.Events)
	}
	// Most meetings first. The member's name first, then the account's, then a
	// placeholder.
	var names []string
	for _, p := range got.People {
		names = append(names, p.Name)
	}
	if len(names) != 3 || names[0] != "Ada Lovelace" || names[1] != "Grace Hopper" || names[2] != "Unknown" {
		t.Errorf("people %v", names)
	}
	if p := got.People[0]; p.UserId != "u1" || !p.IsMember || p.EventsAttended != 2 || p.Email != "ada@example.com" || !p.LastAttended.AsTime().After(time.Now().Add(-4*day)) {
		t.Errorf("first person %v", p)
	}
	if p := got.People[1]; p.IsMember || p.EventsAttended != 1 {
		t.Errorf("second person %v", p)
	}
}

func TestAttendanceMetricsDefaultsToThisTermAndStartsAtItsFirstDay(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.admin(t, "admin_user", "admin")

	got, err := metrics(t, r, "admin_user", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.From == nil || got.From.AsTime().After(time.Now()) || got.Summary.EventsHeld != 0 || got.Summary.AveragePerEvent != 0 {
		t.Errorf("got %v", got)
	}
	if got.From.AsTime().Equal(clubevent.TermStart(time.Now())) != true {
		t.Errorf("from %v, want %v", got.From.AsTime(), clubevent.TermStart(time.Now()))
	}
}

func TestAttendanceMetricsRangeNinetyDaysAndTermCutOldMeetings(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.admin(t, "admin_user", "admin")
	now := time.Now()
	r.event(t, seed{title: "recent", date: now.Add(-2 * day)})
	r.event(t, seed{title: "two months ago", date: now.Add(-60 * day)})
	r.event(t, seed{title: "last year", date: now.Add(-400 * day)})

	held := func(rng string) int {
		got, err := metrics(t, r, "admin_user", &rng)
		if err != nil {
			t.Fatal(err)
		}
		return int(got.Summary.EventsHeld)
	}
	if n := held("90d"); n != 2 {
		t.Errorf("90d: %d meetings, want 2", n)
	}
	if n := held("all"); n != 3 {
		t.Errorf("all: %d meetings, want 3", n)
	}
	if n := held("term"); n < 1 || n > 2 {
		t.Errorf("term: %d meetings, want the recent one and at most the one two months back", n)
	}
}

func TestAttendanceMetricsIsRefusedToAnyoneWhoIsNotFullStaff(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "member_user")
	r.admin(t, "volunteer_user", "volunteer")

	_, err := metrics(t, r, "member_user", ptr("term"))
	rpctest.Refused(t, "no staff row", err, connect.CodePermissionDenied, "Admin access required")
	// A volunteer staffs the scanner on the same page but does not get the roster of
	// everyone who ever attended.
	_, err = metrics(t, r, "volunteer_user", ptr("term"))
	rpctest.Refused(t, "volunteer", err, connect.CodePermissionDenied, "Admin access required")
}

func TestAttendanceMetricsLetsAReadOnlyBugTesterRunIt(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.admin(t, "tester", "bug_tester")
	attended(t, r)

	got, err := metrics(t, r, "tester", ptr("90d"))
	if err != nil || got.Summary.CheckIns != 4 {
		t.Errorf("got %v, %v", got, err)
	}
}

func TestAttendanceMetricsRejectsAnUnknownRange(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.admin(t, "admin_user", "admin")
	_, err := metrics(t, r, "admin_user", ptr("forever"))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("got %v, want invalid_argument", err)
	}
}

// The term starts when the term CurrentTerm names does, in Atlanta: spring on Jan 1
// and fall on Jun 1, each at its own fixed offset.
func TestTermStart(t *testing.T) {
	t.Parallel()
	eastern, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		now  time.Time
		want string
	}{
		{time.Date(2026, 3, 10, 12, 0, 0, 0, eastern), "2026-01-01T00:00:00-05:00"},
		{time.Date(2026, 5, 31, 23, 59, 0, 0, eastern), "2026-01-01T00:00:00-05:00"},
		// 8pm Eastern on May 31 is already June in UTC, and still spring.
		{time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC).Add(-time.Second), "2026-01-01T00:00:00-05:00"},
		{time.Date(2026, 6, 1, 0, 0, 0, 0, eastern), "2026-06-01T00:00:00-04:00"},
		{time.Date(2026, 12, 31, 12, 0, 0, 0, eastern), "2026-06-01T00:00:00-04:00"},
	} {
		if got := clubevent.TermStart(tc.now).Format(time.RFC3339); got != tc.want {
			t.Errorf("TermStart(%v) = %s, want %s", tc.now, got, tc.want)
		}
	}
}
