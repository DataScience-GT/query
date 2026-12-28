// ports: packages/api/src/.internal-tests/bootcamp.test.ts
package bootcamp_test

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/membership"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/rpctest"
)

func workshops(t *testing.T, r *rig, as string) []*queryv1.BootcampServiceWorkshop {
	t.Helper()
	res, err := r.as(as).Workshops(t.Context(), connect.NewRequest(&queryv1.BootcampServiceWorkshopsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg.Items
}

func adminWorkshops(t *testing.T, r *rig, as string, term *string) []*queryv1.BootcampServiceWorkshop {
	t.Helper()
	res, err := r.as(as).AdminWorkshops(t.Context(), connect.NewRequest(&queryv1.BootcampServiceAdminWorkshopsRequest{Term: term}))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg.Items
}

func TestWorkshopsIsEmptyForACallerWhoIsNotEnrolled(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.member(t, "alice", "Alice", "Adams", nil)
	r.workshop(t, thisTerm, 1, "Python Basics", true)

	if got := workshops(t, r, "alice"); len(got) != 0 {
		t.Errorf("got %v, want none", got)
	}
	// Not even a member row is no cohort, and still not an error.
	rpctest.User(t, r.pool, "visitor")
	if got := workshops(t, r, "visitor"); len(got) != 0 {
		t.Errorf("got %v, want none", got)
	}
}

// Whoever added the fall bootcamp keeps its material in January.
func TestWorkshopsStillServesAPastCohortItsOwnPublishedMaterial(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.member(t, "alice", "Alice", "Adams", &lastTerm)
	old := r.workshop(t, lastTerm, 1, "Python Basics", true)
	r.workshop(t, lastTerm, 2, "Draft", false)
	r.workshop(t, thisTerm, 1, "This term", true)

	got := workshops(t, r, "alice")
	if len(got) != 1 || got[0].Id != old || got[0].Term != lastTerm || !got[0].IsPublished || got[0].Title != "Python Basics" {
		t.Errorf("got %v", got)
	}
}

func TestAdminWorkshopsShowsADraftThatAMemberDoesNotGet(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.admin(t, "admin_user", "admin")
	r.member(t, "alice", "Alice", "Adams", &thisTerm)
	draft := r.workshop(t, thisTerm, 1, "Python Basics", false)

	if got := workshops(t, r, "alice"); len(got) != 0 {
		t.Errorf("the member got %v", got)
	}
	got := adminWorkshops(t, r, "admin_user", new(thisTerm))
	if len(got) != 1 || got[0].Id != draft || got[0].IsPublished {
		t.Errorf("staff got %v", got)
	}
	// No term names the current one; an empty one too.
	if got := adminWorkshops(t, r, "admin_user", nil); len(got) != 1 {
		t.Errorf("default term got %v", got)
	}
	if got := adminWorkshops(t, r, "admin_user", new("  ")); len(got) != 1 {
		t.Errorf("blank term got %v", got)
	}
	if got := adminWorkshops(t, r, "admin_user", new(lastTerm)); len(got) != 0 {
		t.Errorf("another term got %v", got)
	}
	_, err := r.as("alice").AdminWorkshops(t.Context(), connect.NewRequest(&queryv1.BootcampServiceAdminWorkshopsRequest{}))
	rpctest.Refused(t, "member", err, connect.CodePermissionDenied, "Admin access required")
}

func TestAdminWorkshopsReturnsTheJoinedSessionDateAndRoom(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.admin(t, "admin_user", "admin")
	r.workshop(t, thisTerm, 1, "Python Basics", false)
	r.workshop(t, thisTerm, 2, "No session yet", false)
	when := time.Date(2026, 9, 21, 22, 0, 0, 0, time.UTC)
	r.session(t, thisTerm, 1, "Python Basics", when)
	r.session(t, lastTerm, 2, "Another cohort's", when)

	got := adminWorkshops(t, r, "admin_user", nil)
	if len(got) != 2 || got[0].Week != 1 || got[1].Week != 2 {
		t.Fatalf("got %v", got)
	}
	if !got[0].EventDate.AsTime().Equal(when) || got[0].GetLocation() != "Klaus 1443" {
		t.Errorf("week 1: %v", got[0])
	}
	if got[1].EventDate != nil || got[1].Location != nil {
		t.Errorf("week 2 has no session: %v", got[1])
	}
}

func TestCreateWorkshopConflictsOnADuplicateWeekAndUpdateOnAnotherRowsWeek(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.svc.Now = clock(t, midFall)
	r.admin(t, "admin_user", "admin")
	r.workshop(t, "2026-fall", 1, "Python", false)

	_, err := r.as("admin_user").CreateWorkshop(t.Context(), connect.NewRequest(&queryv1.BootcampServiceCreateWorkshopRequest{Week: 1, Title: "Python"}))
	rpctest.Refused(t, "create", err, connect.CodeAlreadyExists, "Week 1 of this bootcamp already has workshop material. Edit that row instead.")
}

func TestCreateWorkshopFilesItUnderTheTermBeingViewed(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.svc.Now = clock(t, midFall)
	r.admin(t, "admin_user", "admin")
	// The past cohort is known, so writing to it is allowed.
	r.workshop(t, "2025-fall", 5, "Known", true)

	res, err := r.as("admin_user").CreateWorkshop(t.Context(), connect.NewRequest(&queryv1.BootcampServiceCreateWorkshopRequest{Week: 1, Title: "  Python  ", Term: new(" 2025-fall ")}))
	if err != nil {
		t.Fatal(err)
	}
	w := res.Msg.Workshop
	if w.Term != "2025-fall" || w.Week != 1 || w.Title != "Python" || w.IsPublished || w.RecordingUrl != nil || w.EventDate != nil {
		t.Errorf("got %v", w)
	}
	// With no term, the current one.
	if res, err = r.as("admin_user").CreateWorkshop(t.Context(), connect.NewRequest(&queryv1.BootcampServiceCreateWorkshopRequest{Week: 1, Title: "Python"})); err != nil || res.Msg.Workshop.Term != "2026-fall" {
		t.Errorf("default term: %v, %v", res, err)
	}
}

// A term is only writable if the bootcamp already ran in it.
func TestCreateWorkshopRefusesATermNoBootcampRanIn(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.admin(t, "admin_user", "admin")
	_, err := r.as("admin_user").CreateWorkshop(t.Context(), connect.NewRequest(&queryv1.BootcampServiceCreateWorkshopRequest{Week: 1, Title: "Python", Term: new("2019-fall")}))
	rpctest.Refused(t, "unknown term", err, connect.CodeInvalidArgument, "No bootcamp ran in 2019-fall.")
	var n int
	if err := r.pool.QueryRow(t.Context(), `SELECT count(*) FROM bootcamp_workshop`).Scan(&n); err != nil || n != 0 {
		t.Errorf("%d rows written, %v", n, err)
	}

	// A session counts as the bootcamp having run, even with no workshop row yet.
	r.session(t, "2019-fall", 1, "Week 1", time.Now().Add(-day))
	if _, err := r.as("admin_user").CreateWorkshop(t.Context(), connect.NewRequest(&queryv1.BootcampServiceCreateWorkshopRequest{Week: 1, Title: "Python", Term: new("2019-fall")})); err != nil {
		t.Errorf("a term with a session: %v", err)
	}
}

func TestCreateWorkshopRejectsWhatIsNotARealWorkshop(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.admin(t, "admin_user", "admin")
	for name, req := range map[string]*queryv1.BootcampServiceCreateWorkshopRequest{
		"term that is not a semester": {Week: 1, Title: "Python", Term: new("fall-2026")},
		"blank title":                 {Week: 1, Title: "   "},
		"long title":                  {Week: 1, Title: string(make([]byte, 201))},
		"week 0":                      {Week: 0, Title: "Python"},
		"week 53":                     {Week: 53, Title: "Python"},
		"javascript recording":        {Week: 1, Title: "Python", RecordingUrl: new("javascript:alert(1)")},
		"data recording":              {Week: 1, Title: "Python", RecordingUrl: new("data:text/plain,x")},
		"not a URL":                   {Week: 1, Title: "Python", RecordingUrl: new("recording")},
		"empty recording":             {Week: 1, Title: "Python", RecordingUrl: new("")},
	} {
		_, err := r.as("admin_user").CreateWorkshop(t.Context(), connect.NewRequest(req))
		if connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: got %v, want invalid_argument", name, err)
		}
	}
	var n int
	if err := r.pool.QueryRow(t.Context(), `SELECT count(*) FROM bootcamp_workshop`).Scan(&n); err != nil || n != 0 {
		t.Errorf("%d rows written, %v", n, err)
	}
}

// The scheme check says what is wrong in its own words. (javascript: and data:
// never get this far: the input guard refuses them first.)
func TestCreateWorkshopNamesTheSchemeRule(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.admin(t, "admin_user", "admin")
	_, err := r.as("admin_user").CreateWorkshop(t.Context(), connect.NewRequest(&queryv1.BootcampServiceCreateWorkshopRequest{Week: 1, Title: "Python", RecordingUrl: new("mailto:ada@gatech.edu")}))
	var ce *connect.Error
	if !asConnect(err, &ce) || len(ce.Details()) == 0 {
		t.Fatalf("got %v", err)
	}
	if got := violationMessages(err); !slices.Equal(got, []string{"Recording URL must use http or https"}) {
		t.Errorf("messages %q", got)
	}
	_, err = r.as("admin_user").CreateWorkshop(t.Context(), connect.NewRequest(&queryv1.BootcampServiceCreateWorkshopRequest{Week: 1, Title: "Python", RecordingUrl: new("not a url")}))
	if got := violationMessages(err); !slices.Equal(got, []string{"Invalid URL", "Recording URL must use http or https"}) {
		t.Errorf("messages for a string that is no URL: %q", got)
	}
}

func TestCreateWorkshopAllowsAWebRecording(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.svc.Now = clock(t, midFall)
	r.admin(t, "admin_user", "admin")
	res, err := r.as("admin_user").CreateWorkshop(t.Context(), connect.NewRequest(&queryv1.BootcampServiceCreateWorkshopRequest{Week: 1, Title: "Python", RecordingUrl: new(" https://example.com/recording ")}))
	if err != nil || res.Msg.Workshop.GetRecordingUrl() != "https://example.com/recording" {
		t.Errorf("got %v, %v", res, err)
	}
}

func TestUpdateWorkshopRenamesAndSetsOrClearsTheRecording(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.admin(t, "admin_user", "admin")
	id := r.workshop(t, thisTerm, 1, "Python", false)
	update := func(req *queryv1.BootcampServiceUpdateWorkshopRequest) (*queryv1.BootcampServiceWorkshop, error) {
		req.WorkshopId = id
		res, err := r.as("admin_user").UpdateWorkshop(t.Context(), connect.NewRequest(req))
		if err != nil {
			return nil, err
		}
		return res.Msg.Workshop, nil
	}

	w, err := update(&queryv1.BootcampServiceUpdateWorkshopRequest{Title: new(" Python 2 "), RecordingUrl: new("https://example.com/r")})
	if err != nil || w.Title != "Python 2" || w.GetRecordingUrl() != "https://example.com/r" || w.Week != 1 {
		t.Fatalf("got %v, %v", w, err)
	}
	// A field left out stays.
	if w, err = update(&queryv1.BootcampServiceUpdateWorkshopRequest{Title: new("Python 3")}); err != nil || w.GetRecordingUrl() != "https://example.com/r" {
		t.Errorf("title only: %v, %v", w, err)
	}
	// An empty recording clears it.
	if w, err = update(&queryv1.BootcampServiceUpdateWorkshopRequest{RecordingUrl: new("")}); err != nil || w.RecordingUrl != nil || w.Title != "Python 3" {
		t.Errorf("cleared: %v, %v", w, err)
	}
	if _, err = update(&queryv1.BootcampServiceUpdateWorkshopRequest{RecordingUrl: new("ftp://example.com/r")}); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("ftp recording: %v", err)
	}
	if _, err = update(&queryv1.BootcampServiceUpdateWorkshopRequest{Title: new("  ")}); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("blank title: %v", err)
	}
	_, err = r.as("admin_user").UpdateWorkshop(t.Context(), connect.NewRequest(&queryv1.BootcampServiceUpdateWorkshopRequest{WorkshopId: "00000000-0000-4000-8000-000000000001", Title: new("x")}))
	rpctest.Refused(t, "missing", err, connect.CodeNotFound, "Workshop not found")
}

