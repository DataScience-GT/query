// ports: packages/api/src/.internal-tests/qr-checkin.test.ts (refuses an edit that ends a hackathon event before it starts)
// ports: packages/api/src/.internal-tests/hackathon-admin-edge.test.ts (hides a draft edition's schedule, Schedule editing)
// ports: packages/api/src/.internal-tests/bug-tester-secrets.test.ts (hackathon.adminGetEvents, hackathon.getEventCheckInCode)
package hackathoncheckin_test

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1/queryv1connect"
	"github.com/DataScience-GT/query/sites/backend/internal/points"
)

func (r *rig) createEvent(t *testing.T, caller string, m *queryv1.HackathonCheckInServiceCreateEventRequest) (*queryv1.HackathonCheckInServiceCreateEventResponse, error) {
	t.Helper()
	res, err := r.as(caller).CreateEvent(t.Context(), connect.NewRequest(m))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

// newEvent is a valid request for a workshop that starts in a day.
func (r *rig) newEvent() *queryv1.HackathonCheckInServiceCreateEventRequest {
	start := time.Now().Add(24 * hour)
	return &queryv1.HackathonCheckInServiceCreateEventRequest{
		HackathonId: r.hackathon, Name: "Closing Ceremony", Type: "ceremony", Location: "Klaus 1443",
		StartTime: timestamppb.New(start), EndTime: timestamppb.New(start.Add(hour)),
	}
}

func (r *rig) updateEvent(t *testing.T, caller string, m *queryv1.HackathonCheckInServiceUpdateEventRequest) (*queryv1.HackathonCheckInServiceUpdateEventResponse, error) {
	t.Helper()
	res, err := r.as(caller).UpdateEvent(t.Context(), connect.NewRequest(m))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func (r *rig) eventsKey(hackathon string) string { return "hackathon:" + hackathon + ":events" }

func TestCreateEventAddsItToTheScheduleAndDropsTheCachedList(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin := r.staff(t, "admin")
	r.cache.Set(r.eventsKey(r.hackathon), "stale", time.Hour)
	r.cache.Set(r.eventsKey(r.other), "stale", time.Hour)

	m := r.newEvent()
	m.Description = ptr("Wrap up")
	m.Points = ptr(int32(40))
	res, err := r.createEvent(t, admin, m)
	if err != nil {
		t.Fatal(err)
	}
	if res.Name != "Closing Ceremony" || res.Type != "ceremony" || res.Points != 40 || res.SelfCheckIn || res.CheckInCode != nil || res.GetDescription() != "Wrap up" || res.HackathonId != r.hackathon {
		t.Errorf("event = %v", res)
	}
	if !res.StartTime.AsTime().Equal(m.StartTime.AsTime().Truncate(time.Millisecond)) {
		t.Errorf("start = %v, want %v", res.StartTime.AsTime(), m.StartTime.AsTime())
	}
	// Eviction goes by pattern, so it takes every edition's list.
	if r.cached(r.eventsKey(r.hackathon)) || r.cached(r.eventsKey(r.other)) {
		t.Error("a cached event list outlived the write")
	}
}

func TestCreateEventDefaultsToNoPointsAndNoCode(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	res, err := r.createEvent(t, r.staff(t, "moderator"), r.newEvent())
	if err != nil || res.Points != 0 || res.SelfCheckIn || res.CheckInCode != nil {
		t.Errorf("event = %v, %v", res, err)
	}
}

func TestCreateEventWithSelfCheckInGetsItsCodeAtOnce(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	m := r.newEvent()
	m.SelfCheckIn = true
	res, err := r.createEvent(t, r.staff(t, "admin"), m)
	if err != nil || res.CheckInCode == nil || len(*res.CheckInCode) != points.CodeLength || strings.Trim(*res.CheckInCode, points.CodeAlphabet) != "" {
		t.Fatalf("event = %v, %v", res, err)
	}
	if stored := one[string](t, r, `SELECT check_in_code FROM hackathon_event WHERE id = $1`, res.Id); stored != *res.CheckInCode {
		t.Errorf("stored %q, returned %q", stored, *res.CheckInCode)
	}
}

func TestCreateEventRefusals(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin := r.staff(t, "admin")

	bad := func(what, want string, edit func(*queryv1.HackathonCheckInServiceCreateEventRequest)) {
		t.Helper()
		m := r.newEvent()
		edit(m)
		_, err := r.createEvent(t, admin, m)
		got := violations(err)
		if connect.CodeOf(err) != connect.CodeInvalidArgument || len(got) == 0 || (want != "" && got[0] != want) {
			t.Errorf("%s: %v %v", what, err, got)
		}
	}
	bad("ends before it starts", "End time must be after start time", func(m *queryv1.HackathonCheckInServiceCreateEventRequest) {
		m.EndTime = timestamppb.New(m.StartTime.AsTime().Add(-hour))
	})
	bad("ends when it starts", "End time must be after start time", func(m *queryv1.HackathonCheckInServiceCreateEventRequest) { m.EndTime = m.StartTime })
	bad("negative points", "Points cannot be negative", func(m *queryv1.HackathonCheckInServiceCreateEventRequest) { m.Points = ptr(int32(-1)) })
	bad("too many points", "Points are capped at 10,000 per event", func(m *queryv1.HackathonCheckInServiceCreateEventRequest) { m.Points = ptr(int32(10_001)) })
	bad("unknown type", "", func(m *queryv1.HackathonCheckInServiceCreateEventRequest) { m.Type = "party" })
	bad("no name", "", func(m *queryv1.HackathonCheckInServiceCreateEventRequest) { m.Name = "" })
	bad("no start", "", func(m *queryv1.HackathonCheckInServiceCreateEventRequest) { m.StartTime = nil })

	m := r.newEvent()
	m.HackathonId = "00000000-0000-4000-8000-000000000001"
	_, err := r.createEvent(t, admin, m)
	refused(t, "unknown hackathon", err, connect.CodeNotFound, "Hackathon not found")

	// A volunteer holds an admin row and is still not full staff; a bug tester reads only.
	_, err = r.createEvent(t, r.staff(t, "volunteer"), r.newEvent())
	refused(t, "volunteer", err, connect.CodePermissionDenied, "Admin access required")
	_, err = r.createEvent(t, r.staff(t, "bug_tester"), r.newEvent())
	refused(t, "bug tester", err, connect.CodePermissionDenied, "Bug testers have read-only access. Ask an admin to make this change.")
	if n := r.count(t, `SELECT count(*) FROM hackathon_event`); n != 0 {
		t.Errorf("%d events after the refusals", n)
	}
}

func TestUpdateEventChangesOnlyWhatItIsGiven(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin := r.staff(t, "admin")
	ev := r.event(t, r.hackathon, "Keynote", "ceremony", time.Now().Add(hour), 2*hour, 10)
	r.exec(t, `UPDATE hackathon_event SET description = 'Big talk' WHERE id = $1`, ev)
	r.cache.Set(r.eventsKey(r.hackathon), "stale", time.Hour)
	before := one[time.Time](t, r, `SELECT updated_at FROM hackathon_event WHERE id = $1`, ev)
	time.Sleep(5 * time.Millisecond)

	res, err := r.updateEvent(t, admin, &queryv1.HackathonCheckInServiceUpdateEventRequest{EventId: ev, Location: ptr("Klaus 2443"), Points: ptr(int32(0))})
	if err != nil {
		t.Fatal(err)
	}
	if res.Location != "Klaus 2443" || res.Points != 0 || res.Name != "Keynote" || res.Type != "ceremony" || res.GetDescription() != "Big talk" || res.CheckInCode != nil {
		t.Errorf("event = %v", res)
	}
	if !res.UpdatedAt.AsTime().After(before) {
		t.Errorf("updated_at %v did not move from %v", res.UpdatedAt.AsTime(), before)
	}
	if r.cached(r.eventsKey(r.hackathon)) {
		t.Error("the cached event list outlived the write")
	}
	// Past check-ins keep the points they were given.
	pid, _ := r.participant(t, r.hackathon, "checked_in", "Ada", "Lovelace")
	r.attended(t, ev, pid, time.Now())
	if _, err := r.updateEvent(t, admin, &queryv1.HackathonCheckInServiceUpdateEventRequest{EventId: ev, Points: ptr(int32(99))}); err != nil {
		t.Fatal(err)
	}
	if got := one[int](t, r, `SELECT points_awarded FROM hackathon_event_attendee WHERE event_id = $1`, ev); got != 5 {
		t.Errorf("a past check-in now holds %d points", got)
	}
}

func TestUpdateEventRefusesAnEditThatInvertsTheSchedule(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin := r.staff(t, "admin")
	start := time.Now().Add(2 * hour)
	ev := r.event(t, r.hackathon, "Closing Ceremony", "ceremony", start, 2*hour, 0)

	// Only the end is sent: it is still checked against the stored start.
	_, err := r.updateEvent(t, admin, &queryv1.HackathonCheckInServiceUpdateEventRequest{EventId: ev, EndTime: timestamppb.New(start.Add(-hour))})
	refused(t, "end before the stored start", err, connect.CodeInvalidArgument, "End time must be after start time")
	_, err = r.updateEvent(t, admin, &queryv1.HackathonCheckInServiceUpdateEventRequest{EventId: ev, StartTime: timestamppb.New(start.Add(5 * hour))})
	refused(t, "start past the stored end", err, connect.CodeInvalidArgument, "End time must be after start time")
	// Moving both at once is fine.
	if _, err := r.updateEvent(t, admin, &queryv1.HackathonCheckInServiceUpdateEventRequest{EventId: ev, StartTime: timestamppb.New(start.Add(5 * hour)), EndTime: timestamppb.New(start.Add(6 * hour))}); err != nil {
		t.Errorf("moving both: %v", err)
	}
	if got := one[time.Time](t, r, `SELECT start_time FROM hackathon_event WHERE id = $1`, ev); got.Before(start.Add(4 * hour)) {
		t.Errorf("start = %v", got)
	}

	_, err = r.updateEvent(t, admin, &queryv1.HackathonCheckInServiceUpdateEventRequest{EventId: "00000000-0000-4000-8000-000000000001", Location: ptr("Klaus 2443")})
	refused(t, "unknown event", err, connect.CodeNotFound, "Event not found")
	_, err = r.updateEvent(t, admin, &queryv1.HackathonCheckInServiceUpdateEventRequest{EventId: ev, Points: ptr(int32(-5))})
	if got := violations(err); len(got) != 1 || got[0] != "Points cannot be negative" {
		t.Errorf("negative points: %v %v", err, got)
	}
}

func TestSwitchingSelfCheckInOnIssuesTheFirstCodeOnlyOnce(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin := r.staff(t, "admin")
	ev := r.event(t, r.hackathon, "Workshop", "workshop", time.Now().Add(hour), hour, 0)

	res, err := r.updateEvent(t, admin, &queryv1.HackathonCheckInServiceUpdateEventRequest{EventId: ev, SelfCheckIn: ptr(true)})
	if err != nil || res.CheckInCode == nil || !res.SelfCheckIn {
		t.Fatalf("switch on = %v, %v", res, err)
	}
	code := *res.CheckInCode

	// Switching it on again, or editing something else, never replaces the code.
	again, err := r.updateEvent(t, admin, &queryv1.HackathonCheckInServiceUpdateEventRequest{EventId: ev, SelfCheckIn: ptr(true), Location: ptr("Elsewhere")})
	if err != nil || again.GetCheckInCode() != code {
		t.Errorf("code after a second update = %v, %v", again, err)
	}
	// A code an admin cleared on purpose stays cleared while self check-in stays on.
	r.exec(t, `UPDATE hackathon_event SET check_in_code = NULL WHERE id = $1`, ev)
	cleared, err := r.updateEvent(t, admin, &queryv1.HackathonCheckInServiceUpdateEventRequest{EventId: ev, SelfCheckIn: ptr(true)})
	if err != nil || cleared.CheckInCode != nil {
		t.Errorf("a cleared code came back: %v, %v", cleared, err)
	}
	// Off and on again is the first on, so the code returns.
	if _, err := r.updateEvent(t, admin, &queryv1.HackathonCheckInServiceUpdateEventRequest{EventId: ev, SelfCheckIn: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	back, err := r.updateEvent(t, admin, &queryv1.HackathonCheckInServiceUpdateEventRequest{EventId: ev, SelfCheckIn: ptr(true)})
	if err != nil || back.CheckInCode == nil {
		t.Errorf("off and on: %v, %v", back, err)
	}
}

func TestDeleteEventRefusesToEraseCheckInsUnlessForced(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin := r.staff(t, "admin")
	ev := r.live(t, r.hackathon, "Keynote", 5)
	pid, _ := r.participant(t, r.hackathon, "checked_in", "Ada", "Lovelace")
	r.attended(t, ev, pid, time.Now())
	r.cache.Set(r.eventsKey(r.hackathon), "stale", time.Hour)

	del := func(id string, force bool) (*queryv1.HackathonCheckInServiceDeleteEventResponse, error) {
		res, err := r.as(admin).DeleteEvent(t.Context(), connect.NewRequest(&queryv1.HackathonCheckInServiceDeleteEventRequest{EventId: id, Force: force}))
		if err != nil {
			return nil, err
		}
		return res.Msg, nil
	}
	_, err := del(ev, false)
	refused(t, "unforced", err, connect.CodeAlreadyExists, `1 person(s) have already checked into "Keynote". Deleting the event erases those check-ins and the points they earned, permanently.`)
	if !r.cached(r.eventsKey(r.hackathon)) {
		t.Error("a refused delete evicted the cache")
	}
	if r.count(t, `SELECT count(*) FROM hackathon_event WHERE id = $1`, ev) != 1 {
		t.Fatal("the refused delete removed the event")
	}

	res, err := del(ev, true)
	if err != nil || !res.Success || res.DeletedCheckIns != 1 {
		t.Fatalf("forced = %v, %v", res, err)
	}
	if r.count(t, `SELECT count(*) FROM hackathon_event WHERE id = $1`, ev)+r.attendance(t, ev, pid) != 0 {
		t.Error("the event or its check-in is still there")
	}
	trail := r.audit(t, "hackathon.deleteEvent", ev)
	if len(trail) != 1 || trail[0].Severity != "critical" || trail[0].Metadata["deletedCheckIns"] != float64(1) || trail[0].Metadata["forced"] != true || trail[0].Metadata["name"] != "Keynote" {
		t.Errorf("audit = %v", trail)
	}
	if r.cached(r.eventsKey(r.hackathon)) {
		t.Error("the cached event list outlived the delete")
	}

	// An event nobody scanned into goes without force, and is only info.
	empty := r.live(t, r.hackathon, "Empty", 0)
	if res, err := del(empty, false); err != nil || res.DeletedCheckIns != 0 {
		t.Errorf("empty = %v, %v", res, err)
	}
	if trail := r.audit(t, "hackathon.deleteEvent", empty); len(trail) != 1 || trail[0].Severity != "info" {
		t.Errorf("audit = %v", trail)
	}
	_, err = del(empty, false)
	refused(t, "again", err, connect.CodeNotFound, "Event not found")
}

func (r *rig) post(t *testing.T, procedure, caller, body string) string {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, r.url+procedure, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if caller != "" {
		req.Header.Set("x-test-caller", caller)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	out, _ := io.ReadAll(res.Body)
	return string(out)
}

func TestGetEventsIsTheSchedulePublicAndNeverCarriesACode(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	late := r.event(t, r.hackathon, "Late", "meal", time.Now().Add(5*hour), hour, 0)
	early := r.event(t, r.hackathon, "Early", "workshop", time.Now().Add(hour), hour, 20)
	r.exec(t, `UPDATE hackathon_event SET check_in_code = 'SECRET', self_check_in = true WHERE id = $1`, early)
	r.event(t, r.other, "Elsewhere", "workshop", time.Now(), hour, 0)
	for _, name := range []string{"Ada", "Grace"} {
		pid, _ := r.participant(t, r.hackathon, "checked_in", name, "Person")
		r.attended(t, early, pid, time.Now())
	}

	res, err := r.as("").GetEvents(t.Context(), connect.NewRequest(&queryv1.HackathonCheckInServiceGetEventsRequest{HackathonId: r.hackathon}))
	if err != nil {
		t.Fatal(err)
	}
	items := res.Msg.Items
	if len(items) != 2 || items[0].Id != early || items[1].Id != late {
		t.Fatalf("items = %v", items)
	}
	// An event nobody has scanned into is a zero, not a missing count.
	if items[0].AttendeeCount != 2 || items[1].AttendeeCount != 0 || items[0].Points != 20 || !items[0].SelfCheckIn {
		t.Errorf("items = %v", items)
	}
	body := r.post(t, queryv1connect.HackathonCheckInServiceGetEventsProcedure, "", `{"hackathonId":"`+r.hackathon+`"}`)
	if strings.Contains(body, "SECRET") || strings.Contains(strings.ToLower(body), "checkincode") {
		t.Errorf("the public schedule leaked a code: %s", body)
	}
}

func TestGetEventsIsCachedAndEvictedByAWrite(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin := r.staff(t, "admin")
	ev := r.event(t, r.hackathon, "Keynote", "ceremony", time.Now().Add(hour), hour, 0)
	list := func() []*queryv1.HackathonCheckInServiceEvent {
		res, err := r.as("").GetEvents(t.Context(), connect.NewRequest(&queryv1.HackathonCheckInServiceGetEventsRequest{HackathonId: r.hackathon}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg.Items
	}
	if got := list(); len(got) != 1 || got[0].Name != "Keynote" {
		t.Fatalf("list = %v", got)
	}
	// Served from the cache until a write evicts it.
	r.exec(t, `UPDATE hackathon_event SET name = 'Renamed' WHERE id = $1`, ev)
	if got := list(); got[0].Name != "Keynote" {
		t.Errorf("not cached: %v", got[0].Name)
	}
	if !r.cached(r.eventsKey(r.hackathon)) {
		t.Error("the schedule is not under hackathon:<id>:events")
	}
	if _, err := r.updateEvent(t, admin, &queryv1.HackathonCheckInServiceUpdateEventRequest{EventId: ev, Location: ptr("Atrium")}); err != nil {
		t.Fatal(err)
	}
	if got := list(); got[0].Name != "Renamed" || got[0].Location != "Atrium" {
		t.Errorf("after the write: %v", got[0])
	}
	// A scan evicts the key by id, so the count the phones poll moves.
	pid, _ := r.participant(t, r.hackathon, "approved", "Ada", "Lovelace")
	r.exec(t, `UPDATE hackathon_event SET start_time = now() - interval '1 hour', end_time = now() + interval '1 hour' WHERE id = $1`, ev)
	if _, err := r.scan(t, admin, r.hackathon, ev, pid); err != nil {
		t.Fatal(err)
	}
	if got := list(); got[0].AttendeeCount != 1 {
		t.Errorf("count after a scan = %d", got[0].AttendeeCount)
	}
}

func TestADraftEditionsScheduleIsHiddenFromThePublic(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	draft := r.newHackathon("draft")
	r.event(t, draft, "Secret plans", "workshop", time.Now().Add(hour), hour, 0)
	get := func(caller, hackathon string) ([]*queryv1.HackathonCheckInServiceEvent, error) {
		res, err := r.as(caller).GetEvents(t.Context(), connect.NewRequest(&queryv1.HackathonCheckInServiceGetEventsRequest{HackathonId: hackathon}))
		if err != nil {
			return nil, err
		}
		return res.Msg.Items, nil
	}

	_, err := get("", draft)
	refused(t, "anonymous", err, connect.CodeNotFound, "Hackathon not found")
	_, err = get(r.user(t, "hacker", "A Hacker"), draft)
	refused(t, "signed in", err, connect.CodeNotFound, "Hackathon not found")
	_, err = get(r.staff(t, "bug_tester"), draft)
	refused(t, "bug tester", err, connect.CodeNotFound, "Hackathon not found")
	if got, err := get(r.staff(t, "admin"), draft); err != nil || len(got) != 1 {
		t.Errorf("admin = %v, %v", got, err)
	}
	_, err = get("", "00000000-0000-4000-8000-000000000001")
	refused(t, "unknown", err, connect.CodeNotFound, "Hackathon not found")
	// A cancelled edition is not hidden: people who registered need to see it is off.
	cancelled := r.newHackathon("cancelled")
	if _, err := get("", cancelled); err != nil {
		t.Errorf("cancelled: %v", err)
	}
}

func TestAdminGetEventsShowsTheCodesExceptToABugTester(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	ev := r.event(t, r.hackathon, "Workshop", "workshop", time.Now().Add(hour), hour, 0)
	r.exec(t, `UPDATE hackathon_event SET check_in_code = 'SECRET' WHERE id = $1`, ev)
	pid, _ := r.participant(t, r.hackathon, "checked_in", "Ada", "Lovelace")
	r.attended(t, ev, pid, time.Now())
	list := func(caller string) ([]*queryv1.HackathonCheckInServiceEvent, error) {
		res, err := r.as(caller).AdminGetEvents(t.Context(), connect.NewRequest(&queryv1.HackathonCheckInServiceAdminGetEventsRequest{HackathonId: r.hackathon}))
		if err != nil {
			return nil, err
		}
		return res.Msg.Items, nil
	}

	got, err := list(r.staff(t, "admin"))
	if err != nil || len(got) != 1 || got[0].GetCheckInCode() != "SECRET" || got[0].AttendeeCount != 1 {
		t.Errorf("admin = %v, %v", got, err)
	}
	got, err = list(r.staff(t, "bug_tester"))
	if err != nil || len(got) != 1 || got[0].CheckInCode != nil || got[0].AttendeeCount != 1 {
		t.Errorf("bug tester = %v, %v", got, err)
	}
	_, err = list(r.staff(t, "volunteer"))
	refused(t, "volunteer", err, connect.CodePermissionDenied, "Admin access required")
	// Read fresh: a rotated code shows at once, which is why this skips the public cache.
	r.exec(t, `UPDATE hackathon_event SET check_in_code = 'ROTATE' WHERE id = $1`, ev)
	if got, _ := list(r.staff(t, "admin")); got[0].GetCheckInCode() != "ROTATE" {
		t.Errorf("code = %q", got[0].GetCheckInCode())
	}
}

func TestGetEventCheckInCodeIsForEventStaffButNotABugTester(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	ev := r.live(t, r.hackathon, "Workshop", 10)
	r.exec(t, `UPDATE hackathon_event SET check_in_code = 'SECRET', self_check_in = true WHERE id = $1`, ev)
	get := func(caller, hackathon string) (*queryv1.HackathonCheckInServiceGetEventCheckInCodeResponse, error) {
		res, err := r.as(caller).GetEventCheckInCode(t.Context(), connect.NewRequest(&queryv1.HackathonCheckInServiceGetEventCheckInCodeRequest{HackathonId: hackathon, EventId: ev}))
		if err != nil {
			return nil, err
		}
		return res.Msg, nil
	}

	// The door screen is run by volunteers, who may read it once checked in.
	res, err := get(r.checkedInVolunteer(t, r.hackathon), r.hackathon)
	if err != nil || res.GetCheckInCode() != "SECRET" || res.Name != "Workshop" || res.Points != 10 || !res.SelfCheckIn || res.Location != "Lobby" {
		t.Errorf("volunteer = %v, %v", res, err)
	}
	// A bug tester passes the scanner gate for reads; this is the one read whose content is the secret.
	_, err = get(r.staff(t, "bug_tester"), r.hackathon)
	refused(t, "bug tester", err, connect.CodePermissionDenied, "Event staff access required")
	_, err = get(r.staff(t, "admin"), r.other)
	refused(t, "other edition", err, connect.CodeNotFound, "Event not found.")
}

func TestGenerateAndClearTheEventCheckInCode(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin := r.staff(t, "admin")
	ev := r.live(t, r.hackathon, "Workshop", 10)
	generate := func(caller, hackathon string) (string, error) {
		res, err := r.as(caller).GenerateEventCheckInCode(t.Context(), connect.NewRequest(&queryv1.HackathonCheckInServiceGenerateEventCheckInCodeRequest{HackathonId: hackathon, EventId: ev}))
		if err != nil {
			return "", err
		}
		return res.Msg.CheckInCode, nil
	}
	r.cache.Set(r.eventsKey(r.hackathon), "stale", time.Hour)

	first, err := generate(admin, r.hackathon)
	if err != nil || len(first) != points.CodeLength {
		t.Fatalf("generate = %q, %v", first, err)
	}
	if got := r.audit(t, "hackathon.generateEventCheckInCode", ev); len(got) != 1 {
		t.Errorf("audit = %v", got)
	}
	// Codes are never in the public schedule, so issuing one evicts nothing.
	if !r.cached(r.eventsKey(r.hackathon)) {
		t.Error("issuing a code evicted the public schedule")
	}

	// Rotating is the answer to a code posted in a group chat: the old one stops at once.
	second, err := generate(admin, r.hackathon)
	if err != nil || second == first {
		t.Fatalf("rotate = %q, %v", second, err)
	}
	if got := one[string](t, r, `SELECT check_in_code FROM hackathon_event WHERE id = $1`, ev); got != second {
		t.Errorf("stored %q", got)
	}
	if got := r.audit(t, "hackathon.rotateEventCheckInCode", ev); len(got) != 1 || got[0].Metadata["name"] != "Workshop" {
		t.Errorf("audit = %v", got)
	}

	clear := func(caller, hackathon string) error {
		_, err := r.as(caller).ClearEventCheckInCode(t.Context(), connect.NewRequest(&queryv1.HackathonCheckInServiceClearEventCheckInCodeRequest{HackathonId: hackathon, EventId: ev}))
		return err
	}
	refused(t, "other edition", clear(admin, r.other), connect.CodeNotFound, "Event not found.")
	if err := clear(admin, r.hackathon); err != nil {
		t.Fatal(err)
	}
	if one[*string](t, r, `SELECT check_in_code FROM hackathon_event WHERE id = $1`, ev) != nil {
		t.Error("the code is still there")
	}
	if got := r.audit(t, "hackathon.clearEventCheckInCode", ev); len(got) != 1 {
		t.Errorf("audit = %v", got)
	}

	_, err = generate(r.staff(t, "volunteer"), r.hackathon)
	refused(t, "volunteer", err, connect.CodePermissionDenied, "Admin access required")
	_, err = generate(admin, r.other)
	refused(t, "other edition", err, connect.CodeNotFound, "Event not found.")
}

func TestSearchEventCheckInIsNotForABugTester(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	ev := r.live(t, r.hackathon, "Workshop", 10)
	_, err := r.as(r.staff(t, "bug_tester")).SearchEventCheckIn(t.Context(), connect.NewRequest(&queryv1.HackathonCheckInServiceSearchEventCheckInRequest{HackathonId: r.hackathon, EventId: ev, Query: "ada"}))
	refused(t, "bug tester", err, connect.CodePermissionDenied, "Event staff access required")
}
