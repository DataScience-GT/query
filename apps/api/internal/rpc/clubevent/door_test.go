// ports: packages/api/src/.internal-tests/qr-checkin.test.ts (Club event door QR, Bootcamp session, Check-in for non-members, Officer-side manual check-in)
// ports: packages/api/src/.internal-tests/derived-counts.db.test.ts (the events.checkIn cases: a check-in follows the rows, not a stored counter)
// ports: packages/api/src/.internal-tests/routers.test.ts (should allow member to check in using valid event QR code, should let non-members check into events)
package clubevent_test

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/timestamppb"

	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/jstime"
	"github.com/DataScience-GT/query/apps/api/internal/membership"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/rpctest"
)

func checkIn(t *testing.T, r *rig, as, qr string) (*queryv1.ClubEventServiceCheckInResponse, error) {
	t.Helper()
	res, err := r.as(as).CheckIn(t.Context(), connect.NewRequest(&queryv1.ClubEventServiceCheckInRequest{QrCode: qr}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

// A lapsed member is let in, and the check-in keeps their member row.
func TestCheckInAdmitsALapsedMemberAndKeepsTheirMemberRow(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	memberID := r.member(t, "lapsed_user", false, nil)
	id, qr := r.event(t, seed{})

	got, err := checkIn(t, r, "lapsed_user", qr)
	if err != nil || !got.Success || got.EventTitle != "General Meeting" {
		t.Fatalf("got %v, %v", got, err)
	}
	var stored, method string
	if err := r.pool.QueryRow(t.Context(), `SELECT member_id, check_in_method FROM event_check_in WHERE event_id = $1 AND user_id = 'lapsed_user'`, id).Scan(&stored, &method); err != nil {
		t.Fatal(err)
	}
	if stored != memberID || method != "qr_code" {
		t.Errorf("stored member %q method %q, want %q qr_code", stored, method, memberID)
	}
}

// Check-in is open to everyone signed in. A kickoff or interest meeting recruits
// members, so refusing everyone who is not one yet left those events with no
// attendance.
func TestCheckInAdmitsANonMemberWithNoMemberRow(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "guest_user")
	id, qr := r.event(t, seed{})

	if got, err := checkIn(t, r, "guest_user", qr); err != nil || !got.Success {
		t.Fatalf("got %v, %v", got, err)
	}
	var member *string
	var method string
	if err := r.pool.QueryRow(t.Context(), `SELECT member_id, check_in_method FROM event_check_in WHERE event_id = $1`, id).Scan(&member, &method); err != nil {
		t.Fatal(err)
	}
	if member != nil || method != "qr_code" {
		t.Errorf("member %v method %q, want none and qr_code", member, method)
	}
}

func TestCheckInRefusesTheUnsignedAndTheUnknownCode(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "guest_user")
	_, qr := r.event(t, seed{})

	_, err := checkIn(t, r, "", qr)
	rpctest.Refused(t, "anonymous", err, connect.CodeUnauthenticated, "Not authenticated")
	_, err = checkIn(t, r, "guest_user", "00000000-0000-4000-8000-000000000099")
	rpctest.Refused(t, "unknown code", err, connect.CodeNotFound, "Invalid QR code")
}

// A hackathon pass is JSON, not a uuid, so it is refused before the handler reads
// a row.
func TestCheckInRefusesAHackathonPassBeforeAnyRead(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "member_user")
	id, _ := r.event(t, seed{})

	hackathonBadge := `{"type":"CHECK_IN","hackathonId":"aaaaaaaa-1111-4111-8111-111111111111","participantId":"cccccccc-3333-4333-8333-333333333333"}`
	_, err := checkIn(t, r, "member_user", hackathonBadge)
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("got %v, want invalid_argument", err)
	}
	if n := r.checkIns(t, id); n != 0 {
		t.Errorf("%d check-ins written", n)
	}
}

