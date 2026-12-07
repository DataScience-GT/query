// ports: packages/api/src/.internal-tests/staff-check-in.db.test.ts (a judge at the desk, a volunteer at the scanner, staff who check people in, finding staff to check in by name, who checked whom in, a hacker's pass)
package hackathoncheckin_test

import (
	"testing"

	"connectrpc.com/connect"

	"github.com/DataScience-GT/query/sites/backend/internal/checkin"
	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
)

func (r *rig) scanJudge(t *testing.T, caller, hackathon, judge string, method *string) (string, error) {
	t.Helper()
	res, err := r.as(caller).ScanJudgePass(t.Context(), connect.NewRequest(&queryv1.HackathonCheckInServiceScanJudgePassRequest{HackathonId: hackathon, JudgeId: judge, Method: method}))
	if err != nil {
		return "", err
	}
	return res.Msg.Name, nil
}

func (r *rig) scanVolunteer(t *testing.T, caller, hackathon, application string, method *string) (string, error) {
	t.Helper()
	res, err := r.as(caller).ScanVolunteerPass(t.Context(), connect.NewRequest(&queryv1.HackathonCheckInServiceScanVolunteerPassRequest{HackathonId: hackathon, ApplicationId: application, Method: method}))
	if err != nil {
		return "", err
	}
	return res.Msg.Name, nil
}

func TestAJudgeIsCheckedInByAPassScanThatStampsWhoAndWhen(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin := r.staff(t, "admin")
	judge, _ := r.judge(t, r.hackathon, "judge", "Ada Judge", "Ada Account", true)

	name, err := r.scanJudge(t, admin, r.hackathon, judge, nil)
	if err != nil || name != "Ada Judge" {
		t.Fatalf("scan = %q, %v", name, err)
	}
	first := r.stampOf(t, "judge", judge)
	if first.At == nil || first.By == nil || *first.By != admin {
		t.Errorf("stamp = %v", first)
	}
	// A scan is audited as one, with no method sent: the default.
	trail := r.audit(t, "judge.checkIn", judge)
	if len(trail) != 1 || *trail[0].UserID != admin || trail[0].Metadata["method"] != "scan" || trail[0].Metadata["hackathonId"] != r.hackathon {
		t.Errorf("audit = %v", trail)
	}

	// A second scan of the same pass keeps the first time.
	moderator := r.staff(t, "moderator")
	_, err = r.scanJudge(t, moderator, r.hackathon, judge, nil)
	refused(t, "second scan", err, connect.CodeAlreadyExists, "Ada Judge is already checked in.")
	if again := r.stampOf(t, "judge", judge); !again.At.Equal(*first.At) || *again.By != admin {
		t.Errorf("stamp moved: %v", again)
	}
}

func TestAJudgeCheckedInByNameIsToldApartByMethod(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin := r.staff(t, "admin")
	judge, _ := r.judge(t, r.hackathon, "judge", "Ada Judge", "Ada Account", true)
	if _, err := r.scanJudge(t, admin, r.hackathon, judge, ptr("manual")); err != nil {
		t.Fatal(err)
	}
	trail := r.audit(t, "judge.checkIn", judge)
	if len(trail) != 1 || trail[0].Metadata["method"] != "manual" {
		t.Errorf("audit = %v", trail)
	}
	_, err := r.as(admin).ScanJudgePass(t.Context(), connect.NewRequest(&queryv1.HackathonCheckInServiceScanJudgePassRequest{HackathonId: r.hackathon, JudgeId: judge, Method: ptr("telepathy")}))
	refusedCode(t, "unknown method", err, connect.CodeInvalidArgument)
}

