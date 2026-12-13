// ports: packages/api/src/.internal-tests/staff-check-in.db.test.ts (the judge and volunteer service cases)
// ports: packages/api/src/.internal-tests/volunteer.db.test.ts (check-in and the scanner gate)
package checkin_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/DataScience-GT/query/apps/api/internal/audit"
	"github.com/DataScience-GT/query/apps/api/internal/checkin"
	"github.com/DataScience-GT/query/apps/api/internal/discord"
	"github.com/DataScience-GT/query/apps/api/internal/points"
)

func isoOf(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }

func TestCheckInJudge(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	t.Run("is checked in by a pass scan, which stamps who and when", func(t *testing.T) {
		k := newKit(t)
		judge, _ := k.judge(k.hackathon, "j", "Ada Judge", "", true)
		admin := k.holder("admin", "admin")
		name, err := k.desk.CheckInJudge(ctx, k.hackathon, judge, scan(admin), points.MethodScan)
		if err != nil || name != "Ada Judge" {
			t.Fatalf("got %q, %v", name, err)
		}
		if s := k.judgeStamp(judge); s.At == nil || s.By == nil || *s.By != admin || time.Since(*s.At) > time.Minute {
			t.Errorf("stamp %+v", s)
		}
		got := k.audit("judge.checkIn", judge)
		if len(got) != 1 || *got[0].UserID != admin || got[0].Metadata["method"] != "scan" || got[0].Metadata["hackathonId"] != k.hackathon || len(got[0].Metadata) != 2 {
			t.Errorf("audit %+v", got)
		}
	})

	t.Run("refuses a second scan of the same pass and keeps the first time", func(t *testing.T) {
		k := newKit(t)
		judge, _ := k.judge(k.hackathon, "j", "Ada Judge", "", true)
		admin, moderator := k.holder("admin", "admin"), k.holder("moderator", "moderator")
		if _, err := k.desk.CheckInJudge(ctx, k.hackathon, judge, scan(admin), points.MethodScan); err != nil {
			t.Fatal(err)
		}
		first := k.judgeStamp(judge)
		_, err := k.desk.CheckInJudge(ctx, k.hackathon, judge, scan(moderator), points.MethodScan)
		refused(t, err, connect.CodeAlreadyExists, "Ada Judge is already checked in.")
		if s := k.judgeStamp(judge); !s.At.Equal(*first.At) || *s.By != admin {
			t.Errorf("stamp changed to %+v", s)
		}
	})

	t.Run("is undone with the log keeping whose check-in it was, and checked in again by hand", func(t *testing.T) {
		k := newKit(t)
		judge, _ := k.judge(k.hackathon, "j", "Ada Judge", "", true)
		admin := k.holder("admin", "admin")
		if _, err := k.desk.CheckInJudge(ctx, k.hackathon, judge, scan(admin), points.MethodScan); err != nil {
			t.Fatal(err)
		}
		before := k.judgeStamp(judge)

		if name, err := k.desk.UndoJudgeCheckIn(ctx, k.hackathon, judge, scan(admin)); err != nil || name != "Ada Judge" {
			t.Fatalf("got %q, %v", name, err)
		}
		if s := k.judgeStamp(judge); s.At != nil || s.By != nil {
			t.Errorf("stamp %+v", s)
		}
		undone := k.audit("judge.undoCheckIn", judge)
		if len(undone) != 1 || *undone[0].UserID != admin ||
			undone[0].Metadata["previousCheckedInById"] != admin || undone[0].Metadata["previousCheckedInAt"] != isoOf(*before.At) || undone[0].Metadata["hackathonId"] != k.hackathon || len(undone[0].Metadata) != 3 {
			t.Errorf("undo audit %+v", undone)
		}

		// By hand, with a trail of who vouched: the scan and this, told apart by method.
		if _, err := k.desk.CheckInJudge(ctx, k.hackathon, judge, scan(admin), points.MethodManual); err != nil {
			t.Fatal(err)
		}
		var methods []string
		for _, l := range k.audit("judge.checkIn", judge) {
			methods = append(methods, l.Metadata["method"].(string))
		}
		if len(methods) != 2 || methods[0] != "scan" || methods[1] != "manual" {
			t.Errorf("methods %v", methods)
		}
		_, err := k.desk.CheckInJudge(ctx, k.hackathon, judge, scan(admin), points.MethodManual)
		refused(t, err, connect.CodeAlreadyExists, "Ada Judge is already checked in.")
	})

	t.Run("cannot undo a check-in that was never made", func(t *testing.T) {
		k := newKit(t)
		judge, _ := k.judge(k.hackathon, "j", "Sam Suspended", "", false)
		_, err := k.desk.UndoJudgeCheckIn(ctx, k.hackathon, judge, scan(k.holder("admin", "admin")))
		refused(t, err, connect.CodeAlreadyExists, "Sam Suspended is not checked in.")
		if n := k.count(`SELECT count(*) FROM audit_logs WHERE action = 'judge.undoCheckIn'`); n != 0 {
			t.Errorf("%d audit rows", n)
		}
	})

	t.Run("is not checked in for another edition's pass", func(t *testing.T) {
		k := newKit(t)
		judge, _ := k.judge(k.hackathon, "j", "Ada Judge", "", true)
		admin := scan(k.holder("admin", "admin"))
		_, err := k.desk.CheckInJudge(ctx, k.other, judge, admin, points.MethodScan)
		refused(t, err, connect.CodeNotFound, "Judge not found for this hackathon.")
		_, err = k.desk.UndoJudgeCheckIn(ctx, k.other, judge, admin)
		refused(t, err, connect.CodeNotFound, "Judge not found for this hackathon.")
	})

	t.Run("cannot check in a judge an organizer has not approved", func(t *testing.T) {
		k := newKit(t)
		judge, _ := k.judge(k.hackathon, "j", "Sam Suspended", "", false)
		_, err := k.desk.CheckInJudge(ctx, k.hackathon, judge, scan(k.holder("admin", "admin")), points.MethodScan)
		refused(t, err, connect.CodePermissionDenied, "Sam Suspended is not an approved judge for this hackathon.")
		if s := k.judgeStamp(judge); s.At != nil {
			t.Errorf("stamp %+v", s)
		}
	})

	t.Run("never puts a judge's email on the strip", func(t *testing.T) {
		k := newKit(t)
		admin := scan(k.holder("admin", "admin"))
		nameless, _ := k.judge(k.hackathon, "nameless", "", "", true)
		if name, err := k.desk.CheckInJudge(ctx, k.hackathon, nameless, admin, points.MethodScan); err != nil || name != "This judge" {
			t.Fatalf("got %q, %v", name, err)
		}
		_, err := k.desk.CheckInJudge(ctx, k.hackathon, nameless, admin, points.MethodScan)
		refused(t, err, connect.CodeAlreadyExists, "This judge is already checked in.")

		// The account's name stands in when the roster has none.
		byAccount, _ := k.judge(k.hackathon, "account", "", "Account Name", true)
		if name, err := k.desk.CheckInJudge(ctx, k.hackathon, byAccount, admin, points.MethodScan); err != nil || name != "Account Name" {
			t.Errorf("got %q, %v", name, err)
		}
	})

	t.Run("cannot be done by a volunteer for their own judge row, but another volunteer can", func(t *testing.T) {
		k := newKit(t)
		crew := k.holder("crew", "volunteer")
		own := queryOne[string](k, `INSERT INTO judge (user_id, hackathon_id, name, is_active) VALUES ($1, $2, 'Crew Judge', true) RETURNING id`, crew, k.hackathon)
		for _, method := range []string{points.MethodScan, points.MethodManual} {
			_, err := k.desk.CheckInJudge(ctx, k.hackathon, own, checkin.Actor{ID: crew, Role: "volunteer"}, method)
			refused(t, err, connect.CodePermissionDenied, "You can't check yourself in. Ask another staff member.")
		}
		if s := k.judgeStamp(own); s.At != nil {
			t.Errorf("stamp %+v", s)
		}
		if got := k.audit("judge.checkIn", own); len(got) != 0 {
			t.Errorf("audit %+v", got)
		}

		other := k.holder("other", "volunteer")
		if name, err := k.desk.CheckInJudge(ctx, k.hackathon, own, checkin.Actor{ID: other, Role: "volunteer"}, points.MethodScan); err != nil || name != "Crew Judge" {
			t.Errorf("got %q, %v", name, err)
		}
	})

	t.Run("is not held to the self check-in rule when an admin", func(t *testing.T) {
		k := newKit(t)
		admin := k.holder("admin", "admin")
		own := queryOne[string](k, `INSERT INTO judge (user_id, hackathon_id, name, is_active) VALUES ($1, $2, 'Admin Judge', true) RETURNING id`, admin, k.hackathon)
		if name, err := k.desk.CheckInJudge(ctx, k.hackathon, own, scan(admin), points.MethodScan); err != nil || name != "Admin Judge" {
			t.Errorf("got %q, %v", name, err)
		}
	})

	t.Run("lets one of several double taps through and answers the rest as already checked in", func(t *testing.T) {
		k := newKit(t)
		judge, _ := k.judge(k.hackathon, "j", "Ada Judge", "", true)
		admin := scan(k.holder("admin", "admin"))
		errs := results(8, func(int) error {
			_, err := k.desk.CheckInJudge(ctx, k.hackathon, judge, admin, points.MethodScan)
			return err
		})
		wins := 0
		for _, err := range errs {
			if err == nil {
				wins++
			} else if code(err) != connect.CodeAlreadyExists || message(err) != "Ada Judge is already checked in." {
				t.Errorf("loser got %v", err)
			}
		}
		if wins != 1 {
			t.Errorf("%d winners", wins)
		}
		if got := k.audit("judge.checkIn", judge); len(got) != 1 {
			t.Errorf("%d audit rows", len(got))
		}
	})

	t.Run("says why a stamp missed when the judge was taken off the roster between the read and the write", func(t *testing.T) {
		k := newKit(t)
		judge, _ := k.judge(k.hackathon, "j", "Ada Judge", "", true)
		db := &beforeQuery{Conn: k.pool, hooks: map[int]func(){2: func() { k.exec(`UPDATE judge SET is_active = false WHERE id = $1`, judge) }}}
		desk := checkin.New(db, audit.New(k.pool), discord.New(k.pool, discord.Options{}))
		_, err := desk.CheckInJudge(ctx, k.hackathon, judge, scan(k.holder("admin", "admin")), points.MethodScan)
		refused(t, err, connect.CodePermissionDenied, "Ada Judge is not an approved judge for this hackathon.")
	})

	t.Run("asks for another try when the stamp missed and nothing explains it", func(t *testing.T) {
		k := newKit(t)
		judge, _ := k.judge(k.hackathon, "j", "Ada Judge", "", true)
		db := &beforeQuery{Conn: k.pool, hooks: map[int]func(){
			2: func() { k.exec(`UPDATE judge SET checked_in_at = now() WHERE id = $1`, judge) },
			3: func() { k.exec(`UPDATE judge SET checked_in_at = NULL WHERE id = $1`, judge) },
		}}
		desk := checkin.New(db, audit.New(k.pool), discord.New(k.pool, discord.Options{}))
		_, err := desk.CheckInJudge(ctx, k.hackathon, judge, scan(k.holder("admin", "admin")), points.MethodScan)
		refused(t, err, connect.CodeAlreadyExists, "Ada Judge could not be checked in just now. Try again.")
	})
}