// Added by the semester while a membership runs a year, so the door asks which
// term was added, not merely whether one ever was.
func TestBootcampSessionDoor(t *testing.T) {
	t.Parallel()
	thisTerm := membership.CurrentTerm(time.Now())
	const message = "This session is for members in this semester's bootcamp. Add it for free on the Bootcamp page."
	for _, tc := range []struct {
		name        string
		memberTerm  *string // nil: no member row at all
		hasMember   bool
		sessionTerm *string
		wantCode    connect.Code // 0 is admitted
		wantMessage string
	}{
		{name: "turns away a member whose bootcamp was last semester", hasMember: true, memberTerm: new("1999-fall"), wantCode: connect.CodePermissionDenied, wantMessage: message},
		{name: "turns away a member who never added the bootcamp", hasMember: true, wantCode: connect.CodePermissionDenied, wantMessage: message},
		{name: "turns away a non-member", wantCode: connect.CodePermissionDenied, wantMessage: message},
		{name: "admits a member enrolled for this term", hasMember: true, memberTerm: &thisTerm},
		// The session's own term decides, not the day it falls on.
		{name: "admits a member enrolled for the session's own term", hasMember: true, memberTerm: new("2031-spring"), sessionTerm: new("2031-spring")},
		{name: "turns away a current-term member from another term's session", hasMember: true, memberTerm: &thisTerm, sessionTerm: new("2031-spring"), wantCode: connect.CodePermissionDenied, wantMessage: message},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t)
			if tc.hasMember {
				r.member(t, "member_user", true, tc.memberTerm)
			} else {
				r.user(t, "member_user")
			}
			id, qr := r.event(t, seed{bootcampOnly: true, week: new(3), term: tc.sessionTerm})

			got, err := checkIn(t, r, "member_user", qr)
			if tc.wantCode == 0 {
				if err != nil || !got.Success {
					t.Fatalf("got %v, %v", got, err)
				}
				return
			}
			rpctest.Refused(t, tc.name, err, tc.wantCode, tc.wantMessage)
			if n := r.checkIns(t, id); n != 0 {
				t.Errorf("%d check-ins written", n)
			}
		})
	}
}