func TestAJudgePassOfAnotherEditionOrAnUnapprovedJudgeIsRefused(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin := r.staff(t, "admin")
	judge, _ := r.judge(t, r.hackathon, "judge", "Ada Judge", "", true)
	suspended, _ := r.judge(t, r.hackathon, "suspended", "Sam Suspended", "", false)

	_, err := r.scanJudge(t, admin, r.other, judge, nil)
	refused(t, "other edition", err, connect.CodeNotFound, "Judge not found for this hackathon.")
	_, err = r.scanJudge(t, admin, r.hackathon, suspended, nil)
	refused(t, "suspended", err, connect.CodePermissionDenied, "Sam Suspended is not an approved judge for this hackathon.")
	if s := r.stampOf(t, "judge", suspended); s.At != nil {
		t.Error("an unapproved judge was checked in")
	}
}

func TestAJudgeCheckInNeverPutsTheEmailOnTheStrip(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin := r.staff(t, "admin")
	nameless, _ := r.judge(t, r.hackathon, "nameless", "", "", true)
	if _, err := r.scanJudge(t, admin, r.hackathon, nameless, nil); err != nil {
		t.Fatal(err)
	}
	_, err := r.scanJudge(t, admin, r.hackathon, nameless, nil)
	refused(t, "again", err, connect.CodeAlreadyExists, "This judge is already checked in.")

	// The account's name stands in when the roster has none.
	byAccount, _ := r.judge(t, r.hackathon, "account", "", "Account Name", true)
	if name, err := r.scanJudge(t, admin, r.hackathon, byAccount, nil); err != nil || name != "Account Name" {
		t.Errorf("name = %q, %v", name, err)
	}
}

func TestAVolunteerCannotCheckInTheirOwnJudgeRowButAnotherCan(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	crew := r.checkedInVolunteer(t, r.hackathon)
	own := one[string](t, r, `INSERT INTO judge (user_id, hackathon_id, name, is_active) VALUES ($1, $2, 'Crew Judge', true) RETURNING id`, crew, r.hackathon)

	for _, method := range []*string{ptr("scan"), ptr("manual")} {
		_, err := r.scanJudge(t, crew, r.hackathon, own, method)
		refused(t, *method, err, connect.CodePermissionDenied, checkin.SelfCheckIn)
	}
	if s := r.stampOf(t, "judge", own); s.At != nil {
		t.Error("a volunteer checked themselves in")
	}
	if got := r.audit(t, "judge.checkIn", own); len(got) != 0 {
		t.Errorf("audit = %v", got)
	}

	other := r.checkedInVolunteer(t, r.hackathon)
	if name, err := r.scanJudge(t, other, r.hackathon, own, nil); err != nil || name != "Crew Judge" {
		t.Errorf("another volunteer: %q, %v", name, err)
	}

	// Full staff are who check-in is for.
	admin := r.staff(t, "admin")
	adminJudge := one[string](t, r, `INSERT INTO judge (user_id, hackathon_id, name, is_active) VALUES ($1, $2, 'Admin Judge', true) RETURNING id`, admin, r.hackathon)
	if name, err := r.scanJudge(t, admin, r.hackathon, adminJudge, nil); err != nil || name != "Admin Judge" {
		t.Errorf("admin: %q, %v", name, err)
	}
}

func TestAVolunteerIsCheckedInByAPassScanOnce(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin, moderator := r.staff(t, "admin"), r.staff(t, "moderator")
	target := r.user(t, "target", "User volunteerTarget")
	app := r.application(t, r.hackathon, target, "approved")

	name, err := r.scanVolunteer(t, admin, r.hackathon, app, nil)
	if err != nil || name != "User volunteerTarget" {
		t.Fatalf("scan = %q, %v", name, err)
	}
	first := r.stampOf(t, "hackathon_volunteer_application", app)
	if first.At == nil || *first.By != admin {
		t.Errorf("stamp = %v", first)
	}
	_, err = r.scanVolunteer(t, moderator, r.hackathon, app, nil)
	refused(t, "again", err, connect.CodeAlreadyExists, "User volunteerTarget is already checked in.")
	if again := r.stampOf(t, "hackathon_volunteer_application", app); !again.At.Equal(*first.At) {
		t.Error("the stamp moved")
	}
	trail := r.audit(t, "volunteer.checkIn", app)
	if len(trail) != 1 || trail[0].Metadata["method"] != "scan" {
		t.Errorf("audit = %v", trail)
	}
}