func TestUpdateWorkshopRenamesOnlyItsOwnSession(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.admin(t, "admin_user", "admin")
	id := r.workshop(t, thisTerm, 1, "Python", false)
	own := r.session(t, thisTerm, 1, "Python", time.Now())
	week := r.session(t, thisTerm, 2, "Control Flow", time.Now())
	term := r.session(t, lastTerm, 1, "Another cohort", time.Now())

	if _, err := r.as("admin_user").UpdateWorkshop(t.Context(), connect.NewRequest(&queryv1.BootcampServiceUpdateWorkshopRequest{WorkshopId: id, Title: new("Pandas")})); err != nil {
		t.Fatal(err)
	}
	for event, want := range map[string]string{own: "Pandas", week: "Control Flow", term: "Another cohort"} {
		var got string
		if err := r.pool.QueryRow(t.Context(), `SELECT title FROM event WHERE id = $1`, event).Scan(&got); err != nil || got != want {
			t.Errorf("title %q, want %q, %v", got, want, err)
		}
	}
}

func TestSetPublishedShowsAndHidesAWorkshopAndRefusesAMissingOne(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.admin(t, "admin_user", "admin")
	r.member(t, "alice", "Alice", "Adams", &thisTerm)
	id := r.workshop(t, thisTerm, 1, "Python", false)
	set := func(on bool) error {
		_, err := r.as("admin_user").SetPublished(t.Context(), connect.NewRequest(&queryv1.BootcampServiceSetPublishedRequest{WorkshopId: id, IsPublished: on}))
		return err
	}

	if err := set(true); err != nil || len(workshops(t, r, "alice")) != 1 {
		t.Fatalf("publish: %v, %v", err, workshops(t, r, "alice"))
	}
	if err := set(false); err != nil || len(workshops(t, r, "alice")) != 0 {
		t.Errorf("unpublish: %v", err)
	}
	_, err := r.as("admin_user").SetPublished(t.Context(), connect.NewRequest(&queryv1.BootcampServiceSetPublishedRequest{WorkshopId: "00000000-0000-4000-8000-000000000001"}))
	rpctest.Refused(t, "missing", err, connect.CodeNotFound, "Workshop not found")
}