// The term of a bootcamp session is the one it was filed under, which a session
// with no stored term takes from the clock.
func TestBootcampSessionWithNoTermUsesTheCurrentOne(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	thisTerm := membership.CurrentTerm(time.Now())
	r.member(t, "member_user", true, &thisTerm)
	_, qr := r.event(t, seed{bootcampOnly: true})
	if got, err := checkIn(t, r, "member_user", qr); err != nil || !got.Success {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestBootcampSessionStillRefusesASecondScan(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	thisTerm := membership.CurrentTerm(time.Now())
	r.member(t, "member_user", true, &thisTerm)
	id, qr := r.event(t, seed{bootcampOnly: true, week: new(3), term: &thisTerm})

	if _, err := checkIn(t, r, "member_user", qr); err != nil {
		t.Fatal(err)
	}
	_, err := checkIn(t, r, "member_user", qr)
	rpctest.Refused(t, "second scan", err, connect.CodeAlreadyExists, "Already checked in")
	if n := r.checkIns(t, id); n != 1 {
		t.Errorf("%d check-ins, want 1", n)
	}
}

// An ordinary event must not start asking about the bootcamp.
func TestClubEventDoorLeavesTheBootcampAlone(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.member(t, "member_user", true, nil)
	_, qr := r.event(t, seed{})
	if got, err := checkIn(t, r, "member_user", qr); err != nil || !got.Success {
		t.Fatalf("got %v, %v", got, err)
	}
}

// Rotating the QR kills the printed one at once, and the fresh code works.
func TestRegenerateQRKillsTheOldPoster(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.admin(t, "admin_user", "admin")
	r.user(t, "member_user")
	id, old := r.event(t, seed{})

	rotated, err := r.as("admin_user").RegenerateQR(t.Context(), connect.NewRequest(&queryv1.ClubEventServiceRegenerateQRRequest{EventId: id}))
	if err != nil || rotated.Msg.Event.QrCode == old || rotated.Msg.Event.QrCode == "" || rotated.Msg.Event.GetCurrentCheckIns() != 0 {
		t.Fatalf("got %v, %v", rotated, err)
	}
	_, err = checkIn(t, r, "member_user", old)
	rpctest.Refused(t, "old poster", err, connect.CodeNotFound, "Invalid QR code")
	if got, err := checkIn(t, r, "member_user", rotated.Msg.Event.QrCode); err != nil || !got.Success {
		t.Errorf("fresh code: %v, %v", got, err)
	}
}

func TestRegenerateQRCountsTheRowsAndRefusesAMissingEvent(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.admin(t, "admin_user", "admin")
	r.user(t, "member_user")
	id, qr := r.event(t, seed{})
	if _, err := checkIn(t, r, "member_user", qr); err != nil {
		t.Fatal(err)
	}

	rotated, err := r.as("admin_user").RegenerateQR(t.Context(), connect.NewRequest(&queryv1.ClubEventServiceRegenerateQRRequest{EventId: id}))
	if err != nil || rotated.Msg.Event.GetCurrentCheckIns() != 1 {
		t.Errorf("got %v, %v", rotated, err)
	}
	_, err = r.as("admin_user").RegenerateQR(t.Context(), connect.NewRequest(&queryv1.ClubEventServiceRegenerateQRRequest{EventId: "00000000-0000-4000-8000-000000000001"}))
	rpctest.Refused(t, "missing event", err, connect.CodeNotFound, "Event not found")
}

func TestToggleCheckInClosesTheDoor(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.admin(t, "admin_user", "admin")
	r.user(t, "member_user")
	id, qr := r.event(t, seed{})

	if _, err := r.as("admin_user").ToggleCheckIn(t.Context(), connect.NewRequest(&queryv1.ClubEventServiceToggleCheckInRequest{EventId: id, Enabled: false})); err != nil {
		t.Fatal(err)
	}
	_, err := checkIn(t, r, "member_user", qr)
	rpctest.Refused(t, "closed door", err, connect.CodeInvalidArgument, "Check-in not enabled for this event")
}

// A write that touches no row must not report success for an event that is gone.
func TestToggleCheckInRefusesADeletedEvent(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.admin(t, "admin_user", "admin")
	_, err := r.as("admin_user").ToggleCheckIn(t.Context(), connect.NewRequest(&queryv1.ClubEventServiceToggleCheckInRequest{EventId: "00000000-0000-4000-8000-000000000001", Enabled: false}))
	rpctest.Refused(t, "deleted event", err, connect.CodeNotFound, "Event not found")
}

// The public listing stops advertising an event 24h after it starts; the door has
// to agree, or a photographed QR keeps admitting people afterwards.
func TestCheckInRefusesAnEventThatClosedMonthsAgo(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "member_user")
	id, qr := r.event(t, seed{date: time.Now().Add(-60 * day)})

	_, err := checkIn(t, r, "member_user", qr)
	rpctest.Refused(t, "stale code", err, connect.CodeInvalidArgument, "Check-in for this event has closed")
	if n := r.checkIns(t, id); n != 0 {
		t.Errorf("%d check-ins written", n)
	}
}

// Someone already inside is told so, not that the event is full.
func TestCheckInTellsAnAdmittedMemberTheyAreInNotThatTheEventIsFull(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "member_user")
	_, qr := r.event(t, seed{cap: new(1)})
	if _, err := checkIn(t, r, "member_user", qr); err != nil {
		t.Fatal(err)
	}
	_, err := checkIn(t, r, "member_user", qr)
	rpctest.Refused(t, "rescan", err, connect.CodeAlreadyExists, "Already checked in")
}

// The door reads the badge, then writes it. What keeps two in-flight scans of the
// same badge from both passing the guard is unique(event_id, user_id), reported as
// the same conflict a rescan gets.
func TestADoubleTappedBadgeCountsOnce(t *testing.T) {
	t.Parallel()
	for _, capped := range []*int{nil, new(5)} {
		t.Run(fmt.Sprintf("cap %v", capped != nil), func(t *testing.T) {
			t.Parallel()
			r := newRig(t)
			r.user(t, "member_user")
			id, qr := r.event(t, seed{cap: capped})

			errs := make([]error, 4)
			var wg sync.WaitGroup
			for i := range errs {
				wg.Go(func() { _, errs[i] = checkIn(t, r, "member_user", qr) })
			}
			wg.Wait()

			ok := 0
			for _, err := range errs {
				switch {
				case err == nil:
					ok++
				case connect.CodeOf(err) != connect.CodeAlreadyExists:
					t.Errorf("got %v, want already_exists", err)
				}
			}
			if ok != 1 || r.checkIns(t, id) != 1 {
				t.Errorf("%d succeeded and %d rows, want 1 and 1", ok, r.checkIns(t, id))
			}
		})
	}
}