func TestAVolunteerPassNeedsAnApprovalAndFullStaff(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin := r.staff(t, "admin")
	pendingUser := r.user(t, "pending", "Pat Pending")
	pending := r.application(t, r.hackathon, pendingUser, "pending")
	_, err := r.scanVolunteer(t, admin, r.hackathon, pending, nil)
	refused(t, "pending", err, connect.CodePermissionDenied, "Only approved volunteers can be checked in (Pat Pending's application is pending).")

	// A volunteer cannot vouch for another volunteer, checked in or not.
	crew := r.checkedInVolunteer(t, r.hackathon)
	target := r.application(t, r.hackathon, r.user(t, "t", "Tom"), "approved")
	_, err = r.scanVolunteer(t, crew, r.hackathon, target, nil)
	refused(t, "volunteer caller", err, connect.CodePermissionDenied, "Admin access required")
	if s := r.stampOf(t, "hackathon_volunteer_application", target); s.At != nil {
		t.Error("a volunteer checked another in")
	}

	// Never the email on the strip.
	nameless := r.application(t, r.hackathon, r.user(t, "nameless", ""), "approved")
	if _, err := r.scanVolunteer(t, admin, r.hackathon, nameless, nil); err != nil {
		t.Fatal(err)
	}
	_, err = r.scanVolunteer(t, admin, r.hackathon, nameless, nil)
	refused(t, "nameless", err, connect.CodeAlreadyExists, "This volunteer is already checked in.")
	_, err = r.scanVolunteer(t, admin, r.other, target, nil)
	refused(t, "other edition", err, connect.CodeNotFound, "Volunteer application not found for this hackathon.")
}

func TestSearchStaffCheckIn(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin := r.staff(t, "admin")
	crew := r.checkedInVolunteer(t, r.hackathon)
	judgeID, _ := r.judge(t, r.hackathon, "findjudge", "Ada findme", "", true)
	r.exec(t, `UPDATE judge SET email = 'ada.private@example.test' WHERE id = $1`, judgeID)
	r.judge(t, r.hackathon, "findsuspended", "Sam findme", "", false)
	r.judge(t, r.other, "findelsewhere", "Eve findme", "", true)
	volUser := r.user(t, "findvol", "Vic findme")
	volApp := r.application(t, r.hackathon, volUser, "approved")
	r.application(t, r.hackathon, r.user(t, "findpending", "Pat findme"), "pending")
	// The volunteer role with no approved application is offered to an admin alone.
	holder := r.staff(t, "volunteer")
	r.exec(t, `UPDATE "user" SET name = 'Hal findme' WHERE id = $1`, holder)

	search := func(caller, hackathon, query string) ([]*queryv1.HackathonCheckInServiceStaffMatch, error) {
		res, err := r.as(caller).SearchStaffCheckIn(t.Context(), connect.NewRequest(&queryv1.HackathonCheckInServiceSearchStaffCheckInRequest{HackathonId: hackathon, Query: query}))
		if err != nil {
			return nil, err
		}
		return res.Msg.Items, nil
	}
	got, err := search(admin, r.hackathon, "findme")
	if err != nil || len(got) != 3 {
		t.Fatalf("search = %v, %v", got, err)
	}
	// Name, kind and whether they are in; no contact details.
	if got[0].Id != judgeID || got[0].Kind != "judge" || got[0].Name != "Ada findme" || got[0].CheckedIn || got[0].Application != nil {
		t.Errorf("judge = %v", got[0])
	}
	if got[1].Id != volApp || got[1].Kind != "volunteer" || got[1].Name != "Vic findme" {
		t.Errorf("volunteer = %v", got[1])
	}
	if got[2].Id != holder || got[2].Kind != "staff" || got[2].Application == nil || *got[2].Application != "none" {
		t.Errorf("role holder = %v", got[2])
	}

	// A checked-in volunteer is offered the judges only.
	if found, err := search(crew, r.hackathon, "findme"); err != nil || len(found) != 1 || found[0].Kind != "judge" {
		t.Errorf("volunteer caller = %v, %v", found, err)
	}
	// Another edition has its own judges, and the role holder has no application there either.
	if found, err := search(admin, r.other, "findme"); err != nil || len(found) != 2 || found[0].Name != "Eve findme" || found[1].Kind != "staff" {
		t.Errorf("other edition = %v, %v", found, err)
	}
	// Names, not email addresses, and a % searches for itself.
	for _, q := range []string{"private@example", "example.test", "%%"} {
		if found, err := search(admin, r.hackathon, q); err != nil || len(found) != 0 {
			t.Errorf("%q = %v, %v", q, found, err)
		}
	}
	if _, err := search(admin, r.hackathon, "a"); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("one letter: %v", err)
	}
	if _, err := search(r.staff(t, "volunteer"), r.hackathon, "findme"); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Errorf("an unchecked volunteer: %v", err)
	}

	// Who has been checked in by a scan shows.
	if _, err := r.scanJudge(t, crew, r.hackathon, judgeID, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := r.scanVolunteer(t, admin, r.hackathon, volApp, nil); err != nil {
		t.Fatal(err)
	}
	found, _ := search(admin, r.hackathon, "findme")
	if !found[0].CheckedIn || !found[1].CheckedIn || found[2].CheckedIn {
		t.Errorf("after the scans = %v", found)
	}
}