func upsert(t *testing.T, r *rig, as, workshopID string, date time.Time, location *string) (*queryv1.BootcampServiceUpsertSessionResponse, error) {
	t.Helper()
	req := &queryv1.BootcampServiceUpsertSessionRequest{WorkshopId: workshopID, Location: location}
	if !date.IsZero() {
		req.SessionDate = timestamppb.New(date)
	}
	res, err := r.as(as).UpsertSession(t.Context(), connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

// Term and week come from the row, not the clock, so editing a past cohort cannot
// reach the current one.
func TestUpsertSessionCreatesAQRBackedSessionUnderTheRowsOwnTerm(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.admin(t, "admin_user", "admin")
	id := r.workshop(t, lastTerm, 1, "Python Basics", false)
	when := time.Date(2026, 9, 21, 22, 0, 0, 0, time.UTC)

	got, err := upsert(t, r, "admin_user", id, when, new(" Klaus 1443 "))
	if err != nil {
		t.Fatal(err)
	}
	s := got.Session
	if s.Title != "Python Basics" || s.GetLocation() != "Klaus 1443" || !s.EventDate.AsTime().Equal(when) || s.CreatedById != "admin_user" ||
		s.GetBootcampWeek() != 1 || s.GetBootcampTerm() != lastTerm || !s.BootcampOnly || s.QrCode == "" || s.GetKind() != "bootcamp" {
		t.Errorf("got %v", s)
	}

	// Rescheduling keeps the printed QR code, the title and the creator, and takes
	// the new date and room.
	later := when.Add(7 * day)
	again, err := upsert(t, r, "admin_user", id, later, new("Skiles 201"))
	if err != nil {
		t.Fatal(err)
	}
	if a := again.Session; a.Id != s.Id || a.QrCode != s.QrCode || a.Title != "Python Basics" || a.CreatedById != "admin_user" || a.GetLocation() != "Skiles 201" || !a.EventDate.AsTime().Equal(later) || !a.UpdatedAt.AsTime().After(s.UpdatedAt.AsTime()) {
		t.Errorf("rescheduled: %v", a)
	}
}

func TestUpsertSessionLeavesAnExistingRoomAloneWhenLocationIsOmitted(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.admin(t, "admin_user", "admin")
	id := r.workshop(t, lastTerm, 1, "Python Basics", false)
	if _, err := upsert(t, r, "admin_user", id, time.Now(), new("Klaus 1443")); err != nil {
		t.Fatal(err)
	}

	got, err := upsert(t, r, "admin_user", id, time.Now().Add(day), nil)
	if err != nil || got.Session.GetLocation() != "Klaus 1443" {
		t.Errorf("got %v, %v", got, err)
	}
	// An empty room is no room.
	if got, err = upsert(t, r, "admin_user", id, time.Now().Add(day), new("  ")); err != nil || got.Session.Location != nil {
		t.Errorf("cleared: %v, %v", got, err)
	}
	long := string(make([]byte, 201))
	if _, err = upsert(t, r, "admin_user", id, time.Now(), &long); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("long room: %v", err)
	}
}

// Clearing keeps the event, QR code and check-ins; only its week goes. The term
// stays, or the row would turn into a club event and appear on /events.
func TestUpsertSessionClearsADateWithoutDeletingCheckInsOrMakingAClubEvent(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.admin(t, "admin_user", "admin")
	r.member(t, "alice", "Alice", "Adams", &lastTerm)
	id := r.workshop(t, lastTerm, 1, "Python Basics", false)
	session := r.session(t, lastTerm, 1, "Python Basics", time.Now())
	r.exec(t, `INSERT INTO event_check_in (event_id, user_id) VALUES ($1, 'alice')`, session)

	got, err := upsert(t, r, "admin_user", id, time.Time{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := got.Session
	if s.Id != session || s.BootcampWeek != nil || s.GetBootcampTerm() != lastTerm || s.BootcampOnly || s.GetKind() != "bootcamp" || s.GetLocation() != "Klaus 1443" || s.Title != "Python Basics" {
		t.Errorf("got %v", s)
	}
	var rows int
	if err := r.pool.QueryRow(t.Context(), `SELECT count(*) FROM event_check_in WHERE event_id = $1`, session).Scan(&rows); err != nil || rows != 1 {
		t.Errorf("%d check-ins left, %v", rows, err)
	}
	// Nothing left to clear is not an error either: the session is simply absent.
	if again, err := upsert(t, r, "admin_user", id, time.Time{}, nil); err != nil || again.Session != nil {
		t.Errorf("nothing to clear: %v, %v", again, err)
	}
}

func TestUpsertSessionRefusesAMissingWorkshopAndAnyoneButAdmins(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.admin(t, "admin_user", "admin")
	r.member(t, "alice", "Alice", "Adams", nil)
	id := r.workshop(t, thisTerm, 1, "Python", false)

	_, err := upsert(t, r, "admin_user", "00000000-0000-4000-8000-000000000001", time.Time{}, nil)
	rpctest.Refused(t, "missing", err, connect.CodeNotFound, "Workshop not found")
	_, err = upsert(t, r, "alice", id, time.Now(), nil)
	rpctest.Refused(t, "member", err, connect.CodePermissionDenied, "Admin access required")
	var n int
	if err := r.pool.QueryRow(t.Context(), `SELECT count(*) FROM event`).Scan(&n); err != nil || n != 0 {
		t.Errorf("%d events written, %v", n, err)
	}
}

func TestMyProgressReportsNotEnrolledRatherThanFailing(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.member(t, "alice", "Alice", "Adams", nil)
	r.member(t, "bob", "Bob", "Brown", &lastTerm)
	r.session(t, thisTerm, 1, "Python Basics", time.Now().Add(-day))
	rpctest.User(t, r.pool, "visitor")

	// Has to be renderable state, not an error: the page offers the bootcamp. Last
	// semester's intake does not carry into this one.
	for _, as := range []string{"alice", "bob", "visitor"} {
		res, err := r.as(as).MyProgress(t.Context(), connect.NewRequest(&queryv1.BootcampServiceMyProgressRequest{}))
		if err != nil || res.Msg.Enrolled || len(res.Msg.Sessions) != 0 || res.Msg.Term != thisTerm || res.Msg.Attended != 0 || res.Msg.Held != 0 {
			t.Errorf("%s: %v, %v", as, res, err)
		}
	}
}

func TestMyProgressSeparatesAttendedMissedAndStillToCome(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.member(t, "alice", "Alice", "Adams", &thisTerm)
	r.member(t, "bob", "Bob", "Brown", &thisTerm)
	now := time.Now()
	week1 := r.session(t, thisTerm, 1, "Python Basics", now.Add(-7*day))
	week2 := r.session(t, thisTerm, 2, "Control Flow", now.Add(-day))
	r.session(t, thisTerm, 3, "Functions", now.Add(6*day))
	r.session(t, lastTerm, 1, "Another cohort", now.Add(-day))
	r.exec(t, `INSERT INTO event_check_in (event_id, user_id) VALUES ($1, 'alice'), ($1, 'bob'), ($2, 'bob')`, week1, week2)

	res, err := r.as("alice").MyProgress(t.Context(), connect.NewRequest(&queryv1.BootcampServiceMyProgressRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	var got [][3]any
	for _, s := range res.Msg.Sessions {
		got = append(got, [3]any{s.GetWeek(), s.Attended, s.Past})
	}
	want := [][3]any{{int32(1), true, true}, {int32(2), false, true}, {int32(3), false, false}}
	if !res.Msg.Enrolled || fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("sessions %v, want %v", got, want)
	}
	// Missing week 2 is what makes these differ.
	if res.Msg.Attended != 1 || res.Msg.Held != 2 {
		t.Errorf("attended %d held %d, want 1 and 2", res.Msg.Attended, res.Msg.Held)
	}
	if s := res.Msg.Sessions[0]; s.Title != "Python Basics" || s.GetLocation() != "Klaus 1443" || !s.CheckInEnabled || s.Id != week1 {
		t.Errorf("first session %v", s)
	}
}

func setEnrolled(t *testing.T, r *rig, as string, enrolled bool) (*queryv1.BootcampServiceSetEnrolledResponse, error) {
	t.Helper()
	res, err := r.as(as).SetEnrolled(t.Context(), connect.NewRequest(&queryv1.BootcampServiceSetEnrolledRequest{Enrolled: enrolled}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

// The rules are membership.SetBootcamp's; this is what the caller sees of them.
func TestSetEnrolledOpensAndClosesTheCallersBootcamp(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.member(t, "alice", "Alice", "Adams", nil)
	r.member(t, "bob", "Bob", "Brown", nil)
	published := r.workshop(t, thisTerm, 1, "Python Basics", true)

	for _, enrolled := range []bool{true, true, false, false} {
		res, err := setEnrolled(t, r, "alice", enrolled)
		if err != nil || res.Enrolled != enrolled || res.Term != thisTerm {
			t.Fatalf("set %v: %v, %v", enrolled, res, err)
		}
		progress, err := r.as("alice").MyProgress(t.Context(), connect.NewRequest(&queryv1.BootcampServiceMyProgressRequest{}))
		if err != nil || progress.Msg.Enrolled != enrolled {
			t.Errorf("progress after %v: %v, %v", enrolled, progress, err)
		}
		if got := workshops(t, r, "alice"); enrolled != (len(got) == 1 && got[0].Id == published) {
			t.Errorf("workshops after %v: %v", enrolled, got)
		}
		if got := workshops(t, r, "bob"); len(got) != 0 {
			t.Errorf("another member got %v", got)
		}
	}
}

func TestSetEnrolledNeedsASessionAndAMembership(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	rpctest.User(t, r.pool, "visitor")
	r.member(t, "lapsed", "Lee", "Lapsed", &lastTerm)
	r.exec(t, `UPDATE member SET membership_end_date = now() - interval '1 day' WHERE user_id = 'lapsed'`)

	_, err := setEnrolled(t, r, "", true)
	rpctest.Refused(t, "anonymous", err, connect.CodeUnauthenticated, "Not authenticated")
	for _, as := range []string{"visitor", "lapsed"} {
		_, err := setEnrolled(t, r, as, true)
		rpctest.Refused(t, as, err, connect.CodePermissionDenied, "Join the club first. It is free.")
		if res, err := setEnrolled(t, r, as, false); err != nil || res.Enrolled {
			t.Errorf("%s removing: %v, %v", as, res, err)
		}
	}
	var term string
	if err := r.pool.QueryRow(t.Context(), `SELECT bootcamp_term FROM member WHERE user_id = 'lapsed'`).Scan(&term); err != nil || term != lastTerm {
		t.Errorf("an earlier semester became %q, %v", term, err)
	}
}

func attendance(t *testing.T, r *rig, as string, term *string) (*queryv1.BootcampServiceAttendanceResponse, error) {
	t.Helper()
	res, err := r.as(as).Attendance(t.Context(), connect.NewRequest(&queryv1.BootcampServiceAttendanceRequest{Term: term}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func TestAttendanceIsClosedToAMemberAndAVolunteer(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.member(t, "alice", "Alice", "Adams", &thisTerm)
	// A volunteer holds an admin row too, and is refused.
	r.admin(t, "volunteer_user", "volunteer")
	for _, as := range []string{"alice", "volunteer_user"} {
		_, err := attendance(t, r, as, nil)
		rpctest.Refused(t, as, err, connect.CodePermissionDenied, "Admin access required")
	}
}

// grid is two sessions already taught and one still to come, and two members.
func grid(t *testing.T, r *rig) (week1, week2, week3 string) {
	t.Helper()
	r.admin(t, "admin_user", "admin")
	r.member(t, "alice", "Alice", "Adams", &thisTerm)
	r.member(t, "bob", "Bob", "Brown", &thisTerm)
	now := time.Now()
	week1 = r.session(t, thisTerm, 1, "Python Basics", now.Add(-7*day))
	week2 = r.session(t, thisTerm, 2, "Control Flow", now.Add(-day))
	week3 = r.session(t, thisTerm, 3, "Functions", now.Add(6*day))
	// Alice made week 1 only; Bob made both that have happened.
	r.exec(t, `INSERT INTO event_check_in (event_id, user_id) VALUES ($1, 'alice'), ($1, 'bob'), ($2, 'bob')`, week1, week2)
	return week1, week2, week3
}

func TestAttendancePutsEveryMemberAgainstEverySession(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	week1, week2, _ := grid(t, r)

	got, err := attendance(t, r, "admin_user", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Members) != 2 {
		t.Fatalf("members %v", got.Members)
	}
	alice, bob := got.Members[0], got.Members[1]
	if alice.Name != "Alice Adams" || alice.AttendedCount != 1 || !slices.Equal(alice.AttendedEventIds, []string{week1}) || alice.Email != "alice@gatech.edu" || alice.GetSchool() != "Georgia Tech" {
		t.Errorf("alice %v", alice)
	}
	if bob.Name != "Bob Brown" || bob.AttendedCount != 2 || !slices.Equal(bob.AttendedEventIds, []string{week1, week2}) {
		t.Errorf("bob %v", bob)
	}
}

func TestAttendanceKeepsWhoeverAttendedAfterTheyAddALaterTerm(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.admin(t, "admin_user", "admin")
	r.member(t, "alice", "Alice", "Adams", &thisTerm)
	r.member(t, "bob", "Bob", "Brown", &thisTerm)
	old := r.session(t, lastTerm, 1, "Python Basics", time.Now().Add(-day))
	r.exec(t, `INSERT INTO event_check_in (event_id, user_id) VALUES ($1, 'alice')`, old)

	got, err := attendance(t, r, "admin_user", &lastTerm)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Members) != 1 || got.Members[0].UserId != "alice" || got.Members[0].AttendedCount != 1 || got.Stats.Enrolled != 1 {
		t.Errorf("got %v", got)
	}
}

func TestAttendanceCountsEachSessionsTurnoutAndAveragesOnlyWhatHasBeenHeld(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	grid(t, r)

	got, err := attendance(t, r, "admin_user", nil)
	if err != nil {
		t.Fatal(err)
	}
	var turnout []int32
	var past []bool
	for _, s := range got.Sessions {
		turnout = append(turnout, s.Attendance)
		past = append(past, s.Past)
		if s.CurrentCheckIns != s.Attendance || s.QrCode == "" {
			t.Errorf("session %v", s)
		}
	}
	if !slices.Equal(turnout, []int32{2, 1, 0}) || !slices.Equal(past, []bool{true, true, false}) {
		t.Errorf("turnout %v past %v", turnout, past)
	}
	// Three attendances over two held sessions: week 3 must not count.
	if st := got.Stats; st.Enrolled != 2 || st.SessionsPlanned != 3 || st.SessionsHeld != 2 || st.AverageAttendance != 1.5 {
		t.Errorf("stats %v", st)
	}
}

func TestAttendanceReadsTheCurrentTermWhenTheCallerNamesNone(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.svc.Now = clock(t, midFall)
	r.admin(t, "admin_user", "admin")
	got, err := attendance(t, r, "admin_user", nil)
	if err != nil || got.Term != "2026-fall" || !slices.Equal(got.Terms, []string{"2027-spring", "2026-fall"}) {
		t.Errorf("got %v, %v", got, err)
	}
}

// Past terms stay reachable, and a term with files but no sessions is selectable,
// newest by season rather than by alphabet. The running and the next semester are
// listed though nothing is filed under them.
func TestAttendanceListsEveryTermNewestFirstBySeason(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.svc.Now = clock(t, midFall)
	r.admin(t, "admin_user", "admin")
	r.session(t, "1999-fall", 1, "a", time.Now())
	r.session(t, "1999-spring", 1, "b", time.Now())
	r.workshop(t, "1998-fall", 1, "files only", false)
	r.workshop(t, "1999-fall", 1, "files too", false)

	got, err := attendance(t, r, "admin_user", new(" 1999-spring "))
	if err != nil {
		t.Fatal(err)
	}
	if got.Term != "1999-spring" || !slices.Equal(got.Terms, []string{"2027-spring", "2026-fall", "1999-fall", "1999-spring", "1998-fall"}) || len(got.Sessions) != 1 {
		t.Errorf("got %v", got)
	}
	long := "2026-spring and then some padding"
	if _, err := attendance(t, r, "admin_user", &long); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("long term: %v", err)
	}
}

// Staff prepare the next fall before it starts, with no earlier bootcamp
// needed. Nobody can file under the one after it.
func TestStaffPrepareTheNextSemesterBeforeItStarts(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.svc.Now = clock(t, midSpring)
	thisTerm, nextTerm := "2027-spring", "2027-fall"
	r.admin(t, "admin_user", "admin")
	r.member(t, "alice", "Alice", "Adams", &thisTerm)

	res, err := r.as("admin_user").CreateWorkshop(t.Context(), connect.NewRequest(&queryv1.BootcampServiceCreateWorkshopRequest{Week: 1, Title: "Python", Term: &nextTerm}))
	if err != nil || res.Msg.Workshop.Term != nextTerm {
		t.Fatalf("create: %v, %v", res, err)
	}
	when := timestamppb.New(time.Now().Add(200 * day))
	if _, err := r.as("admin_user").UpsertSession(t.Context(), connect.NewRequest(&queryv1.BootcampServiceUpsertSessionRequest{WorkshopId: res.Msg.Workshop.Id, SessionDate: when})); err != nil {
		t.Fatal(err)
	}
	if got := adminWorkshops(t, r, "admin_user", &nextTerm); len(got) != 1 || got[0].EventDate == nil {
		t.Errorf("next term's workshops: %v", got)
	}
	got, err := attendance(t, r, "admin_user", &nextTerm)
	if err != nil || got.Term != nextTerm || len(got.Sessions) != 1 || len(got.Members) != 0 {
		t.Errorf("next term's attendance: %v, %v", got, err)
	}

	later := membership.NextTerm(nextTerm)
	_, err = r.as("admin_user").CreateWorkshop(t.Context(), connect.NewRequest(&queryv1.BootcampServiceCreateWorkshopRequest{Week: 1, Title: "Python", Term: &later}))
	rpctest.Refused(t, "the term after next", err, connect.CodeInvalidArgument, "No bootcamp ran in "+later+".")

	// A member still gets the running semester only.
	progress, err := r.as("alice").MyProgress(t.Context(), connect.NewRequest(&queryv1.BootcampServiceMyProgressRequest{}))
	if err != nil || progress.Msg.Term != thisTerm || len(progress.Msg.Sessions) != 0 {
		t.Errorf("progress: %v, %v", progress, err)
	}
}

func TestAttendanceHidesTheDoorQRFromABugTesterAndRoundsTheAverage(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	week1, _, _ := grid(t, r)
	r.admin(t, "tester", "bug_tester")
	for i := range 2 {
		u := fmt.Sprintf("extra%d", i)
		r.member(t, u, "Extra", fmt.Sprint(i), &thisTerm)
		r.exec(t, `INSERT INTO event_check_in (event_id, user_id) VALUES ($1, $2)`, week1, u)
	}

	got, err := attendance(t, r, "tester", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range got.Sessions {
		if s.QrCode != "" {
			t.Errorf("the bug tester got code %q", s.QrCode)
		}
	}
	for _, m := range got.Members {
		if m.Email != "" {
			t.Errorf("the bug tester got address %q", m.Email)
		}
	}
	// Five attendances over two held sessions: 2.5.
	if got.Stats.AverageAttendance != 2.5 {
		t.Errorf("average %v, want 2.5", got.Stats.AverageAttendance)
	}
}