// Capacity holds because the event row lock serialises the scanners and the count
// of rows is taken under it, so a late scanner sees the others' rows and is turned
// away rather than pushing the event over.
func TestCheckInNeverAdmitsMoreThanTheCap(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	const people, capacity = 8, 3
	id, qr := r.event(t, seed{cap: new(capacity)})
	for i := range people {
		r.user(t, fmt.Sprintf("member_%d", i))
	}

	errs := make([]error, people)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Go(func() { _, errs[i] = checkIn(t, r, fmt.Sprintf("member_%d", i), qr) })
	}
	wg.Wait()

	ok := 0
	for _, err := range errs {
		if err == nil {
			ok++
			continue
		}
		rpctest.Refused(t, "late scanner", err, connect.CodeInvalidArgument, "Event is full")
	}
	if ok != capacity || r.checkIns(t, id) != capacity {
		t.Errorf("%d succeeded and %d rows, want %d", ok, r.checkIns(t, id), capacity)
	}
}

// The count is the rows, so a user's deletion that cascades their check-in away
// makes room again: nothing is stored to drift.
func TestCheckInFollowsTheRowsNotAStoredCounter(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	for _, id := range []string{"u0", "u1", "u2", "u3"} {
		r.user(t, id)
	}
	id, qr := r.event(t, seed{cap: new(2)})
	for _, u := range []string{"u0", "u1"} {
		r.exec(t, `INSERT INTO event_check_in (event_id, user_id) VALUES ($1, $2)`, id, u)
	}

	_, err := checkIn(t, r, "u2", qr)
	rpctest.Refused(t, "rows fill the event", err, connect.CodeInvalidArgument, "Event is full")

	// Free a seat by deleting a row.
	r.exec(t, `DELETE FROM event_check_in WHERE event_id = $1 AND user_id = 'u1'`, id)
	if got, err := checkIn(t, r, "u2", qr); err != nil || !got.Success {
		t.Fatalf("room left: %v, %v", got, err)
	}
	_, err = checkIn(t, r, "u3", qr)
	rpctest.Refused(t, "full again", err, connect.CodeInvalidArgument, "Event is full")

	// A deleted account's check-in goes with it, and the seat is free once more.
	r.exec(t, `DELETE FROM "user" WHERE id = 'u0'`)
	if got, err := checkIn(t, r, "u3", qr); err != nil || !got.Success {
		t.Errorf("after the cascade: %v, %v", got, err)
	}
}

func TestCreateConflictNamesTheWeek(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.admin(t, "admin_user", "admin")
	create := func(req *queryv1.ClubEventServiceCreateRequest) error {
		_, err := r.as("admin_user").Create(t.Context(), connect.NewRequest(req))
		return err
	}
	date := timestamppb.New(time.Now())
	if err := create(&queryv1.ClubEventServiceCreateRequest{Title: "Week 3", EventDate: date, BootcampWeek: new(int32(3))}); err != nil {
		t.Fatal(err)
	}
	err := create(&queryv1.ClubEventServiceCreateRequest{Title: "Week 3 again", EventDate: date, BootcampWeek: new(int32(3))})
	rpctest.Refused(t, "second week 3", err, connect.CodeAlreadyExists, "Week 3 of this bootcamp already has a session. Edit that one instead.")
}

func TestCreateFilesAWeekUnderTheCurrentTermAndMakesAFreshQR(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.admin(t, "admin_user", "admin")

	res, err := r.as("admin_user").Create(t.Context(), connect.NewRequest(&queryv1.ClubEventServiceCreateRequest{
		Title: "General Meeting", EventDate: timestamppb.New(time.Now()), BootcampWeek: new(int32(2)), MaxCheckIns: new(int32(40)),
	}))
	if err != nil {
		t.Fatal(err)
	}
	e := res.Msg.Event
	if e.Title != "General Meeting" || e.QrCode == "" || e.GetBootcampTerm() != membership.CurrentTerm(time.Now()) || e.GetKind() != "bootcamp" ||
		e.GetCurrentCheckIns() != 0 || e.CurrentCheckIns == nil || e.GetMaxCheckIns() != 40 || !e.CheckInEnabled || e.CreatedById != "admin_user" {
		t.Errorf("got %v", e)
	}
	plain, err := r.as("admin_user").Create(t.Context(), connect.NewRequest(&queryv1.ClubEventServiceCreateRequest{Title: "Social", EventDate: timestamppb.New(time.Now())}))
	if err != nil || plain.Msg.Event.BootcampTerm != nil || plain.Msg.Event.GetKind() != "club" || plain.Msg.Event.QrCode == e.QrCode {
		t.Errorf("plain event: %v, %v", plain, err)
	}
}