func TestMyShiftTellsTheDeskWhyAndWhichPassOpensIt(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	volunteer := r.staff(t, "volunteer")
	app := r.application(t, r.hackathon, volunteer, "approved")
	shift := func(caller, hackathon string) *queryv1.HackathonCheckInServiceMyShiftResponse {
		res, err := r.as(caller).MyShift(t.Context(), connect.NewRequest(&queryv1.HackathonCheckInServiceMyShiftRequest{HackathonId: hackathon}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg
	}

	if got := shift(volunteer, r.hackathon); !got.Gated || got.ApplicationId == nil || *got.ApplicationId != app || !got.Approved || got.CheckedIn {
		t.Errorf("approved, not in = %v", got)
	}
	r.seen(t, app, volunteer)
	if got := shift(volunteer, r.hackathon); !got.Gated || !got.CheckedIn {
		t.Errorf("checked in = %v", got)
	}
	if got := shift(volunteer, r.other); !got.Gated || got.ApplicationId != nil || got.Approved || got.CheckedIn {
		t.Errorf("no application = %v", got)
	}
	// Staff are never held out.
	for _, role := range []string{"admin", "moderator"} {
		if got := shift(r.staff(t, role), r.hackathon); got.Gated || got.ApplicationId != nil || got.Approved || !got.CheckedIn {
			t.Errorf("%s = %v", role, got)
		}
	}
	_, err := r.as(r.user(t, "hacker", "A Hacker")).MyShift(t.Context(), connect.NewRequest(&queryv1.HackathonCheckInServiceMyShiftRequest{HackathonId: r.hackathon}))
	refused(t, "no role", err, connect.CodePermissionDenied, "Event staff access required")
}

func TestAHackerPassStillScansInAndASecondScanIsStillRefused(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	moderator := r.staff(t, "moderator")
	pid, _ := r.participant(t, r.hackathon, "approved", "Hacker", "Two")
	ev := r.live(t, r.hackathon, "Registration", 0)

	res, err := r.scan(t, moderator, r.hackathon, ev, pid)
	if err != nil || !res.Success || !res.CheckedIn || res.Name != "User HackerTwo" {
		t.Fatalf("scan = %v, %v", res, err)
	}
	_, err = r.scan(t, moderator, r.hackathon, ev, pid)
	refusedCode(t, "second scan", err, connect.CodeAlreadyExists)
}
