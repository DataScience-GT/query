// ports: packages/api/src/.internal-tests/qr-checkin.test.ts (Hackathon participant pass)
// ports: packages/api/src/.internal-tests/hackathon-admin-edge.test.ts (Volunteer scan tier, Bug tester tier, Badge scanning at the door, Event check-in rules)
// ports: packages/api/src/.internal-tests/hackathon-flow.test.ts (participant statuses, check-in across multiple events)
// ports: packages/api/src/.internal-tests/routers.test.ts (should scan participant event pass and prevent duplicate check-ins)
// ports: packages/api/src/.internal-tests/discord-link.db.test.ts (a first check-in gives a flower to anyone who still has none)
// ports: packages/api/src/.internal-tests/resilience.test.ts (double-scan cases)
package hackathoncheckin_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/sites/backend/internal/checkin"
	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/testdb"
)

type scanResult = queryv1.HackathonCheckInServiceScanParticipantPassResponse

func (r *rig) scan(t *testing.T, caller, hackathon, event, participant string) (*scanResult, error) {
	t.Helper()
	res, err := r.as(caller).ScanParticipantPass(t.Context(), connect.NewRequest(&queryv1.HackathonCheckInServiceScanParticipantPassRequest{
		HackathonId: hackathon, EventId: event, ParticipantId: participant,
	}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func (r *rig) admit(t *testing.T, caller, hackathon, event, participant string) (*queryv1.HackathonCheckInServiceAdmitResponse, error) {
	t.Helper()
	res, err := r.as(caller).Admit(t.Context(), connect.NewRequest(&queryv1.HackathonCheckInServiceAdmitRequest{
		HackathonId: hackathon, EventId: event, ParticipantId: participant,
	}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func (r *rig) manual(t *testing.T, caller, hackathon, event, participant string) (*queryv1.HackathonCheckInServiceManualEventCheckInResponse, error) {
	t.Helper()
	res, err := r.as(caller).ManualEventCheckIn(t.Context(), connect.NewRequest(&queryv1.HackathonCheckInServiceManualEventCheckInRequest{
		HackathonId: hackathon, EventId: event, ParticipantId: participant,
	}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func TestScanRecordsAttendanceAndChecksTheParticipantIn(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin := r.staff(t, "admin")
	pid, _ := r.participant(t, r.hackathon, "approved", "Ada", "Lovelace")
	ev := r.live(t, r.hackathon, "Lunch", 25)
	r.cache.Set("hackathon:"+r.hackathon+":events", "stale", time.Hour)

	res, err := r.scan(t, admin, r.hackathon, ev, pid)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Success || !res.CheckedIn || res.PointsAwarded != 25 || res.EventName != "Lunch" || res.Name != "User AdaLovelace" || res.Message != "Successfully checked in User AdaLovelace!" {
		t.Errorf("response = %v", res)
	}

	// The attendance row says how it was recorded, by whom, and what it was worth.
	var method *string
	var by *string
	var awarded *int32
	if err := r.pool.QueryRow(t.Context(), `SELECT method, checked_in_by_id, points_awarded FROM hackathon_event_attendee WHERE event_id = $1 AND participant_id = $2`, ev, pid).Scan(&method, &by, &awarded); err != nil {
		t.Fatal(err)
	}
	if method == nil || *method != "scan" || by == nil || *by != admin || awarded == nil || *awarded != 25 {
		t.Errorf("attendance row = %v %v %v", method, by, awarded)
	}
	// The first scan is the check-in: it is what lets the team submit.
	if st := r.status(t, pid); st != "checked_in" {
		t.Errorf("status = %q", st)
	}
	if at := one[*time.Time](t, r, `SELECT checked_in_at FROM hackathon_participant WHERE id = $1`, pid); at == nil {
		t.Error("arrival time was not stamped")
	}
	// The public schedule shows how many people came, so its key goes.
	if r.cached("hackathon:" + r.hackathon + ":events") {
		t.Error("the event list was left in the cache")
	}
}

func TestScanKeepsTheFirstArrivalTime(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin := r.staff(t, "admin")
	pid, _ := r.participant(t, r.hackathon, "approved", "Ada", "Lovelace")
	first, second := r.live(t, r.hackathon, "Lunch", 5), r.event(t, r.hackathon, "Dinner", "meal", time.Now().Add(-hour), 4*hour, 5)
	if _, err := r.scan(t, admin, r.hackathon, first, pid); err != nil {
		t.Fatal(err)
	}
	arrived := one[time.Time](t, r, `SELECT checked_in_at FROM hackathon_participant WHERE id = $1`, pid)
	time.Sleep(5 * time.Millisecond)

	res, err := r.scan(t, admin, r.hackathon, second, pid)
	if err != nil || res.CheckedIn {
		t.Fatalf("second scan = %v, %v", res, err)
	}
	if again := one[time.Time](t, r, `SELECT checked_in_at FROM hackathon_participant WHERE id = $1`, pid); !again.Equal(arrived) {
		t.Errorf("arrival moved from %v to %v", arrived, again)
	}
}

func TestScanDoesNotOverwriteAStatusChangedSinceTheRead(t *testing.T) {
	t.Parallel()
	pool, _ := testdb.New(t)
	r := rigOn(t, pool, hooked{Pool: pool, hook: func(ctx context.Context, tx pgx.Tx, sql string) {
		// An organizer rejects them between the read and the write.
		if strings.Contains(sql, "SET registration_status = 'checked_in'") {
			if _, err := tx.Exec(ctx, `UPDATE hackathon_participant SET registration_status = 'rejected'`); err != nil {
				t.Error(err)
			}
		}
	}})
	admin := r.staff(t, "admin")
	pid, _ := r.participant(t, r.hackathon, "approved", "Ada", "Lovelace")

	res, err := r.scan(t, admin, r.hackathon, r.live(t, r.hackathon, "Lunch", 5), pid)
	if err != nil || res.CheckedIn {
		t.Fatalf("scan = %v, %v", res, err)
	}
	if st := r.status(t, pid); st != "rejected" {
		t.Errorf("status = %q: the scan overwrote the decision", st)
	}
}

func TestScanRefusesAnyoneNotAccepted(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin := r.staff(t, "admin")
	ev := r.live(t, r.hackathon, "Opening Ceremony", 0)
	for _, status := range []string{"pending", "waitlisted", "rejected"} {
		pid, _ := r.participant(t, r.hackathon, status, "Ada", "Lovelace")
		_, err := r.scan(t, admin, r.hackathon, ev, pid)
		refused(t, status, err, connect.CodePermissionDenied, "User AdaLovelace is not accepted for this hackathon (status: "+status+").")
		if n := r.attendance(t, ev, pid); n != 0 {
			t.Errorf("%s: %d attendance rows", status, n)
		}
	}
	for _, status := range []string{"approved", "checked_in"} {
		pid, _ := r.participant(t, r.hackathon, status, "Ada", "Lovelace")
		if res, err := r.scan(t, admin, r.hackathon, ev, pid); err != nil || !res.Success {
			t.Errorf("%s: %v, %v", status, res, err)
		}
	}
}

func TestScanRefusesABannedPerson(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin := r.staff(t, "admin")
	pid, uid := r.participant(t, r.hackathon, "approved", "Ada", "Lovelace")
	// Bans are stored trimmed and lowercased.
	r.exec(t, `INSERT INTO hackathon_ban (email, reason) SELECT lower(email), 'test' FROM "user" WHERE id = $1`, uid)
	ev := r.live(t, r.hackathon, "Lunch", 5)

	_, err := r.scan(t, admin, r.hackathon, ev, pid)
	refused(t, "banned", err, connect.CodePermissionDenied, "User AdaLovelace is banned from hackathons and can't be checked in.")
	if r.attendance(t, ev, pid) != 0 || r.status(t, pid) != "approved" {
		t.Error("a banned person was checked in")
	}
}

func TestScanNeverRecordsAPassOfAnotherHackathon(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin := r.staff(t, "admin")
	pid, _ := r.participant(t, r.hackathon, "approved", "Ada", "Lovelace")
	ev := r.live(t, r.hackathon, "Lunch", 5)
	otherEvent := r.live(t, r.other, "Elsewhere", 5)

	_, err := r.scan(t, admin, r.other, ev, pid)
	refused(t, "pass of another edition", err, connect.CodeNotFound, "Participant not found or not registered for this hackathon.")
	_, err = r.scan(t, admin, r.hackathon, otherEvent, pid)
	refused(t, "event of another edition", err, connect.CodeNotFound, "Event not found.")
	if n := r.count(t, `SELECT count(*) FROM hackathon_event_attendee`); n != 0 {
		t.Errorf("%d attendance rows", n)
	}
}

func TestScanShowsADuplicateAsAReadableConflict(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin := r.staff(t, "admin")
	pid, _ := r.participant(t, r.hackathon, "approved", "Ada", "Lovelace")
	ev := r.live(t, r.hackathon, "Keynote", 5)
	if _, err := r.scan(t, admin, r.hackathon, ev, pid); err != nil {
		t.Fatal(err)
	}
	_, err := r.scan(t, admin, r.hackathon, ev, pid)
	refused(t, "second scan", err, connect.CodeAlreadyExists, "User AdaLovelace is already checked into Keynote.")
	if n := r.flags(t); n != 0 {
		t.Errorf("a duplicate scan left %d flags", n)
	}
}

func TestTwoScannersRacingAwardThePointsOnce(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin := r.staff(t, "admin")
	pid, _ := r.participant(t, r.hackathon, "approved", "Ada", "Lovelace")
	ev := r.live(t, r.hackathon, "Keynote", 5)

	errs := results(8, func(int) error {
		_, err := r.scan(t, admin, r.hackathon, ev, pid)
		return err
	})
	won := 0
	for _, err := range errs {
		switch {
		case err == nil:
			won++
		case connect.CodeOf(err) != connect.CodeAlreadyExists:
			t.Errorf("unexpected refusal: %v", err)
		}
	}
	if n := r.attendance(t, ev, pid); won != 1 || n != 1 {
		t.Errorf("%d scans succeeded and left %d rows", won, n)
	}
	if st := r.status(t, pid); st != "checked_in" {
		t.Errorf("status = %q", st)
	}
}

func TestScanRefusesAnEventThatRunsAtTheSameTimeAndFlagsIt(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin := r.staff(t, "admin")
	pid, _ := r.participant(t, r.hackathon, "approved", "Ada", "Lovelace")
	bny := r.event(t, r.hackathon, "BNY Workshop", "workshop", time.Now().Add(-2*hour), 4*hour, 10)
	r.attended(t, bny, pid, time.Now().Add(-90*minute))
	fireside := r.event(t, r.hackathon, "Full Sail Fireside", "sponsor_session", time.Now().Add(-3*hour), 4*hour, 10)

	_, err := r.scan(t, admin, r.hackathon, fireside, pid)
	refused(t, "overlap", err, connect.CodePermissionDenied,
		"User AdaLovelace is already checked into BNY Workshop, which runs at the same time as Full Sail Fireside. If that was a mistake, remove them from BNY Workshop first.")

	// No attendance and no arrival, but the attempt is on record for organizers: it
	// is the one write that survives the refusal.
	if r.attendance(t, fireside, pid) != 0 || r.status(t, pid) != "approved" {
		t.Error("the refused scan left a trace in the roster")
	}
	var rule, method, conflict string
	var by *string
	if err := r.pool.QueryRow(t.Context(), `SELECT rule, method, conflict_event_id, attempted_by_id FROM hackathon_check_in_flag WHERE event_id = $1`, fireside).Scan(&rule, &method, &conflict, &by); err != nil {
		t.Fatalf("flag: %v", err)
	}
	if rule != "overlap" || method != "scan" || conflict != bny || by == nil || *by != admin {
		t.Errorf("flag = %s %s %s %v", rule, method, conflict, by)
	}
}

func TestScanRefusesAScanWithinThirtyMinutesOfTheLastCheckIn(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin := r.staff(t, "admin")
	pid, _ := r.participant(t, r.hackathon, "approved", "Ada", "Lovelace")
	bny := r.event(t, r.hackathon, "BNY Workshop", "workshop", time.Now().Add(-5*hour), hour, 10)
	r.attended(t, bny, pid, time.Now().Add(-10*minute).Add(-time.Second))
	fireside := r.live(t, r.hackathon, "Full Sail Fireside", 10)

	_, err := r.scan(t, admin, r.hackathon, fireside, pid)
	refused(t, "too soon", err, connect.CodePermissionDenied,
		"User AdaLovelace checked into BNY Workshop 10 minutes ago. Event check-ins have to be at least 30 minutes apart. If that was a mistake, remove them from BNY Workshop first.")
	// The whole scan rolls back: no attendance, and no arrival either.
	if r.attendance(t, fireside, pid) != 0 || r.status(t, pid) != "approved" {
		t.Error("the refused scan left a trace in the roster")
	}
}

func TestMealsAreNotHeldToTheRules(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin := r.staff(t, "admin")
	pid, _ := r.participant(t, r.hackathon, "checked_in", "Ada", "Lovelace")
	bny := r.event(t, r.hackathon, "BNY Workshop", "workshop", time.Now().Add(-hour), 2*hour, 10)
	r.attended(t, bny, pid, time.Now().Add(-5*minute))
	dinner := r.event(t, r.hackathon, "Dinner", "meal", time.Now().Add(-hour), 2*hour, 0)

	if res, err := r.manual(t, admin, r.hackathon, dinner, pid); err != nil || res.EventName != "Dinner" {
		t.Errorf("manual = %v, %v", res, err)
	}
	if n := r.attendance(t, dinner, pid); n != 1 {
		t.Errorf("%d dinner rows", n)
	}
}

func TestScanRefusesAnEventThatAlreadyEnded(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin := r.staff(t, "admin")
	pid, _ := r.participant(t, r.hackathon, "approved", "Ada", "Lovelace")
	ev := r.event(t, r.hackathon, "Lunch", "meal", time.Now().Add(-3*hour), 2*hour, 5)

	_, err := r.scan(t, admin, r.hackathon, ev, pid)
	refused(t, "ended", err, connect.CodePermissionDenied, "Lunch has already ended.")
	if r.attendance(t, ev, pid) != 0 {
		t.Error("an ended event took a check-in")
	}
}

func TestScanIsForEventStaffOnly(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	pid, _ := r.participant(t, r.hackathon, "approved", "Ada", "Lovelace")
	ev := r.live(t, r.hackathon, "Lunch", 5)
	hacker := r.user(t, "hacker", "A Hacker")

	_, err := r.scan(t, hacker, r.hackathon, ev, pid)
	refused(t, "no role", err, connect.CodePermissionDenied, "Event staff access required")
	_, err = r.scan(t, "", r.hackathon, ev, pid)
	refused(t, "anonymous", err, connect.CodeUnauthenticated, "Not authenticated")

	// A bug tester reads and nothing else.
	tester := r.staff(t, "bug_tester")
	for what, call := range map[string]func() error{
		"scan":  func() error { _, err := r.scan(t, tester, r.hackathon, ev, pid); return err },
		"admit": func() error { _, err := r.admit(t, tester, r.hackathon, ev, pid); return err },
		"manual": func() error {
			_, err := r.manual(t, tester, r.hackathon, ev, pid)
			return err
		},
	} {
		refused(t, what, call(), connect.CodePermissionDenied, "Bug testers have read-only access. Ask an admin to make this change.")
	}
	if n := r.count(t, `SELECT count(*) FROM hackathon_event_attendee`); n != 0 {
		t.Errorf("%d attendance rows", n)
	}
}

func TestAVolunteerCannotScanTheirOwnPass(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	ev := r.live(t, r.hackathon, "Lunch", 5)
	volunteer := r.checkedInVolunteer(t, r.hackathon)
	own := one[string](t, r, `INSERT INTO hackathon_participant (hackathon_id, user_id, registration_status) VALUES ($1, $2, 'checked_in') RETURNING id`, r.hackathon, volunteer)

	for what, call := range map[string]func() error{
		"scan":   func() error { _, err := r.scan(t, volunteer, r.hackathon, ev, own); return err },
		"manual": func() error { _, err := r.manual(t, volunteer, r.hackathon, ev, own); return err },
	} {
		refused(t, what, call(), connect.CodePermissionDenied, checkin.SelfCheckIn)
	}

	// Full staff are who check-in is for.
	admin := r.staff(t, "admin")
	adminOwn := one[string](t, r, `INSERT INTO hackathon_participant (hackathon_id, user_id, registration_status) VALUES ($1, $2, 'checked_in') RETURNING id`, r.hackathon, admin)
	if res, err := r.scan(t, admin, r.hackathon, ev, adminOwn); err != nil || !res.Success {
		t.Errorf("admin scanning their own pass: %v, %v", res, err)
	}
}

func TestAVolunteerIsHeldOutOfEveryHackathonToolUntilCheckedIn(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	volunteer := r.staff(t, "volunteer")
	app := r.application(t, r.hackathon, volunteer, "approved")
	pid, _ := r.participant(t, r.hackathon, "approved", "Ada", "Lovelace")
	ev := r.live(t, r.hackathon, "Lunch", 5)
	judge, _ := r.judge(t, r.hackathon, "judge", "Ada Judge", "Ada Judge", true)
	c := r.as(volunteer)
	h := r.hackathon

	refusedCalls := map[string]func() error{
		"scan":   func() error { _, err := r.scan(t, volunteer, h, ev, pid); return err },
		"admit":  func() error { _, err := r.admit(t, volunteer, h, ev, pid); return err },
		"manual": func() error { _, err := r.manual(t, volunteer, h, ev, pid); return err },
		"remove": func() error {
			_, err := c.RemoveEventAttendance(t.Context(), connect.NewRequest(&queryv1.HackathonCheckInServiceRemoveEventAttendanceRequest{HackathonId: h, EventId: ev, ParticipantId: pid}))
			return err
		},
		"search": func() error {
			_, err := c.SearchEventCheckIn(t.Context(), connect.NewRequest(&queryv1.HackathonCheckInServiceSearchEventCheckInRequest{HackathonId: h, EventId: ev, Query: "ada"}))
			return err
		},
		"attendees": func() error {
			_, err := c.GetEventAttendees(t.Context(), connect.NewRequest(&queryv1.HackathonCheckInServiceGetEventAttendeesRequest{HackathonId: h, EventId: ev}))
			return err
		},
		"code": func() error {
			_, err := c.GetEventCheckInCode(t.Context(), connect.NewRequest(&queryv1.HackathonCheckInServiceGetEventCheckInCodeRequest{HackathonId: h, EventId: ev}))
			return err
		},
		"judge": func() error {
			_, err := c.ScanJudgePass(t.Context(), connect.NewRequest(&queryv1.HackathonCheckInServiceScanJudgePassRequest{HackathonId: h, JudgeId: judge}))
			return err
		},
		"staff": func() error {
			_, err := c.SearchStaffCheckIn(t.Context(), connect.NewRequest(&queryv1.HackathonCheckInServiceSearchStaffCheckInRequest{HackathonId: h, Query: "ada"}))
			return err
		},
	}
	for what, call := range refusedCalls {
		refused(t, what, call(), connect.CodePermissionDenied, checkin.VolunteerNotCheckedIn)
	}
	if n := r.count(t, `SELECT count(*) FROM hackathon_event_attendee`); n != 0 {
		t.Errorf("%d attendance rows", n)
	}

	// Checked in at the desk, the tools open; the undo shuts them again.
	r.seen(t, app, volunteer)
	if res, err := r.scan(t, volunteer, h, ev, pid); err != nil || !res.CheckedIn {
		t.Fatalf("checked-in volunteer: %v, %v", res, err)
	}
	other := r.live(t, h, "Other", 0)
	r.exec(t, `UPDATE hackathon_volunteer_application SET checked_in_at = NULL, checked_in_by_id = NULL WHERE id = $1`, app)
	_, err := c.GetEventAttendees(t.Context(), connect.NewRequest(&queryv1.HackathonCheckInServiceGetEventAttendeesRequest{HackathonId: h, EventId: other}))
	refused(t, "after the undo", err, connect.CodePermissionDenied, checkin.VolunteerNotCheckedIn)
}

func TestAVolunteerIsHeldOutOfAHackathonTheyWereNotCheckedInAt(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	ev := r.live(t, r.other, "Lunch", 0)
	for what, volunteer := range map[string]string{
		"checked in elsewhere": r.checkedInVolunteer(t, r.hackathon),
		"no application":       r.staff(t, "volunteer"),
	} {
		_, err := r.as(volunteer).GetEventAttendees(t.Context(), connect.NewRequest(&queryv1.HackathonCheckInServiceGetEventAttendeesRequest{HackathonId: r.other, EventId: ev}))
		refused(t, what, err, connect.CodePermissionDenied, checkin.VolunteerNotApproved)
	}
	pending := r.staff(t, "volunteer")
	r.application(t, r.other, pending, "pending")
	_, err := r.as(pending).GetEventAttendees(t.Context(), connect.NewRequest(&queryv1.HackathonCheckInServiceGetEventAttendeesRequest{HackathonId: r.other, EventId: ev}))
	refused(t, "pending", err, connect.CodePermissionDenied, checkin.VolunteerNotApproved)

	declined := r.checkedInVolunteer(t, r.other)
	r.exec(t, `UPDATE hackathon_volunteer_application SET status = 'declined' WHERE user_id = $1`, declined)
	_, err = r.as(declined).GetEventAttendees(t.Context(), connect.NewRequest(&queryv1.HackathonCheckInServiceGetEventAttendeesRequest{HackathonId: r.other, EventId: ev}))
	refused(t, "declined", err, connect.CodePermissionDenied, checkin.VolunteerNotApproved)
}

func TestStaffAreNeverHeldToTheVolunteerCheckIn(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	ev := r.live(t, r.hackathon, "Lunch", 0)
	for _, role := range []string{"admin", "moderator"} {
		id := r.staff(t, role)
		res, err := r.as(id).GetEventAttendees(t.Context(), connect.NewRequest(&queryv1.HackathonCheckInServiceGetEventAttendeesRequest{HackathonId: r.hackathon, EventId: ev}))
		if err != nil || res.Msg.Matching != 0 {
			t.Errorf("%s: %v, %v", role, res, err)
		}
	}
}

func TestAdmitChecksAnApprovedHackerInAsAManualCheckInAndAuditsIt(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin := r.staff(t, "admin")
	pid, _ := r.participant(t, r.hackathon, "approved", "Ada", "Lovelace")
	bystander, _ := r.participant(t, r.hackathon, "approved", "Grace", "Hopper")
	ev := r.live(t, r.hackathon, "Lunch", 5)
	// Accepted before flowers were automatic: no flower yet.
	if one[*string](t, r, `SELECT food_group FROM hackathon_participant WHERE id = $1`, pid) != nil {
		t.Fatal("the fixture already has a flower")
	}

	res, err := r.admit(t, admin, r.hackathon, ev, pid)
	if err != nil || !res.CheckedIn || res.Name != "User AdaLovelace" || res.EventName != "Lunch" || res.PointsAwarded != 5 || !res.Success {
		t.Fatalf("admit = %v, %v", res, err)
	}
	if method := one[string](t, r, `SELECT method FROM hackathon_event_attendee WHERE participant_id = $1`, pid); method != "manual" {
		t.Errorf("method = %q", method)
	}
	if by := one[string](t, r, `SELECT checked_in_by_id FROM hackathon_event_attendee WHERE participant_id = $1`, pid); by != admin {
		t.Errorf("checked in by %q", by)
	}
	if st := r.status(t, pid); st != "checked_in" {
		t.Errorf("status = %q", st)
	}
	// A first check-in gives a flower to anyone who still has none.
	for _, id := range []string{pid, bystander} {
		if one[*string](t, r, `SELECT food_group FROM hackathon_participant WHERE id = $1`, id) == nil {
			t.Errorf("%s has no flower", id)
		}
	}
	// A trail of who admitted whom.
	trail := r.audit(t, "hackathon.admit", pid)
	if len(trail) != 1 || trail[0].UserID == nil || *trail[0].UserID != admin || trail[0].Metadata["checkedIn"] != true || trail[0].Metadata["eventId"] != ev {
		t.Errorf("audit = %v", trail)
	}
}

func TestAdmitRefusals(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin := r.staff(t, "admin")
	ev := r.live(t, r.hackathon, "Lunch", 0)

	pending, _ := r.participant(t, r.hackathon, "pending", "Pat", "Pending")
	_, err := r.admit(t, admin, r.hackathon, ev, pending)
	refused(t, "pending", err, connect.CodePermissionDenied, "User PatPending is not accepted for this hackathon (status: pending).")

	over := r.event(t, r.hackathon, "Brunch", "meal", time.Now().Add(-3*hour), hour, 0)
	ok, _ := r.participant(t, r.hackathon, "approved", "Ada", "Lovelace")
	_, err = r.admit(t, admin, r.hackathon, over, ok)
	refused(t, "ended", err, connect.CodePermissionDenied, "Brunch has already ended.")

	if _, err := r.admit(t, admin, r.hackathon, ev, ok); err != nil {
		t.Fatal(err)
	}
	_, err = r.admit(t, admin, r.hackathon, ev, ok)
	refused(t, "twice", err, connect.CodeAlreadyExists, "User AdaLovelace is already checked into Lunch.")
	if got := r.audit(t, "hackathon.admit", ok); len(got) != 1 {
		t.Errorf("%d audit rows for two admits", len(got))
	}
}

func TestAdmitIsOpenToACheckedInVolunteer(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	volunteer := r.checkedInVolunteer(t, r.hackathon)
	pid, _ := r.participant(t, r.hackathon, "approved", "Ada", "Lovelace")
	ev := r.live(t, r.hackathon, "Lunch", 0)
	if res, err := r.admit(t, volunteer, r.hackathon, ev, pid); err != nil || !res.CheckedIn {
		t.Errorf("admit = %v, %v", res, err)
	}
}

func TestManualCheckInNeverAdmitsAnyoneToTheHackathon(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin := r.staff(t, "admin")
	ev := r.live(t, r.hackathon, "Workshop", 15)
	r.cache.Set("hackathon:"+r.hackathon+":events", "stale", time.Hour)

	approved, _ := r.participant(t, r.hackathon, "approved", "Ada", "Lovelace")
	_, err := r.manual(t, admin, r.hackathon, ev, approved)
	refused(t, "not at the desk", err, connect.CodePermissionDenied, "Ada Lovelace has not checked in at the registration desk yet. Send them there first.")

	arrived, _ := r.participant(t, r.hackathon, "checked_in", "Grace", "Hopper")
	res, err := r.manual(t, admin, r.hackathon, ev, arrived)
	if err != nil || res.Name != "Grace Hopper" || res.EventName != "Workshop" || res.PointsAwarded != 15 {
		t.Fatalf("manual = %v, %v", res, err)
	}
	if method := one[string](t, r, `SELECT method FROM hackathon_event_attendee WHERE participant_id = $1`, arrived); method != "manual" {
		t.Errorf("method = %q", method)
	}
	if r.cached("hackathon:" + r.hackathon + ":events") {
		t.Error("the event list was left in the cache")
	}
}

func TestManualCheckInRefusals(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin := r.staff(t, "admin")
	pid, _ := r.participant(t, r.hackathon, "checked_in", "Ada", "Lovelace")
	ev := r.live(t, r.hackathon, "Workshop", 0)

	_, err := r.manual(t, admin, r.hackathon, ev, "00000000-0000-4000-8000-000000000001")
	refused(t, "unknown person", err, connect.CodeNotFound, "That person is not registered for this hackathon.")
	_, err = r.manual(t, admin, r.other, ev, pid)
	refused(t, "person of another edition", err, connect.CodeNotFound, "That person is not registered for this hackathon.")
	_, err = r.manual(t, admin, r.hackathon, "00000000-0000-4000-8000-000000000001", pid)
	refused(t, "unknown event", err, connect.CodeNotFound, "Event not found.")

	over := r.event(t, r.hackathon, "Brunch", "meal", time.Now().Add(-3*hour), hour, 0)
	_, err = r.manual(t, admin, r.hackathon, over, pid)
	refused(t, "ended", err, connect.CodePermissionDenied, "Brunch has already ended. Credit somebody who was there with a points adjustment.")

	if _, err := r.manual(t, admin, r.hackathon, ev, pid); err != nil {
		t.Fatal(err)
	}
	_, err = r.manual(t, admin, r.hackathon, ev, pid)
	refused(t, "twice", err, connect.CodeAlreadyExists, "Ada Lovelace is already checked into Workshop.")
}

func TestManualCheckInRefusesAnOverlapAndFlagsIt(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin := r.staff(t, "admin")
	pid, _ := r.participant(t, r.hackathon, "checked_in", "Ada", "Lovelace")
	bny := r.event(t, r.hackathon, "BNY Workshop", "workshop", time.Now().Add(-30*minute), hour, 10)
	r.attended(t, bny, pid, time.Now().Add(-45*minute))
	fireside := r.event(t, r.hackathon, "Full Sail Fireside", "sponsor_session", time.Now().Add(-hour), 2*hour, 10)

	_, err := r.manual(t, admin, r.hackathon, fireside, pid)
	refused(t, "overlap", err, connect.CodePermissionDenied,
		"Ada Lovelace is already checked into BNY Workshop, which runs at the same time as Full Sail Fireside. If that was a mistake, remove them from BNY Workshop first.")
	var method string
	var by *string
	if err := r.pool.QueryRow(t.Context(), `SELECT method, attempted_by_id FROM hackathon_check_in_flag WHERE participant_id = $1`, pid).Scan(&method, &by); err != nil {
		t.Fatal(err)
	}
	if method != "manual" || by == nil || *by != admin {
		t.Errorf("flag = %s %v", method, by)
	}

	// A check-in that goes through leaves no flag.
	clear, _ := r.participant(t, r.hackathon, "checked_in", "Grace", "Hopper")
	if _, err := r.manual(t, admin, r.hackathon, fireside, clear); err != nil {
		t.Fatal(err)
	}
	if n := r.flags(t); n != 1 {
		t.Errorf("%d flags", n)
	}
}

func TestRemoveEventAttendanceTakesTheScanAndItsPointsBack(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin := r.staff(t, "admin")
	pid, _ := r.participant(t, r.hackathon, "approved", "Ada", "Lovelace")
	ev := r.live(t, r.hackathon, "Lunch", 25)
	if _, err := r.scan(t, admin, r.hackathon, ev, pid); err != nil {
		t.Fatal(err)
	}
	r.cache.Set("hackathon:"+r.hackathon+":events", "stale", time.Hour)

	remove := func(h, e, p string) error {
		_, err := r.as(admin).RemoveEventAttendance(t.Context(), connect.NewRequest(&queryv1.HackathonCheckInServiceRemoveEventAttendanceRequest{HackathonId: h, EventId: e, ParticipantId: p}))
		return err
	}
	refused(t, "other edition", remove(r.other, ev, pid), connect.CodeNotFound, "Event not found.")
	if err := remove(r.hackathon, ev, pid); err != nil {
		t.Fatal(err)
	}
	if r.attendance(t, ev, pid) != 0 {
		t.Error("the scan is still there")
	}
	refused(t, "again", remove(r.hackathon, ev, pid), connect.CodeNotFound, "That participant is not checked into this event.")
	if r.cached("hackathon:" + r.hackathon + ":events") {
		t.Error("the event list was left in the cache")
	}
	trail := r.audit(t, "hackathon.removeEventAttendance", pid)
	if len(trail) != 1 || trail[0].Severity != "warn" || trail[0].Metadata["pointsRemoved"] != float64(25) || trail[0].Metadata["eventId"] != ev {
		t.Errorf("audit = %v", trail)
	}
	// They can be scanned in again.
	if _, err := r.scan(t, admin, r.hackathon, ev, pid); err != nil {
		t.Errorf("rescan: %v", err)
	}
}

func TestGetEventAttendeesListsNewestFirstWithTheTotal(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin := r.staff(t, "admin")
	ev := r.live(t, r.hackathon, "Keynote", 5)
	var ids []string
	for i, name := range []string{"Ada", "Grace", "Edsger"} {
		pid, _ := r.participant(t, r.hackathon, "approved", name, "Person")
		r.attended(t, ev, pid, time.Now().Add(-time.Duration(3-i)*minute))
		ids = append(ids, pid)
	}
	// Another event's scans are not in the count.
	r.attended(t, r.live(t, r.hackathon, "Other", 0), ids[0], time.Now())

	list := func(limit, offset *int32) *queryv1.HackathonCheckInServiceGetEventAttendeesResponse {
		res, err := r.as(admin).GetEventAttendees(t.Context(), connect.NewRequest(&queryv1.HackathonCheckInServiceGetEventAttendeesRequest{HackathonId: r.hackathon, EventId: ev, Limit: limit, Offset: offset}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg
	}
	all := list(nil, nil)
	if all.Matching != 3 || len(all.Attendees) != 3 {
		t.Fatalf("matching %d, %d rows", all.Matching, len(all.Attendees))
	}
	if got := all.Attendees[0]; got.ParticipantId != ids[2] || got.Participant.FirstName == nil || *got.Participant.FirstName != "Edsger" || got.Participant.User.GetName() != "User EdsgerPerson" || got.Method == nil || *got.Method != "scan" {
		t.Errorf("newest = %v", got)
	}
	page := list(ptr(int32(1)), ptr(int32(1)))
	if page.Matching != 3 || len(page.Attendees) != 1 || page.Attendees[0].ParticipantId != ids[1] {
		t.Errorf("page = %v", page)
	}

	_, err := r.as(admin).GetEventAttendees(t.Context(), connect.NewRequest(&queryv1.HackathonCheckInServiceGetEventAttendeesRequest{HackathonId: r.other, EventId: ev}))
	refused(t, "other edition", err, connect.CodeNotFound, "Event not found.")
	_, err = r.as(admin).GetEventAttendees(t.Context(), connect.NewRequest(&queryv1.HackathonCheckInServiceGetEventAttendeesRequest{HackathonId: r.hackathon, EventId: ev, Limit: ptr(int32(201))}))
	refusedCode(t, "limit over 200", err, connect.CodeInvalidArgument)
}

func TestSearchEventCheckInSaysWhoIsAlreadyIn(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin := r.staff(t, "admin")
	ev := r.live(t, r.hackathon, "Keynote", 5)
	in, _ := r.participant(t, r.hackathon, "approved", "Ada", "Lovelace")
	out, _ := r.participant(t, r.hackathon, "checked_in", "Adam", "Smith")
	r.participant(t, r.hackathon, "pending", "Adrian", "Pending")
	r.participant(t, r.other, "approved", "Adele", "Elsewhere")
	r.attended(t, ev, in, time.Now())

	search := func(q string) ([]*queryv1.HackathonCheckInServiceEventMatch, error) {
		res, err := r.as(admin).SearchEventCheckIn(t.Context(), connect.NewRequest(&queryv1.HackathonCheckInServiceSearchEventCheckInRequest{HackathonId: r.hackathon, EventId: ev, Query: q}))
		if err != nil {
			return nil, err
		}
		return res.Msg.Items, nil
	}
	got, err := search("  ad  ")
	if err != nil || len(got) != 2 {
		t.Fatalf("search = %v, %v", got, err)
	}
	// Ordered by first name: Adam, then Ada? first_name ASC puts Ada before Adam.
	if got[0].Id != in || !got[0].CheckedIntoEvent || got[0].Name != "Ada Lovelace" || got[1].Id != out || got[1].CheckedIntoEvent || got[1].RegistrationStatus != "checked_in" {
		t.Errorf("matches = %v", got)
	}
	if none, err := search("zzz"); err != nil || len(none) != 0 {
		t.Errorf("no match = %v, %v", none, err)
	}
	if _, err := search("   "); len(violations(err)) == 0 {
		t.Errorf("a blank query was accepted: %v", err)
	}
	_, err = r.as(admin).SearchEventCheckIn(t.Context(), connect.NewRequest(&queryv1.HackathonCheckInServiceSearchEventCheckInRequest{HackathonId: r.other, EventId: ev, Query: "ad"}))
	refused(t, "other edition", err, connect.CodeNotFound, "Event not found.")
}

// hooked runs hook ahead of every statement a transaction executes, as if another
// request had got in between a read and a write.
type hooked struct {
	*pgxpool.Pool
	hook func(ctx context.Context, tx pgx.Tx, sql string)
}

func (h hooked) Begin(ctx context.Context) (pgx.Tx, error) {
	tx, err := h.Pool.Begin(ctx)
	return hookedTx{Tx: tx, hook: h.hook}, err
}

type hookedTx struct {
	pgx.Tx
	hook func(ctx context.Context, tx pgx.Tx, sql string)
}

func (h hookedTx) Begin(ctx context.Context) (pgx.Tx, error) {
	tx, err := h.Tx.Begin(ctx)
	return hookedTx{Tx: tx, hook: h.hook}, err
}

func (h hookedTx) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	h.hook(ctx, h.Tx, sql)
	return h.Tx.Exec(ctx, sql, args...)
}

func (h hookedTx) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	h.hook(ctx, h.Tx, sql)
	return h.Tx.QueryRow(ctx, sql, args...)
}