// Check-in by name: an officer records somebody who is not a member.
func TestManualCheckIn(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.admin(t, "officer_user", "admin")
	r.exec(t, `INSERT INTO "user" (id, email, name) VALUES ('guest_user', 'ada@gatech.edu', 'Ada')`)
	id, _ := r.event(t, seed{})
	manual := func(as, eventID, email string) (*queryv1.ClubEventServiceManualCheckInResponse, error) {
		res, err := r.as(as).ManualCheckIn(t.Context(), connect.NewRequest(&queryv1.ClubEventServiceManualCheckInRequest{EventId: eventID, Email: email}))
		if err != nil {
			return nil, err
		}
		return res.Msg, nil
	}

	// The email is trimmed and lowercased before anybody is looked up.
	got, err := manual("officer_user", id, "  ADA@GaTech.edu ")
	if err != nil || got.Name != "Ada" || got.IsMember || !got.Success {
		t.Fatalf("got %v, %v", got, err)
	}
	var userID, method string
	if err := r.pool.QueryRow(t.Context(), `SELECT user_id, check_in_method FROM event_check_in WHERE event_id = $1`, id).Scan(&userID, &method); err != nil {
		t.Fatal(err)
	}
	if userID != "guest_user" || method != "manual" {
		t.Errorf("stored %q by %q, want guest_user by manual", userID, method)
	}

	_, err = manual("officer_user", id, "ada@gatech.edu")
	rpctest.Refused(t, "second time", err, connect.CodeAlreadyExists, "Ada is already checked in.")
	_, err = manual("officer_user", id, "nobody@gatech.edu")
	rpctest.Refused(t, "nobody", err, connect.CodeNotFound, "Nobody has signed in with that email yet. They need an account first.")
	_, err = manual("officer_user", "00000000-0000-4000-8000-000000000001", "ada@gatech.edu")
	rpctest.Refused(t, "missing event", err, connect.CodeNotFound, "Event not found")
	r.user(t, "member_user")
	_, err = manual("member_user", id, "ada@gatech.edu")
	rpctest.Refused(t, "not staff", err, connect.CodePermissionDenied, "Admin access required")
}

func TestManualCheckInReportsAMemberAndNamesAnAccountWithNoName(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.admin(t, "admin_user", "admin")
	r.member(t, "member_user", true, nil)
	r.exec(t, `UPDATE "user" SET email = 'member@gatech.edu' WHERE id = 'member_user'`)
	id, _ := r.event(t, seed{})

	res, err := r.as("admin_user").ManualCheckIn(t.Context(), connect.NewRequest(&queryv1.ClubEventServiceManualCheckInRequest{EventId: id, Email: "member@gatech.edu"}))
	if err != nil || !res.Msg.IsMember || res.Msg.Name != "member@gatech.edu" {
		t.Errorf("got %v, %v", res, err)
	}
}

func TestManualCheckInRefusesAnEmailThatIsNotOne(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.admin(t, "admin_user", "admin")
	id, _ := r.event(t, seed{})
	for _, email := range []string{"", "not an email", "a@b", "a..b@c.edu"} {
		_, err := r.as("admin_user").ManualCheckIn(t.Context(), connect.NewRequest(&queryv1.ClubEventServiceManualCheckInRequest{EventId: id, Email: email}))
		if connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%q: got %v, want invalid_argument", email, err)
		}
	}
}