func TestUndoJudgeCheckInClosesSeats(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	admin := scan(k.holder("admin", "admin"))
	judge, userID := k.judge(k.hackathon, "j", "Ada Judge", "", true)
	elsewhere, elsewhereUser := k.judge(k.other, "e", "Eve Elsewhere", "", true)
	guest := queryOne[string](k, `INSERT INTO judging_judge (hackathon_id, kind, user_id, display_name) VALUES ($1, 'guest', $2, 'Guest') RETURNING id`, k.hackathon, userID)
	member := queryOne[string](k, `INSERT INTO judging_judge (hackathon_id, kind, user_id, display_name) VALUES ($1, 'member', $2, 'Ada Judge') RETURNING id`, k.hackathon, userID)
	memberElsewhere := queryOne[string](k, `INSERT INTO judging_judge (hackathon_id, kind, user_id, display_name) VALUES ($1, 'member', $2, 'Eve') RETURNING id`, k.other, elsewhereUser)
	seat := func(hackathon, judgeID string) string {
		challenge := queryOne[string](k, `INSERT INTO judging_challenge (hackathon_id, label) VALUES ($1, $2) RETURNING id`, hackathon, fmt.Sprintf("Challenge %d", counter.Add(1)))
		room := queryOne[string](k, `INSERT INTO judging_room (hackathon_id, challenge_id, name) VALUES ($1, $2, 'Room') RETURNING id`, hackathon, challenge)
		return queryOne[string](k, `INSERT INTO judging_presence (judge_id, room_id, hackathon_id) VALUES ($1, $2, $3) RETURNING id`, judgeID, room, hackathon)
	}
	memberSeat, guestSeat, otherSeat := seat(k.hackathon, member), seat(k.hackathon, guest), seat(k.other, memberElsewhere)
	open := func(id string) bool {
		return queryOne[*time.Time](k, `SELECT left_at FROM judging_presence WHERE id = $1`, id) == nil
	}
	for _, j := range []string{judge, elsewhere} {
		if _, err := k.desk.CheckInJudge(t.Context(), k.hackathonOf(j), j, admin, points.MethodScan); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := k.desk.UndoJudgeCheckIn(t.Context(), k.hackathon, judge, admin); err != nil {
		t.Fatal(err)
	}
	if open(memberSeat) {
		t.Error("the judge's seat is still open")
	}
	if !open(guestSeat) || !open(otherSeat) {
		t.Error("a guest's seat, or a seat at another edition, was closed")
	}
	// The stamp went with it, in the same transaction.
	if s := k.judgeStamp(judge); s.At != nil {
		t.Errorf("stamp %+v", s)
	}
}

func (k *kit) hackathonOf(judgeID string) string {
	return queryOne[string](k, `SELECT hackathon_id FROM judge WHERE id = $1`, judgeID)
}

func TestCheckInVolunteer(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	t.Run("is checked in by a pass scan, once", func(t *testing.T) {
		k := newKit(t)
		app, _ := k.application(k.hackathon, "target", "User target", "approved")
		admin, moderator := k.holder("admin", "admin"), k.holder("moderator", "moderator")
		name, err := k.desk.CheckInVolunteer(ctx, k.hackathon, app, admin, points.MethodScan)
		if err != nil || name != "User target" {
			t.Fatalf("got %q, %v", name, err)
		}
		first := k.applicationStamp(app)
		if first.At == nil || *first.By != admin {
			t.Errorf("stamp %+v", first)
		}
		got := k.audit("volunteer.checkIn", app)
		if len(got) != 1 || *got[0].UserID != admin || got[0].Metadata["method"] != "scan" || got[0].Metadata["hackathonId"] != k.hackathon || len(got[0].Metadata) != 2 {
			t.Errorf("audit %+v", got)
		}

		_, err = k.desk.CheckInVolunteer(ctx, k.hackathon, app, moderator, points.MethodScan)
		refused(t, err, connect.CodeAlreadyExists, "User target is already checked in.")
		if s := k.applicationStamp(app); !s.At.Equal(*first.At) || *s.By != admin {
			t.Errorf("stamp changed to %+v", s)
		}
	})

	t.Run("can only be checked in once an organizer has approved them", func(t *testing.T) {
		k := newKit(t)
		admin := k.holder("admin", "admin")
		for _, status := range []string{"pending", "declined", "withdrawn"} {
			app, _ := k.application(k.hackathon, status, "User "+status, status)
			_, err := k.desk.CheckInVolunteer(ctx, k.hackathon, app, admin, points.MethodScan)
			refused(t, err, connect.CodePermissionDenied, "Only approved volunteers can be checked in (User "+status+"'s application is "+status+").")
			if s := k.applicationStamp(app); s.At != nil {
				t.Errorf("%s: stamp %+v", status, s)
			}
		}
	})

	t.Run("is not found at another edition", func(t *testing.T) {
		k := newKit(t)
		app, _ := k.application(k.hackathon, "t", "User t", "approved")
		admin := k.holder("admin", "admin")
		_, err := k.desk.CheckInVolunteer(ctx, k.other, app, admin, points.MethodScan)
		refused(t, err, connect.CodeNotFound, "Volunteer application not found for this hackathon.")
		_, err = k.desk.UndoVolunteerCheckIn(ctx, k.other, app, admin)
		refused(t, err, connect.CodeNotFound, "Volunteer application not found for this hackathon.")
	})

	t.Run("never puts a volunteer's email on the strip", func(t *testing.T) {
		k := newKit(t)
		admin := k.holder("admin", "admin")
		nameless, _ := k.application(k.hackathon, "nameless", "", "approved")
		if name, err := k.desk.CheckInVolunteer(ctx, k.hackathon, nameless, admin, points.MethodScan); err != nil || name != "This volunteer" {
			t.Fatalf("got %q, %v", name, err)
		}
		_, err := k.desk.CheckInVolunteer(ctx, k.hackathon, nameless, admin, points.MethodScan)
		refused(t, err, connect.CodeAlreadyExists, "This volunteer is already checked in.")
		pending, _ := k.application(k.hackathon, "pending", "", "pending")
		_, err = k.desk.CheckInVolunteer(ctx, k.hackathon, pending, admin, points.MethodScan)
		if err == nil || strings.Contains(message(err), "@") {
			t.Errorf("got %q", message(err))
		}
	})

	t.Run("is undone with the log keeping who vouched, and cannot be undone twice", func(t *testing.T) {
		k := newKit(t)
		admin := k.holder("admin", "admin")
		app, _ := k.application(k.hackathon, "t", "User t", "approved")
		if _, err := k.desk.UndoVolunteerCheckIn(ctx, k.hackathon, app, admin); code(err) != connect.CodeAlreadyExists || message(err) != "User t is not checked in." {
			t.Errorf("undoing nothing: %v", err)
		}
		if _, err := k.desk.CheckInVolunteer(ctx, k.hackathon, app, admin, points.MethodManual); err != nil {
			t.Fatal(err)
		}
		checkedInAt := *k.applicationStamp(app).At
		if name, err := k.desk.UndoVolunteerCheckIn(ctx, k.hackathon, app, admin); err != nil || name != "User t" {
			t.Fatalf("got %q, %v", name, err)
		}
		if s := k.applicationStamp(app); s.At != nil || s.By != nil {
			t.Errorf("stamp %+v", s)
		}
		got := k.audit("volunteer.undoCheckIn", app)
		if len(got) != 1 || got[0].Metadata["previousCheckedInById"] != admin || got[0].Metadata["previousCheckedInAt"] != isoOf(checkedInAt) || got[0].Metadata["hackathonId"] != k.hackathon || len(got[0].Metadata) != 3 {
			t.Errorf("undo audit %+v", got)
		}
		methods := k.audit("volunteer.checkIn", app)
		if len(methods) != 1 || methods[0].Metadata["method"] != "manual" {
			t.Errorf("audit %+v", methods)
		}
	})

	t.Run("lets one of several double taps through", func(t *testing.T) {
		k := newKit(t)
		admin := k.holder("admin", "admin")
		app, _ := k.application(k.hackathon, "t", "User t", "approved")
		errs := results(8, func(int) error {
			_, err := k.desk.CheckInVolunteer(ctx, k.hackathon, app, admin, points.MethodScan)
			return err
		})
		wins := 0
		for _, err := range errs {
			if err == nil {
				wins++
			} else if code(err) != connect.CodeAlreadyExists || message(err) != "User t is already checked in." {
				t.Errorf("loser got %v", err)
			}
		}
		if wins != 1 || len(k.audit("volunteer.checkIn", app)) != 1 {
			t.Errorf("%d winners, %d audit rows", wins, len(k.audit("volunteer.checkIn", app)))
		}
	})

	t.Run("says why a stamp missed when the application was declined between the read and the write", func(t *testing.T) {
		k := newKit(t)
		app, _ := k.application(k.hackathon, "t", "User t", "approved")
		db := &beforeQuery{Conn: k.pool, hooks: map[int]func(){2: func() {
			k.exec(`UPDATE hackathon_volunteer_application SET status = 'declined' WHERE id = $1`, app)
		}}}
		desk := checkin.New(db, audit.New(k.pool), discord.New(k.pool, discord.Options{}))
		_, err := desk.CheckInVolunteer(ctx, k.hackathon, app, k.holder("admin", "admin"), points.MethodScan)
		refused(t, err, connect.CodePermissionDenied, "Only approved volunteers can be checked in (User t's application is declined).")
		if s := k.applicationStamp(app); s.At != nil {
			t.Errorf("stamp %+v", s)
		}
	})
}

func TestVolunteerGate(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	const (
		notCheckedIn = "Check in at the registration desk before you start your shift."
		notApproved  = "You have no approved volunteer application for this hackathon, so you can't staff it yet. Ask an organizer."
	)

	k := newKit(t)
	admin := k.holder("admin", "admin")
	crew := k.holder("crew", "volunteer")
	app := k.applicationOf(k.hackathon, crew, "approved")
	gate := func(userID, hackathon string) error {
		return checkin.AssertVolunteerCheckedIn(ctx, k.pool, "volunteer", userID, hackathon)
	}

	t.Run("holds a volunteer out until checked in, and says which pass opens it", func(t *testing.T) {
		refused(t, gate(crew, k.hackathon), connect.CodePermissionDenied, notCheckedIn)
		shift, err := checkin.VolunteerShift(ctx, k.pool, crew, k.hackathon)
		if err != nil || shift.ApplicationID == nil || *shift.ApplicationID != app || !shift.Approved || shift.CheckedIn {
			t.Errorf("got %+v, %v", shift, err)
		}
	})
	t.Run("is held out of a hackathon they were not checked in at", func(t *testing.T) {
		k.seen(app, admin)
		refused(t, gate(crew, k.other), connect.CodePermissionDenied, notApproved)
	})
	t.Run("is held out with no application, or one still pending", func(t *testing.T) {
		none := k.holder("none", "volunteer")
		pending := k.holder("pending", "volunteer")
		k.applicationOf(k.hackathon, pending, "pending")
		refused(t, gate(none, k.hackathon), connect.CodePermissionDenied, notApproved)
		refused(t, gate(pending, k.hackathon), connect.CodePermissionDenied, notApproved)
		if shift, err := checkin.VolunteerShift(ctx, k.pool, none, k.hackathon); err != nil || shift != (checkin.Shift{}) {
			t.Errorf("got %+v, %v", shift, err)
		}
	})
	t.Run("works the tools once checked in", func(t *testing.T) {
		if err := gate(crew, k.hackathon); err != nil {
			t.Error(err)
		}
		if shift, err := checkin.VolunteerShift(ctx, k.pool, crew, k.hackathon); err != nil || !shift.CheckedIn || !shift.Approved {
			t.Errorf("got %+v, %v", shift, err)
		}
	})
	t.Run("loses the check-in when the application is declined", func(t *testing.T) {
		k.exec(`UPDATE hackathon_volunteer_application SET status = 'declined' WHERE id = $1`, app)
		if err := gate(crew, k.hackathon); code(err) != connect.CodePermissionDenied {
			t.Errorf("got %v", err)
		}
		if shift, _ := checkin.VolunteerShift(ctx, k.pool, crew, k.hackathon); shift.CheckedIn || shift.Approved {
			t.Errorf("got %+v", shift)
		}
	})
	t.Run("never holds other staff out, and reads nothing for them", func(t *testing.T) {
		for _, role := range []string{"super_admin", "admin", "moderator", "bug_tester"} {
			if err := checkin.AssertVolunteerCheckedIn(ctx, nil, role, "someone", k.hackathon); err != nil {
				t.Errorf("%s: %v", role, err)
			}
		}
	})
	t.Run("refuses a call that has no staff caller", func(t *testing.T) {
		refused(t, k.desk.RequireHackathonScanner(ctx, k.hackathon), connect.CodePermissionDenied, "Event staff access required")
	})
}

func TestAssertNotSelfCheckIn(t *testing.T) {
	t.Parallel()
	const message = "You can't check yourself in. Ask another staff member."
	refused(t, checkin.AssertNotSelfCheckIn(checkin.Actor{ID: "u", Role: "volunteer"}, "u"), connect.CodePermissionDenied, message)
	for name, c := range map[string]struct {
		actor   checkin.Actor
		subject string
	}{
		"another volunteer's pass":      {checkin.Actor{ID: "u", Role: "volunteer"}, "v"},
		"an admin, who checks in staff": {checkin.Actor{ID: "u", Role: "admin"}, "u"},
	} {
		if err := checkin.AssertNotSelfCheckIn(c.actor, c.subject); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestCheckInVolunteerByUser(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	const answers = `{"mode":"in_person","affiliation":"","acknowledged":false,"availability":[],"roles":[],"shirtSize":"","dietary":[],"phone":""}`

	t.Run("is checked in by an admin, who makes their application", func(t *testing.T) {
		k := newKit(t)
		admin := k.holder("admin", "admin")
		holder := k.holder("none", "volunteer")
		refused(t, checkin.AssertVolunteerCheckedIn(ctx, k.pool, "volunteer", holder, k.hackathon), connect.CodePermissionDenied,
			"You have no approved volunteer application for this hackathon, so you can't staff it yet. Ask an organizer.")

		name, created, err := k.desk.CheckInVolunteerByUser(ctx, k.hackathon, holder, admin)
		if err != nil || name != "User none" || !created {
			t.Fatalf("got %q, %v, %v", name, created, err)
		}
		var id, status, reviewedBy, checkedInBy, stored string
		var checkedInAt, reviewedAt *time.Time
		if err := k.pool.QueryRow(ctx, `SELECT id, status, reviewed_by_id, checked_in_by_id, checked_in_at, reviewed_at, answers::text FROM hackathon_volunteer_application WHERE user_id = $1 AND hackathon_id = $2`, holder, k.hackathon).
			Scan(&id, &status, &reviewedBy, &checkedInBy, &checkedInAt, &reviewedAt, &stored); err != nil {
			t.Fatal(err)
		}
		if status != "approved" || reviewedBy != admin || checkedInBy != admin || checkedInAt == nil || !checkedInAt.Equal(*reviewedAt) {
			t.Errorf("row: %s %s %s %v %v", status, reviewedBy, checkedInBy, checkedInAt, reviewedAt)
		}
		// Nothing was asked of them, so blanks rather than guesses. jsonb reorders keys.
		if want := queryOne[string](k, `SELECT $1::jsonb::text`, answers); stored != want {
			t.Errorf("answers %s, want %s", stored, want)
		}
		logs := k.audit("volunteer.checkIn", id)
		if len(logs) != 1 || *logs[0].UserID != admin {
			t.Fatalf("audit %+v", logs)
		}
		m := logs[0].Metadata
		if m["hackathonId"] != k.hackathon || m["method"] != "manual" || m["byUser"] != true || m["applicationCreated"] != true || m["previousStatus"] != nil || len(m) != 5 {
			t.Errorf("metadata %+v", m)
		}

		// Through the gate with no reload, and a second try is a repeat.
		if err := checkin.AssertVolunteerCheckedIn(ctx, k.pool, "volunteer", holder, k.hackathon); err != nil {
			t.Error(err)
		}
		_, _, err = k.desk.CheckInVolunteerByUser(ctx, k.hackathon, holder, admin)
		refused(t, err, connect.CodeAlreadyExists, "User none is already checked in.")
	})

	t.Run("has the application they did make approved, whatever state it was in", func(t *testing.T) {
		k := newKit(t)
		admin := k.holder("admin", "admin")
		for _, status := range []string{"pending", "declined", "withdrawn", "approved"} {
			userID := k.holder(status, "volunteer")
			app := k.applicationOf(k.hackathon, userID, status)
			_, created, err := k.desk.CheckInVolunteerByUser(ctx, k.hackathon, userID, admin)
			if err != nil || created {
				t.Fatalf("%s: got %v, %v", status, created, err)
			}
			var after, reviewedBy, by string
			if err := k.pool.QueryRow(ctx, `SELECT status, reviewed_by_id, checked_in_by_id FROM hackathon_volunteer_application WHERE id = $1`, app).Scan(&after, &reviewedBy, &by); err != nil {
				t.Fatal(err)
			}
			if after != "approved" || reviewedBy != admin || by != admin {
				t.Errorf("%s: row %s %s %s", status, after, reviewedBy, by)
			}
			logs := k.audit("volunteer.checkIn", app)
			if len(logs) != 1 || logs[0].Metadata["applicationCreated"] != false || logs[0].Metadata["previousStatus"] != status {
				t.Errorf("%s: audit %+v", status, logs)
			}
		}
	})

	t.Run("is refused for anyone without the role, with a lapsed or switched-off role, and for a banned person", func(t *testing.T) {
		k := newKit(t)
		admin := k.holder("admin", "admin")
		const refusal = "Only people who hold the volunteer role can be checked in without an application."
		plain := k.user("plain")
		_, _, err := k.desk.CheckInVolunteerByUser(ctx, k.hackathon, plain, admin)
		refused(t, err, connect.CodePermissionDenied, refusal)
		_, _, err = k.desk.CheckInVolunteerByUser(ctx, k.hackathon, "no-such-user", admin)
		refused(t, err, connect.CodePermissionDenied, refusal)
		isAdmin := k.holder("isadmin", "admin")
		_, _, err = k.desk.CheckInVolunteerByUser(ctx, k.hackathon, isAdmin, admin)
		refused(t, err, connect.CodePermissionDenied, refusal)
		off := k.holder("off", "volunteer")
		k.exec(`UPDATE admin SET is_active = false WHERE user_id = $1`, off)
		_, _, err = k.desk.CheckInVolunteerByUser(ctx, k.hackathon, off, admin)
		refused(t, err, connect.CodePermissionDenied, refusal)
		lapsed := k.holder("lapsed", "volunteer")
		k.exec(`UPDATE admin SET expires_at = now() - interval '1 minute' WHERE user_id = $1`, lapsed)
		_, _, err = k.desk.CheckInVolunteerByUser(ctx, k.hackathon, lapsed, admin)
		refused(t, err, connect.CodePermissionDenied, refusal)

		banned := k.holder("banned", "volunteer")
		// Bans are stored trimmed and lowercased, and the address is matched the same way.
		k.exec(`INSERT INTO hackathon_ban (email, reason) SELECT lower(email), 'test' FROM "user" WHERE id = $1`, banned)
		k.exec(`UPDATE "user" SET email = '  ' || upper(email) || ' ' WHERE id = $1`, banned)
		_, _, err = k.desk.CheckInVolunteerByUser(ctx, k.hackathon, banned, admin)
		refused(t, err, connect.CodePermissionDenied, "User banned is banned from hackathons and can't be checked in.")

		for _, userID := range []string{plain, isAdmin, off, lapsed, banned} {
			if n := k.count(`SELECT count(*) FROM hackathon_volunteer_application WHERE user_id = $1`, userID); n != 0 {
				t.Errorf("%s was given an application", userID)
			}
		}
	})

	t.Run("owes a linked account a Discord sync", func(t *testing.T) {
		k := newKit(t)
		admin := k.holder("admin", "admin")
		holder := k.holder("linked", "volunteer")
		k.exec(`INSERT INTO discord_link (user_id, discord_user_id, discord_username, roles_sig) VALUES ($1, 'd1', 'ada', 'old')`, holder)
		if _, _, err := k.desk.CheckInVolunteerByUser(ctx, k.hackathon, holder, admin); err != nil {
			t.Fatal(err)
		}
		if sig := queryOne[*string](k, `SELECT roles_sig FROM discord_link WHERE user_id = $1`, holder); sig != nil {
			t.Errorf("roles_sig is %q", *sig)
		}
	})

	t.Run("makes one application when two admins check the same person in at once", func(t *testing.T) {
		k := newKit(t)
		admin := k.holder("admin", "admin")
		holder := k.holder("race", "volunteer")
		errs := results(4, func(int) error {
			_, _, err := k.desk.CheckInVolunteerByUser(ctx, k.hackathon, holder, admin)
			return err
		})
		wins := 0
		for _, err := range errs {
			if err == nil {
				wins++
			}
		}
		if wins < 1 || k.count(`SELECT count(*) FROM hackathon_volunteer_application WHERE user_id = $1`, holder) != 1 {
			t.Errorf("%d winners, %d applications", wins, k.count(`SELECT count(*) FROM hackathon_volunteer_application WHERE user_id = $1`, holder))
		}
		// The losers are told they lost, never that they won: either already in, or
		// the unique index that the insert race ends on.
		for _, err := range errs {
			if err != nil && code(err) != connect.CodeAlreadyExists && !isUnique(err) {
				t.Errorf("loser got %v", err)
			}
		}
	})
}

func isUnique(err error) bool {
	var ce *connect.Error
	return !errors.As(err, &ce) && strings.Contains(err.Error(), "23505")
}

var _ = context.Background
