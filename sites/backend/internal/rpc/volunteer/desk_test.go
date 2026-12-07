// ports: packages/api/src/.internal-tests/staff-check-in.db.test.ts (the volunteer.setCheckedIn, volunteer.checkInByUser, volunteer.decide and volunteer.withdraw cases)
package volunteer_test

import (
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/DataScience-GT/query/sites/backend/internal/checkin"
	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/rpctest"
)

const stamp = "2006-01-02T15:04:05.000Z"

func (r *rig) setCheckedIn(t *testing.T, admin, hackathon, application string, in bool) (*queryv1.VolunteerServiceSetCheckedInResponse, error) {
	t.Helper()
	res, err := r.as(admin).SetCheckedIn(t.Context(), connect.NewRequest(&queryv1.VolunteerServiceSetCheckedInRequest{HackathonId: hackathon, ApplicationId: application, CheckedIn: in}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func (r *rig) checkInByUser(t *testing.T, caller, hackathon, user string) (*queryv1.VolunteerServiceCheckInByUserResponse, error) {
	t.Helper()
	res, err := r.as(caller).CheckInByUser(t.Context(), connect.NewRequest(&queryv1.VolunteerServiceCheckInByUserRequest{HackathonId: hackathon, UserId: user}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

// shift is where the person stands at the desk, as the gate of the hackathon tools reads it.
func (r *rig) shift(t *testing.T, user, hackathon string) checkin.Shift {
	t.Helper()
	s, err := checkin.VolunteerShift(t.Context(), r.pool, user, hackathon)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// approvedApplication is an approved volunteer's application, made straight in the table.
func (r *rig) approvedApplication(t *testing.T, user, hackathon string) string {
	t.Helper()
	var id string
	r.scan(t, `INSERT INTO hackathon_volunteer_application (user_id, hackathon_id, status, mode, answers) VALUES ($1, $2, 'approved', 'in_person', '{"mode":"in_person"}') RETURNING id`, user, hackathon)(&id)
	return id
}

func TestAnApprovedVolunteerIsCheckedInByHandAndTheUndoTakesItBackAndSaysWhoseItWas(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, admin, u := r.edition(t, "desk"), r.user(t, "desk-admin", "admin"), r.user(t, "desk", "volunteer")
	r.exec(t, `UPDATE "user" SET name = 'Vera Volunteer' WHERE id = $1`, u)
	id := r.approvedApplication(t, u, h)
	if s := r.shift(t, u, h); !s.Approved || s.CheckedIn {
		t.Fatalf("before: %+v", s)
	}

	got, err := r.setCheckedIn(t, admin, h, id, true)
	if err != nil || !got.Success || got.Name != "Vera Volunteer" || !got.CheckedIn {
		t.Fatalf("check in: %v, %v", got, err)
	}
	row := r.application(t, u, h)
	if row.checkedInAt == nil || row.checkedInBy == nil || *row.checkedInBy != admin {
		t.Errorf("stamp %+v", row)
	}
	// Through the gate with no reload.
	if s := r.shift(t, u, h); !s.CheckedIn {
		t.Errorf("after: %+v", s)
	}
	if audit := r.audits(t, "volunteer.checkIn", id); len(audit) != 1 || audit[0]["method"] != "manual" || audit[0]["hackathonId"] != h {
		t.Errorf("audit %v", audit)
	}

	got, err = r.setCheckedIn(t, admin, h, id, false)
	if err != nil || got.CheckedIn || got.Name != "Vera Volunteer" {
		t.Fatalf("undo: %v, %v", got, err)
	}
	if s := r.shift(t, u, h); s.CheckedIn {
		t.Errorf("after the undo: %+v", s)
	}
	undone := r.audits(t, "volunteer.undoCheckIn", id)
	if len(undone) != 1 || undone[0]["previousCheckedInById"] != admin || undone[0]["previousCheckedInAt"] != row.checkedInAt.UTC().Format(stamp) {
		t.Errorf("undo audit %v", undone)
	}
	// Undoing what was never done is a repeat.
	if _, err := r.setCheckedIn(t, admin, h, id, false); code(err) != connect.CodeAlreadyExists {
		t.Errorf("second undo: %v", err)
	}
}

func TestAVolunteerCanOnlyBeCheckedInOnceAnOrganizerHasApprovedThem(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, admin, u := r.edition(t, "desk-pending"), r.user(t, "desk-pending-admin", "admin"), r.user(t, "desk-pending")
	id := r.apply(t, u, h, venue())

	_, err := r.setCheckedIn(t, admin, h, id, true)
	rpctest.Refused(t, "check in", err, connect.CodePermissionDenied, "Only approved volunteers can be checked in (This volunteer's application is pending).")
}

func TestOnlyFullStaffCheckAVolunteerInByHand(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u := r.edition(t, "desk-staff"), r.user(t, "desk-staff")
	crew := r.user(t, "desk-staff-crew", "volunteer")
	id := r.approvedApplication(t, u, h)

	for _, who := range []string{crew, r.user(t, "desk-staff-stranger")} {
		if _, err := r.setCheckedIn(t, who, h, id, true); code(err) != connect.CodePermissionDenied {
			t.Errorf("%s: %v", who, err)
		}
		if _, err := r.checkInByUser(t, who, h, crew); code(err) != connect.CodePermissionDenied {
			t.Errorf("%s by user: %v", who, err)
		}
	}
	if row := r.application(t, u, h); row.checkedInAt != nil {
		t.Errorf("checked in by %+v", row)
	}
}

func TestACheckInByUserApprovesAPersonWhoHoldsTheRoleAndMakesTheirApplication(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, admin, holder := r.edition(t, "by-user"), r.user(t, "by-user-admin", "admin"), r.user(t, "by-user", "volunteer")
	r.exec(t, `UPDATE "user" SET name = 'User c2none' WHERE id = $1`, holder)
	if s := r.shift(t, holder, h); s.Approved {
		t.Fatalf("before: %+v", s)
	}

	got, err := r.checkInByUser(t, admin, h, holder)
	if err != nil || !got.Success || got.Name != "User c2none" {
		t.Fatalf("check in: %v, %v", got, err)
	}
	row := r.application(t, holder, h)
	if row.status != "approved" || row.reviewedBy == nil || *row.reviewedBy != admin || row.checkedInBy == nil || *row.checkedInBy != admin || row.checkedInAt == nil {
		t.Errorf("row %+v", row)
	}
	audit := r.audits(t, "volunteer.checkIn", row.id)
	if len(audit) != 1 || audit[0]["method"] != "manual" || audit[0]["byUser"] != true || audit[0]["applicationCreated"] != true || audit[0]["previousStatus"] != nil {
		t.Errorf("audit %v", audit)
	}
	// Through the gate with no reload, and a second try is a repeat.
	if s := r.shift(t, holder, h); !s.CheckedIn {
		t.Errorf("after: %+v", s)
	}
	if _, err := r.checkInByUser(t, admin, h, holder); code(err) != connect.CodeAlreadyExists {
		t.Errorf("second try: %v", err)
	}
}

func TestACheckInByUserApprovesTheApplicationTheyDidMakeWhateverStateItWasIn(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, admin := r.edition(t, "by-user-state"), r.user(t, "by-user-state-admin", "admin")
	for _, status := range []string{"pending", "declined", "withdrawn"} {
		u := r.user(t, "bus-"+status, "volunteer")
		var id string
		r.scan(t, `INSERT INTO hackathon_volunteer_application (user_id, hackathon_id, status, mode, answers) VALUES ($1, $2, $3, 'in_person', '{"mode":"in_person"}') RETURNING id`, u, h, status)(&id)
		if _, err := r.checkInByUser(t, admin, h, u); err != nil {
			t.Fatalf("%s: %v", status, err)
		}
		row := r.application(t, u, h)
		if row.id != id || row.status != "approved" || row.checkedInBy == nil || *row.checkedInBy != admin || row.reviewedBy == nil || *row.reviewedBy != admin {
			t.Errorf("%s: %+v", status, row)
		}
		if audit := r.audits(t, "volunteer.checkIn", id); len(audit) != 1 || audit[0]["applicationCreated"] != false || audit[0]["previousStatus"] != status {
			t.Errorf("%s audit: %v", status, audit)
		}
	}
}

func TestACheckInByUserIsRefusedForAnyoneWithoutTheRoleForABannedPersonAndForAVolunteerCaller(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, admin := r.edition(t, "by-user-refused"), r.user(t, "by-user-refused-admin", "admin")
	plain, banned, target, crew := r.user(t, "c2plain"), r.user(t, "c2banned", "volunteer"), r.user(t, "c2target", "volunteer"), r.user(t, "c2caller", "volunteer")
	r.exec(t, `INSERT INTO hackathon_ban (email, reason) VALUES ('c2banned@gatech.edu', 'test')`)
	// A volunteer who has been checked in works the desk, and still cannot do this.
	r.exec(t, `INSERT INTO hackathon_volunteer_application (user_id, hackathon_id, status, mode, answers, checked_in_at, checked_in_by_id) VALUES ($1, $2, 'approved', 'in_person', '{}', now(), $3)`, crew, h, admin)

	for _, u := range []string{plain, banned} {
		if _, err := r.checkInByUser(t, admin, h, u); code(err) != connect.CodePermissionDenied {
			t.Errorf("%s: %v", u, err)
		}
	}
	if _, err := r.checkInByUser(t, crew, h, target); code(err) != connect.CodePermissionDenied {
		t.Errorf("volunteer caller: %v", err)
	}
	for _, u := range []string{plain, banned, target} {
		if n := r.count(t, `SELECT count(*) FROM hackathon_volunteer_application WHERE user_id = $1`, u); n != 0 {
			t.Errorf("%s has %d applications", u, n)
		}
	}
}

func TestDecliningCheckesAVolunteerOutAndApprovingAgainDoesNotCheckThemBackIn(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, admin, u := r.edition(t, "end-decline"), r.user(t, "end-decline-admin", "admin"), r.user(t, "end-decline", "volunteer")
	id := r.approvedApplication(t, u, h)
	if _, err := r.setCheckedIn(t, admin, h, id, true); err != nil {
		t.Fatal(err)
	}
	checkedIn := r.application(t, u, h).checkedInAt

	if _, err := r.decide(t, admin, id, "declined"); err != nil {
		t.Fatal(err)
	}
	row := r.application(t, u, h)
	if row.status != "declined" || row.checkedInAt != nil || row.checkedInBy != nil {
		t.Errorf("declined: %+v", row)
	}
	declined := r.audits(t, "volunteer.decline", id)
	if len(declined) != 1 || declined[0]["previousCheckedInById"] != admin || declined[0]["previousCheckedInAt"] != checkedIn.UTC().Format(stamp) {
		t.Errorf("audit %v", declined)
	}

	if _, err := r.decide(t, admin, id, "approved"); err != nil {
		t.Fatal(err)
	}
	if s := r.shift(t, u, h); !s.Approved || s.CheckedIn {
		t.Errorf("approved again: %+v", s)
	}
}

func TestWithdrawingEndsTheCheckIn(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, admin, u := r.edition(t, "end-withdraw"), r.user(t, "end-withdraw-admin", "admin"), r.user(t, "end-withdraw", "volunteer")
	id := r.approvedApplication(t, u, h)
	if _, err := r.setCheckedIn(t, admin, h, id, true); err != nil {
		t.Fatal(err)
	}

	if err := r.withdraw(t, u, h); err != nil {
		t.Fatal(err)
	}
	if row := r.application(t, u, h); row.status != "withdrawn" || row.checkedInAt != nil || row.checkedInBy != nil {
		t.Errorf("withdrawn: %+v", row)
	}
}

func TestStartingOverStartsAtTheDeskToo(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u := r.edition(t, "start-over"), r.user(t, "start-over")
	r.exec(t, `INSERT INTO hackathon_volunteer_application (user_id, hackathon_id, status, mode, answers, checked_in_at, reviewed_at) VALUES ($1, $2, 'withdrawn', 'in_person', '{}', now(), now())`, u, h)

	r.apply(t, u, h, venue())
	if row := r.application(t, u, h); row.status != "pending" || row.checkedInAt != nil || row.reviewedAt != nil || time.Since(row.updatedAt) > time.Minute {
		t.Errorf("reopened: %+v", row)
	}
}