// Check-in from the member's own pass.
func TestScanMemberPass(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.admin(t, "admin_user", "admin")
	memberID := r.member(t, "member_user", true, nil)
	id, _ := r.event(t, seed{})
	var pass string
	if err := r.pool.QueryRow(t.Context(), `SELECT pass_code FROM member WHERE id = $1`, memberID).Scan(&pass); err != nil {
		t.Fatal(err)
	}
	scan := func(as, eventID, code string) (*queryv1.ClubEventServiceScanMemberPassResponse, error) {
		res, err := r.as(as).ScanMemberPass(t.Context(), connect.NewRequest(&queryv1.ClubEventServiceScanMemberPassRequest{EventId: eventID, PassCode: code}))
		if err != nil {
			return nil, err
		}
		return res.Msg, nil
	}

	got, err := scan("admin_user", id, pass)
	if err != nil || got.Name != "Ada Lovelace" || !got.MembershipActive {
		t.Fatalf("got %v, %v", got, err)
	}
	var stored string
	if err := r.pool.QueryRow(t.Context(), `SELECT member_id FROM event_check_in WHERE event_id = $1 AND user_id = 'member_user'`, id).Scan(&stored); err != nil || stored != memberID {
		t.Errorf("stored member %q, %v; want %q", stored, err, memberID)
	}
	_, err = scan("admin_user", id, pass)
	rpctest.Refused(t, "second scan", err, connect.CodeAlreadyExists, "Ada Lovelace is already checked in.")
	_, err = scan("admin_user", id, "cccccccc-1111-4111-8111-111111111111")
	rpctest.Refused(t, "rotated pass", err, connect.CodeNotFound, "Unrecognised pass. It may have been rotated.")
	_, err = scan("admin_user", "00000000-0000-4000-8000-000000000001", pass)
	rpctest.Refused(t, "missing event", err, connect.CodeNotFound, "Event not found")
	r.user(t, "other_user")
	_, err = scan("other_user", id, pass)
	rpctest.Refused(t, "not staff", err, connect.CodePermissionDenied, "Admin access required")

	// Not a uuid at all: the schema's own message.
	_, err = scan("admin_user", id, "member-pass")
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("got %v, want invalid_argument", err)
	}
}

// An officer scanning has already made the call; the UI just says so.
func TestScanMemberPassAdmitsALapsedMemberAndReportsItInactive(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.admin(t, "admin_user", "admin")
	r.member(t, "member_user", false, nil)
	r.exec(t, `UPDATE member SET membership_end_date = $1 WHERE user_id = 'member_user'`, jstime.Millis(time.Now().Add(-day)))
	id, _ := r.event(t, seed{})
	var pass string
	if err := r.pool.QueryRow(t.Context(), `SELECT pass_code FROM member WHERE user_id = 'member_user'`).Scan(&pass); err != nil {
		t.Fatal(err)
	}

	res, err := r.as("admin_user").ScanMemberPass(t.Context(), connect.NewRequest(&queryv1.ClubEventServiceScanMemberPassRequest{EventId: id, PassCode: pass}))
	if err != nil || !res.Msg.Success || res.Msg.MembershipActive {
		t.Errorf("got %v, %v", res, err)
	}
}

func TestRemoveAttendance(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.admin(t, "officer_user", "admin")
	r.user(t, "guest_user")
	id, qr := r.event(t, seed{})
	if _, err := checkIn(t, r, "guest_user", qr); err != nil {
		t.Fatal(err)
	}
	remove := func(user string) error {
		_, err := r.as("officer_user").RemoveAttendance(t.Context(), connect.NewRequest(&queryv1.ClubEventServiceRemoveAttendanceRequest{EventId: id, UserId: user}))
		return err
	}

	if err := remove("guest_user"); err != nil || r.checkIns(t, id) != 0 {
		t.Fatalf("got %v, %d rows", err, r.checkIns(t, id))
	}
	rpctest.Refused(t, "not there", remove("guest_user"), connect.CodeNotFound, "That person is not checked in to this event.")
}

func TestOfficerCheckInsAreRefusedToAnyoneWhoIsNotStaff(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "member_user")
	id, _ := r.event(t, seed{})
	_, err := r.as("member_user").RemoveAttendance(t.Context(), connect.NewRequest(&queryv1.ClubEventServiceRemoveAttendanceRequest{EventId: id, UserId: "x"}))
	rpctest.Refused(t, "not staff", err, connect.CodePermissionDenied, "Admin access required")
}

