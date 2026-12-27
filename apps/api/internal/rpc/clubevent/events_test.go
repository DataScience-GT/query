// ports: packages/api/src/.internal-tests/qr-checkin.test.ts (closes the door for scanners and for the public list in one toggle, Check-in cache invalidation, Editing a club event)
// ports: packages/api/src/.internal-tests/routers.test.ts (3. Over-Fetching and Leakage Protections: the events cases; should create a new event)
// ports: packages/api/src/.internal-tests/derived-counts.db.test.ts (events.list returns the row count)
// ports: packages/api/src/.internal-tests/hot-path-round-trips.db.test.ts (events.list reads the list and the check-in counts in one round trip)
package clubevent_test

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/membership"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/rpctest"
	"github.com/DataScience-GT/query/apps/api/internal/testdb"
)

func list(t *testing.T, r *rig, as string) []*queryv1.ClubEventServicePublicEvent {
	t.Helper()
	res, err := r.as(as).List(t.Context(), connect.NewRequest(&queryv1.ClubEventServiceListRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg.Items
}

func byTitle(items []*queryv1.ClubEventServicePublicEvent, title string) *queryv1.ClubEventServicePublicEvent {
	for _, e := range items {
		if e.Title == title {
			return e
		}
	}
	return nil
}

// The public list carries no door QR code, officer id or bootcamp term: they are
// not in the message, so they cannot be in the JSON.
func TestListStripsTheQRCodeAndOfficerIDs(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.event(t, seed{title: "Keynote Speech", qr: "secret_qr_code_123"})

	reply := r.call(t.Context(), t, "/query.v1.ClubEventService/List", "", `{}`)
	if reply.Code != 200 {
		t.Fatalf("status %d: %s", reply.Code, reply.Body)
	}
	var body struct{ Items []map[string]any }
	if err := json.Unmarshal(reply.Body.Bytes(), &body); err != nil || len(body.Items) != 1 {
		t.Fatalf("body %s: %v", reply.Body, err)
	}
	for _, field := range []string{"qrCode", "qr_code", "createdById", "createdBy", "bootcampTerm", "bootcampOnly"} {
		if _, there := body.Items[0][field]; there {
			t.Errorf("the public list has %q", field)
		}
	}
	if body.Items[0]["title"] != "Keynote Speech" || reply.Body.String() == "" {
		t.Errorf("got %v", body.Items[0])
	}
}

func TestListKeepsTheBootcampRoomOutOfThePublicList(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	term := "2026-fall"
	r.event(t, seed{title: "Bootcamp week 3", location: new("Klaus 2443"), week: new(3), term: &term, bootcampOnly: true})
	r.event(t, seed{title: "Club night", location: new("Student Center")})

	items := list(t, r, "")
	if got := byTitle(items, "Bootcamp week 3"); got == nil || got.Location != nil || got.GetKind() != "bootcamp" || got.GetBootcampWeek() != 3 {
		t.Errorf("bootcamp session: %v", got)
	}
	if got := byTitle(items, "Club night"); got == nil || got.GetLocation() != "Student Center" || got.GetKind() != "club" {
		t.Errorf("club event: %v", got)
	}
}

// Staff date the next semester's sessions ahead. The public list shows them once
// it starts.
func TestListLeavesOutTheSessionsOfASemesterNotStarted(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.admin(t, "admin_user", "admin")
	current := membership.CurrentTerm(time.Now())
	next := membership.NextTerm(current)
	r.event(t, seed{title: "running", week: new(1), term: &current})
	r.event(t, seed{title: "later", week: new(1), term: &next})

	if items := list(t, r, ""); len(items) != 1 || items[0].Title != "running" {
		t.Errorf("public list %v", items)
	}
	all, err := r.as("admin_user").ListAll(t.Context(), connect.NewRequest(&queryv1.ClubEventServiceListAllRequest{}))
	if err != nil || len(all.Msg.Items) != 2 {
		t.Errorf("staff list %v, %v", all, err)
	}
}

// The list is the fifty newest, newest first, each with its rows counted.
func TestListIsTheFiftyNewestWithTheirCheckInCounts(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	now := time.Now()
	for i := range 55 {
		r.event(t, seed{title: fmt.Sprintf("event %02d", i), date: now.Add(time.Duration(i) * hour)})
	}
	for _, u := range []string{"u0", "u1", "u2"} {
		r.user(t, u)
	}
	var newest string
	if err := r.pool.QueryRow(t.Context(), `SELECT id FROM event WHERE title = 'event 54'`).Scan(&newest); err != nil {
		t.Fatal(err)
	}
	for _, u := range []string{"u0", "u1", "u2"} {
		r.exec(t, `INSERT INTO event_check_in (event_id, user_id) VALUES ($1, $2)`, newest, u)
	}

	items := list(t, r, "")
	if len(items) != 50 || items[0].Title != "event 54" || items[49].Title != "event 05" {
		t.Fatalf("%d items from %q to %q", len(items), items[0].Title, items[len(items)-1].Title)
	}
	if items[0].CurrentCheckIns != 3 || items[1].CurrentCheckIns != 0 {
		t.Errorf("counts %d and %d, want 3 and 0", items[0].CurrentCheckIns, items[1].CurrentCheckIns)
	}
}

// The list is open for a door that is on and an event that began less than a day
// ago. It is judged on every call, though the rows are kept for 30 seconds.
func TestListStatusIsOpenOnlyForALiveDoorInsideTheDay(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.event(t, seed{title: "open now"})
	r.event(t, seed{title: "door off", closed: true})
	r.event(t, seed{title: "last night", date: time.Now().Add(-20 * hour)})
	r.event(t, seed{title: "months ago", date: time.Now().Add(-60 * day)})

	items := list(t, r, "")
	for title, want := range map[string]string{"open now": "open", "door off": "closed", "last night": "open", "months ago": "closed"} {
		if got := byTitle(items, title); got == nil || got.Status != want {
			t.Errorf("%s: %v, want %s", title, got, want)
		}
	}
}

// One toggle closes the door and the public list that is kept for 30 seconds.
func TestToggleCheckInEvictsTheCachedPublicList(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.admin(t, "admin_user", "admin")
	id, _ := r.event(t, seed{title: "meeting"})

	if got := byTitle(list(t, r, ""), "meeting"); got == nil || got.Status != "open" {
		t.Fatalf("before: %v", got)
	}
	// A write that bypasses the service leaves the kept list standing.
	r.exec(t, `UPDATE event SET check_in_enabled = false WHERE id = $1`, id)
	if got := byTitle(list(t, r, ""), "meeting"); got.Status != "open" {
		t.Fatalf("the list was not kept: %v", got)
	}

	if _, err := r.as("admin_user").ToggleCheckIn(t.Context(), connect.NewRequest(&queryv1.ClubEventServiceToggleCheckInRequest{EventId: id, Enabled: false})); err != nil {
		t.Fatal(err)
	}
	if got := byTitle(list(t, r, ""), "meeting"); got.Status != "closed" {
		t.Errorf("after the toggle: %v", got)
	}
}

// Every write clears event*, which the real keys of the lists, a member's events
// and their stats all fall under.
func TestAWriteEvictsEveryEventKey(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.admin(t, "admin_user", "admin")
	r.user(t, "member_user")
	_, qr := r.event(t, seed{title: "meeting"})

	list(t, r, "")
	if _, err := r.as("admin_user").ListAll(t.Context(), connect.NewRequest(&queryv1.ClubEventServiceListAllRequest{})); err != nil {
		t.Fatal(err)
	}
	stats := func() int32 {
		res, err := r.as("member_user").MyStats(t.Context(), connect.NewRequest(&queryv1.ClubEventServiceMyStatsRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg.TotalEvents
	}
	if stats() != 0 {
		t.Fatal("stats before")
	}

	if _, err := checkIn(t, r, "member_user", qr); err != nil {
		t.Fatal(err)
	}
	if got := stats(); got != 1 {
		t.Errorf("stats after a check-in = %d, want 1: the member who scanned must see it", got)
	}
	if got := byTitle(list(t, r, ""), "meeting"); got.CurrentCheckIns != 1 {
		t.Errorf("list count = %d, want 1", got.CurrentCheckIns)
	}
	all, err := r.as("admin_user").ListAll(t.Context(), connect.NewRequest(&queryv1.ClubEventServiceListAllRequest{}))
	if err != nil || all.Msg.Items[0].GetCurrentCheckIns() != 1 {
		t.Errorf("listAll after a check-in: %v, %v", all, err)
	}
}

func TestListAllRetainsTheQRCodeForStaffAndBlanksItForABugTester(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.admin(t, "admin_user", "admin")
	r.admin(t, "tester", "bug_tester")
	r.user(t, "member_user")
	r.event(t, seed{title: "Keynote Speech", qr: "secret_qr_code_123"})
	listAll := func(as string) (*queryv1.ClubEventServiceListAllResponse, error) {
		res, err := r.as(as).ListAll(t.Context(), connect.NewRequest(&queryv1.ClubEventServiceListAllRequest{}))
		if err != nil {
			return nil, err
		}
		return res.Msg, nil
	}

	// The tester goes second, so a shared cache entry made for staff must not leak.
	staff, err := listAll("admin_user")
	if err != nil || len(staff.Items) != 1 || staff.Items[0].QrCode != "secret_qr_code_123" || staff.Items[0].GetCreatedBy().GetEmail() != "officer@gatech.edu" {
		t.Fatalf("staff: %v, %v", staff, err)
	}
	tester, err := listAll("tester")
	if err != nil || tester.Items[0].QrCode != "" || tester.Items[0].Title != "Keynote Speech" {
		t.Errorf("bug tester: %v, %v", tester, err)
	}
	staff, _ = listAll("admin_user")
	if staff.Items[0].QrCode != "secret_qr_code_123" {
		t.Error("the bug tester's blank code reached staff")
	}
	_, err = listAll("member_user")
	rpctest.Refused(t, "member", err, connect.CodePermissionDenied, "Admin access required")
}

func TestGetByIdListsEveryCheckInNewestFirst(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.admin(t, "admin_user", "admin")
	r.admin(t, "tester", "bug_tester")
	r.member(t, "member_user", true, nil)
	r.exec(t, `INSERT INTO "user" (id, email, name, image) VALUES ('guest_user', 'guest@gatech.edu', 'Guest', 'https://example.com/g.png')`)
	id, qr := r.event(t, seed{title: "meeting"})
	if _, err := checkIn(t, r, "member_user", qr); err != nil {
		t.Fatal(err)
	}
	r.exec(t, `INSERT INTO event_check_in (event_id, user_id, check_in_method, checked_in_at) VALUES ($1, 'guest_user', 'manual', now() + interval '1 minute')`, id)

	res, err := r.as("admin_user").GetById(t.Context(), connect.NewRequest(&queryv1.ClubEventServiceGetByIdRequest{Id: id}))
	if err != nil {
		t.Fatal(err)
	}
	got := res.Msg
	if got.Event.QrCode != qr || got.Event.GetCurrentCheckIns() != 2 || len(got.CheckIns) != 2 {
		t.Fatalf("got %v", got)
	}
	first, second := got.CheckIns[0], got.CheckIns[1]
	if first.UserId != "guest_user" || first.CheckInMethod != "manual" || first.Member != nil || first.User.GetImage() != "https://example.com/g.png" || first.User.GetName() != "Guest" {
		t.Errorf("newest: %v", first)
	}
	if second.UserId != "member_user" || second.Member.GetFirstName() != "Ada" || second.Member.GetLastName() != "Lovelace" || second.MemberId == nil {
		t.Errorf("oldest: %v", second)
	}

	blind, err := r.as("tester").GetById(t.Context(), connect.NewRequest(&queryv1.ClubEventServiceGetByIdRequest{Id: id}))
	if err != nil || blind.Msg.Event.QrCode != "" || blind.Msg.Event.GetCurrentCheckIns() != 2 {
		t.Errorf("bug tester: %v, %v", blind, err)
	}
	for _, checkIn := range blind.Msg.GetCheckIns() {
		if checkIn.User.GetEmail() != "" {
			t.Errorf("the bug tester got an address: %v", checkIn.User)
		}
	}
	_, err = r.as("admin_user").GetById(t.Context(), connect.NewRequest(&queryv1.ClubEventServiceGetByIdRequest{Id: "00000000-0000-4000-8000-000000000001"}))
	rpctest.Refused(t, "missing", err, connect.CodeNotFound, "Event not found")
}

func TestAttendeesPagesTheRosterAndCountsAll(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.admin(t, "officer_user", "admin")
	id, _ := r.event(t, seed{})
	for i := range 5 {
		u := fmt.Sprintf("u%d", i)
		r.user(t, u)
		r.exec(t, `INSERT INTO event_check_in (event_id, user_id, checked_in_at) VALUES ($1, $2, now() - make_interval(mins => $3))`, id, u, i)
	}
	attendees := func(req *queryv1.ClubEventServiceAttendeesRequest) *queryv1.ClubEventServiceAttendeesResponse {
		req.EventId = id
		res, err := r.as("officer_user").Attendees(t.Context(), connect.NewRequest(req))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg
	}

	page := attendees(&queryv1.ClubEventServiceAttendeesRequest{Limit: new(int32(2)), Offset: new(int32(1))})
	if page.Matching != 5 || len(page.Attendees) != 2 || page.Attendees[0].UserId != "u1" || page.Attendees[1].UserId != "u2" || page.Attendees[0].User.GetEmail() != "u1@gatech.edu" {
		t.Errorf("page %v", page)
	}
	// The default page is fifty; past the end there are no rows but the total stays.
	if all := attendees(&queryv1.ClubEventServiceAttendeesRequest{}); len(all.Attendees) != 5 || all.Matching != 5 {
		t.Errorf("default page %v", all)
	}
	if past := attendees(&queryv1.ClubEventServiceAttendeesRequest{Offset: new(int32(9))}); len(past.Attendees) != 0 || past.Matching != 5 {
		t.Errorf("past the end %v", past)
	}
	for _, bad := range []*queryv1.ClubEventServiceAttendeesRequest{{EventId: id, Limit: new(int32(0))}, {EventId: id, Limit: new(int32(201))}, {EventId: id, Offset: new(int32(-1))}} {
		if _, err := r.as("officer_user").Attendees(t.Context(), connect.NewRequest(bad)); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%v: got %v, want invalid_argument", bad, err)
		}
	}
}

func TestMyEventsAreTheCallersOwnNewestFirstWithTheEvent(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "member_user")
	r.user(t, "other_user")
	_, first := r.event(t, seed{title: "first", location: new("Klaus")})
	_, second := r.event(t, seed{title: "second"})
	_, third := r.event(t, seed{title: "third"})
	for _, qr := range []string{first, second} {
		if _, err := checkIn(t, r, "member_user", qr); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := checkIn(t, r, "other_user", third); err != nil {
		t.Fatal(err)
	}

	res, err := r.as("member_user").MyEvents(t.Context(), connect.NewRequest(&queryv1.ClubEventServiceMyEventsRequest{}))
	if err != nil || len(res.Msg.Items) != 2 {
		t.Fatalf("got %v, %v", res, err)
	}
	if got := res.Msg.Items[0]; got.Event.Title != "second" || got.UserId != "member_user" || got.Event.GetKind() != "club" {
		t.Errorf("newest: %v", got)
	}
	if got := res.Msg.Items[1]; got.Event.Title != "first" || got.Event.GetLocation() != "Klaus" {
		t.Errorf("oldest: %v", got)
	}
	stats, err := r.as("member_user").MyStats(t.Context(), connect.NewRequest(&queryv1.ClubEventServiceMyStatsRequest{}))
	if err != nil || stats.Msg.TotalEvents != 2 {
		t.Errorf("stats %v, %v", stats, err)
	}
	none, err := r.as("member_user").MyEvents(t.Context(), connect.NewRequest(&queryv1.ClubEventServiceMyEventsRequest{}))
	if err != nil || len(none.Msg.Items) != 2 {
		t.Errorf("kept read: %v, %v", none, err)
	}
}

// events.list reads the list and the check-in counts in one round trip.
func TestListIsOneRoundTrip(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	id, _ := r.event(t, seed{title: "meeting"})
	for _, u := range []string{"u0", "u1"} {
		r.user(t, u)
		r.exec(t, `INSERT INTO event_check_in (event_id, user_id) VALUES ($1, $2)`, id, u)
	}

	ctx, trips := testdb.CountQueries(t.Context())
	reply := r.call(ctx, t, "/query.v1.ClubEventService/List", "", `{}`)
	if reply.Code != 200 {
		t.Fatalf("status %d: %s", reply.Code, reply.Body)
	}
	if n := trips(); n != 1 {
		t.Errorf("%d round trips, want 1", n)
	}
	var body struct {
		Items []struct{ CurrentCheckIns int }
	}
	if err := json.Unmarshal(reply.Body.Bytes(), &body); err != nil || len(body.Items) != 1 || body.Items[0].CurrentCheckIns != 2 {
		t.Errorf("body %s: %v", reply.Body, err)
	}
}

// A scan takes no more round trips than the TypeScript did, counting the begin and
// the commit of its transaction: six for an event with no cap (the event, the
// member and the check-in row read one after the other, then the insert), and two
// more for a cap (the row lock and the count).
func TestCheckInRoundTrips(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.member(t, "member_user", true, nil)
	_, qr := r.event(t, seed{})

	ctx, trips := testdb.CountQueries(t.Context())
	reply := r.call(ctx, t, "/query.v1.ClubEventService/CheckIn", "member_user", fmt.Sprintf(`{"qrCode":%q}`, qr))
	if reply.Code != 200 {
		t.Fatalf("status %d: %s", reply.Code, reply.Body)
	}
	if n := trips(); n > 6 {
		t.Errorf("%d round trips, want at most 6", n)
	}
	t.Logf("uncapped check-in: %d round trips", trips())

	r.user(t, "second_user")
	_, capped := r.event(t, seed{title: "capped", cap: new(10)})
	ctx, trips = testdb.CountQueries(t.Context())
	if reply := r.call(ctx, t, "/query.v1.ClubEventService/CheckIn", "second_user", fmt.Sprintf(`{"qrCode":%q}`, capped)); reply.Code != 200 {
		t.Fatalf("status %d: %s", reply.Code, reply.Body)
	}
	if n := trips(); n > 8 {
		t.Errorf("%d round trips for a capped event, want at most 8", n)
	}
	t.Logf("capped check-in: %d round trips", trips())
}

func TestCreateReturnsTheFullRowWithItsCode(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.admin(t, "admin_user", "admin")
	r.admin(t, "tester", "bug_tester")
	date := timestamppb.New(time.Now())

	res, err := r.as("admin_user").Create(t.Context(), connect.NewRequest(&queryv1.ClubEventServiceCreateRequest{Title: "General Meeting", EventDate: date, Description: new("Weekly"), Location: new("Klaus")}))
	if err != nil {
		t.Fatal(err)
	}
	if e := res.Msg.Event; e.Title != "General Meeting" || e.QrCode == "" || e.GetDescription() != "Weekly" || e.GetLocation() != "Klaus" || e.BootcampOnly {
		t.Errorf("got %v", e)
	}
	// The stored time is whole milliseconds, as a JavaScript Date held it.
	if got := res.Msg.Event.EventDate.AsTime(); got.Nanosecond()%1_000_000 != 0 {
		t.Errorf("event date %v is finer than a millisecond", got)
	}

	for name, req := range map[string]*queryv1.ClubEventServiceCreateRequest{
		"no title":      {EventDate: date},
		"long title":    {Title: string(make([]byte, 201)), EventDate: date},
		"no date":       {Title: "x"},
		"week 53":       {Title: "x", EventDate: date, BootcampWeek: new(int32(53))},
		"zero capacity": {Title: "x", EventDate: date, MaxCheckIns: new(int32(0))},
	} {
		if _, err := r.as("admin_user").Create(t.Context(), connect.NewRequest(req)); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: got %v, want invalid_argument", name, err)
		}
	}
	// A bug tester reads; it does not write.
	_, err = r.as("tester").Create(t.Context(), connect.NewRequest(&queryv1.ClubEventServiceCreateRequest{Title: "x", EventDate: date}))
	rpctest.Refused(t, "bug tester", err, connect.CodePermissionDenied, "Bug testers have read-only access. Ask an admin to make this change.")
}

func TestUpdateCorrectsATitleWithoutTouchingTheQRCodeOrTheCheckIns(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.admin(t, "admin_user", "admin")
	r.user(t, "member_user")
	id, qr := r.event(t, seed{title: "General Meeting", cap: new(20), location: new("Klaus")})
	if _, err := checkIn(t, r, "member_user", qr); err != nil {
		t.Fatal(err)
	}
	var before time.Time
	if err := r.pool.QueryRow(t.Context(), `SELECT updated_at FROM event WHERE id = $1`, id).Scan(&before); err != nil {
		t.Fatal(err)
	}

	res, err := r.as("admin_user").Update(t.Context(), connect.NewRequest(&queryv1.ClubEventServiceUpdateRequest{EventId: id, Title: new("General Meeting #2")}))
	if err != nil {
		t.Fatal(err)
	}
	e := res.Msg.Event
	// Nothing else may ride along: a new QR code would invalidate every printed sign.
	if e.Title != "General Meeting #2" || e.QrCode != qr || e.GetLocation() != "Klaus" || e.GetMaxCheckIns() != 20 || e.CurrentCheckIns != nil {
		t.Errorf("got %v", e)
	}
	if !e.UpdatedAt.AsTime().After(before) || r.checkIns(t, id) != 1 {
		t.Errorf("updated_at %v, check-ins %d", e.UpdatedAt.AsTime(), r.checkIns(t, id))
	}
}

func TestUpdateRefusesACapBelowThePeopleAlreadyCheckedIn(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.admin(t, "admin_user", "admin")
	id, _ := r.event(t, seed{})
	for i := range 5 {
		u := fmt.Sprintf("u%d", i)
		r.user(t, u)
		r.exec(t, `INSERT INTO event_check_in (event_id, user_id) VALUES ($1, $2)`, id, u)
	}
	update := func(cap int32) error {
		_, err := r.as("admin_user").Update(t.Context(), connect.NewRequest(&queryv1.ClubEventServiceUpdateRequest{EventId: id, MaxCheckIns: &cap}))
		return err
	}

	rpctest.Refused(t, "cap of 2", update(2), connect.CodeAlreadyExists, "5 people have already checked in, so the cap cannot be lower than that.")
	if err := update(5); err != nil {
		t.Errorf("a cap equal to the count: %v", err)
	}
	// 0 removes the cap entirely, whatever the count.
	if err := update(0); err != nil {
		t.Fatal(err)
	}
	var cap *int
	if err := r.pool.QueryRow(t.Context(), `SELECT max_check_ins FROM event WHERE id = $1`, id).Scan(&cap); err != nil || cap != nil {
		t.Errorf("cap %v, %v; want none", cap, err)
	}
}

func TestUpdateClearsAndSetsTheOptionalFields(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.admin(t, "admin_user", "admin")
	id, _ := r.event(t, seed{location: new("Klaus")})
	r.exec(t, `UPDATE event SET description = 'Weekly' WHERE id = $1`, id)
	update := func(req *queryv1.ClubEventServiceUpdateRequest) *queryv1.ClubEventServiceEvent {
		req.EventId = id
		res, err := r.as("admin_user").Update(t.Context(), connect.NewRequest(req))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg.Event
	}

	// A field left out stays; an empty one clears.
	if e := update(&queryv1.ClubEventServiceUpdateRequest{Description: new("")}); e.Description != nil || e.GetLocation() != "Klaus" {
		t.Errorf("cleared description: %v", e)
	}
	if e := update(&queryv1.ClubEventServiceUpdateRequest{Location: new("")}); e.Location != nil {
		t.Errorf("cleared location: %v", e)
	}
	when := time.Date(2031, 3, 4, 5, 6, 7, 0, time.UTC)
	if e := update(&queryv1.ClubEventServiceUpdateRequest{EventDate: timestamppb.New(when), BootcampOnly: new(true), Description: new("Moved")}); !e.EventDate.AsTime().Equal(when) || !e.BootcampOnly || e.GetDescription() != "Moved" {
		t.Errorf("moved: %v", e)
	}
}

// The term follows the week, or an event moved out of the bootcamp keeps holding
// week 3 against the next one created.
func TestUpdateKeepsTheTermWithTheWeek(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.admin(t, "admin_user", "admin")
	id, _ := r.event(t, seed{})
	update := func(week int32) (*queryv1.ClubEventServiceEvent, error) {
		res, err := r.as("admin_user").Update(t.Context(), connect.NewRequest(&queryv1.ClubEventServiceUpdateRequest{EventId: id, BootcampWeek: &week}))
		if err != nil {
			return nil, err
		}
		return res.Msg.Event, nil
	}

	e, err := update(3)
	if err != nil || e.GetBootcampWeek() != 3 || e.GetBootcampTerm() == "" || e.GetKind() != "bootcamp" {
		t.Fatalf("into the bootcamp: %v, %v", e, err)
	}
	term := e.GetBootcampTerm()
	if e, err = update(4); err != nil || e.GetBootcampTerm() != term {
		t.Errorf("another week keeps the term: %v, %v", e, err)
	}
	if e, err = update(0); err != nil || e.BootcampWeek != nil || e.BootcampTerm != nil || e.GetKind() != "club" {
		t.Errorf("out of the bootcamp: %v, %v", e, err)
	}

	other, _ := r.event(t, seed{title: "other"})
	if _, err = update(3); err != nil {
		t.Fatal(err)
	}
	_, err = r.as("admin_user").Update(t.Context(), connect.NewRequest(&queryv1.ClubEventServiceUpdateRequest{EventId: other, BootcampWeek: new(int32(3))}))
	rpctest.Refused(t, "week taken", err, connect.CodeAlreadyExists, "Week 3 of this bootcamp already has a session.")
}

func TestUpdateRefusesAMissingEventAndANonStaffCaller(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.admin(t, "admin_user", "admin")
	r.user(t, "member_user")
	id, _ := r.event(t, seed{})

	_, err := r.as("admin_user").Update(t.Context(), connect.NewRequest(&queryv1.ClubEventServiceUpdateRequest{EventId: "00000000-0000-4000-8000-000000000001", Title: new("x")}))
	rpctest.Refused(t, "missing", err, connect.CodeNotFound, "Event not found")
	_, err = r.as("member_user").Update(t.Context(), connect.NewRequest(&queryv1.ClubEventServiceUpdateRequest{EventId: id, Title: new("Nope")}))
	rpctest.Refused(t, "not staff", err, connect.CodePermissionDenied, "Admin access required")
	for _, title := range []string{"", string(make([]byte, 201))} {
		_, err = r.as("admin_user").Update(t.Context(), connect.NewRequest(&queryv1.ClubEventServiceUpdateRequest{EventId: id, Title: &title}))
		if connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("title of %d bytes: got %v, want invalid_argument", len(title), err)
		}
	}
}

func TestDeleteTakesTheCheckInsWithTheEventAndAnAbsentEventIsStillASuccess(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.admin(t, "admin_user", "admin")
	r.user(t, "member_user")
	id, qr := r.event(t, seed{})
	if _, err := checkIn(t, r, "member_user", qr); err != nil {
		t.Fatal(err)
	}
	del := func(eventID string) error {
		res, err := r.as("admin_user").Delete(t.Context(), connect.NewRequest(&queryv1.ClubEventServiceDeleteRequest{EventId: eventID}))
		if err == nil && !res.Msg.Success {
			t.Error("not a success")
		}
		return err
	}

	if err := del(id); err != nil {
		t.Fatal(err)
	}
	var events, rows int
	if err := r.pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM event), (SELECT count(*) FROM event_check_in)`).Scan(&events, &rows); err != nil || events != 0 || rows != 0 {
		t.Errorf("%d events and %d check-ins left, %v", events, rows, err)
	}
	if err := del(id); err != nil {
		t.Errorf("deleting it again: %v", err)
	}
}