// A hackathon volunteer holds an admin row, but the club door is not theirs.
func TestClubDoorIsRefusedToAHackathonVolunteer(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.admin(t, "volunteer_user", "volunteer")
	id, _ := r.event(t, seed{})
	c := r.as("volunteer_user")
	ctx := t.Context()

	_, err := c.ManualCheckIn(ctx, connect.NewRequest(&queryv1.ClubEventServiceManualCheckInRequest{EventId: id, Email: "ada@gatech.edu"}))
	rpctest.Refused(t, "manual", err, connect.CodePermissionDenied, "Admin access required")
	_, err = c.ScanMemberPass(ctx, connect.NewRequest(&queryv1.ClubEventServiceScanMemberPassRequest{EventId: id, PassCode: "00000000-0000-4000-8000-000000000001"}))
	rpctest.Refused(t, "pass", err, connect.CodePermissionDenied, "Admin access required")
	_, err = c.Attendees(ctx, connect.NewRequest(&queryv1.ClubEventServiceAttendeesRequest{EventId: id}))
	rpctest.Refused(t, "attendees", err, connect.CodePermissionDenied, "Admin access required")
	_, err = c.RemoveAttendance(ctx, connect.NewRequest(&queryv1.ClubEventServiceRemoveAttendanceRequest{EventId: id, UserId: "x"}))
	rpctest.Refused(t, "remove", err, connect.CodePermissionDenied, "Admin access required")
}

// A bug tester reads the roster but cannot work the door.
func TestClubDoorLetsABugTesterReadOnly(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.admin(t, "tester_user", "bug_tester")
	id, _ := r.event(t, seed{})
	c := r.as("tester_user")

	if _, err := c.Attendees(t.Context(), connect.NewRequest(&queryv1.ClubEventServiceAttendeesRequest{EventId: id})); err != nil {
		t.Errorf("attendees: %v", err)
	}
	_, err := c.ManualCheckIn(t.Context(), connect.NewRequest(&queryv1.ClubEventServiceManualCheckInRequest{EventId: id, Email: "ada@gatech.edu"}))
	rpctest.Refused(t, "manual", err, connect.CodePermissionDenied, "Bug testers have read-only access. Ask an admin to make this change.")
}

func preview(t *testing.T, r *rig, as, qr string) (*queryv1.ClubEventServicePreviewCheckInResponse, error) {
	t.Helper()
	res, err := r.as(as).PreviewCheckIn(t.Context(), connect.NewRequest(&queryv1.ClubEventServicePreviewCheckInRequest{QrCode: qr}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

// The confirm screen names the event, and recording nothing is the point.
func TestPreviewCheckInNamesTheEventAndRecordsNothing(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "member_user")
	id, qr := r.event(t, seed{title: "Kickoff", location: new("Klaus 1116")})

	got, err := preview(t, r, "member_user", qr)
	if err != nil || got.Id != id || got.Name != "Kickoff" || got.GetLocation() != "Klaus 1116" || got.StartsAt == nil {
		t.Fatalf("got %v, %v", got, err)
	}
	if n := r.checkIns(t, id); n != 0 {
		t.Errorf("%d check-ins written", n)
	}
	if b, _ := protojson.Marshal(got); strings.Contains(string(b), qr) {
		t.Error("the preview carries the QR code")
	}
}

func TestPreviewCheckInRefusesTheUnsignedAndTheUnknownCode(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "member_user")
	_, qr := r.event(t, seed{})

	_, err := preview(t, r, "", qr)
	rpctest.Refused(t, "anonymous", err, connect.CodeUnauthenticated, "Not authenticated")
	_, err = preview(t, r, "member_user", "00000000-0000-4000-8000-000000000099")
	rpctest.Refused(t, "unknown code", err, connect.CodeNotFound, "That QR is not for a club event.")
	_, err = preview(t, r, "member_user", "not-a-uuid")
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("got %v, want invalid_argument", err)
	}
}

// A bootcamp session's room is for enrolled members.
func TestPreviewCheckInHidesABootcampSessionsRoom(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "member_user")
	_, qr := r.event(t, seed{week: new(3), term: new("Spring 2026"), location: new("Klaus 2447")})

	got, err := preview(t, r, "member_user", qr)
	if err != nil || got.Location != nil {
		t.Errorf("got %v, %v", got, err)
	}
}
