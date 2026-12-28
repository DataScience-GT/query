// ports: packages/api/src/.internal-tests/query-semantics.db.test.ts (hackathon.listBans), hackathon-admin-edge.test.ts (Hackathon bans: stores the ban by lowercased email and audits it, refuses a bug tester banning or lifting, refuses a non-staff account the ban list), participant-edge.test.ts (rejects the banned person's existing applications in the same write as the ban)
package hackathonadmin_test

import (
	"strconv"
	"testing"
	"time"

	"connectrpc.com/connect"

	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/rpctest"
)

type (
	banReq  = queryv1.HackathonAdminServiceBanFromHackathonsRequest
	liftReq = queryv1.HackathonAdminServiceLiftHackathonBanRequest
)

func (r *rig) ban(t *testing.T, admin, email, reason string) *queryv1.HackathonAdminServiceBanFromHackathonsResponse {
	t.Helper()
	return call(t, r.as(admin).BanFromHackathons, &banReq{Email: email, Reason: reason})
}

func (r *rig) banned(email string) bool {
	return one[bool](r, `SELECT EXISTS (SELECT 1 FROM hackathon_ban WHERE email = $1)`, email)
}

func TestTheBanListIsNewestFirstAndResolvesNamesCaseInsensitively(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("ban-admin", "admin")
	// The account kept mixed case; the ban is lower-case; they still match.
	r.exec(`INSERT INTO "user" (id, email, name) VALUES ('ha-banned', 'Ban-Me@Example.test', 'User ban')`)
	now := time.Now()
	r.exec(`INSERT INTO hackathon_ban (email, reason, banned_by, created_at) VALUES ('ban-me@example.test', 'spam', $1, $2), ('nobody@example.test', 'no account', NULL, $3)`,
		admin, now.Add(-2*time.Hour), now.Add(-time.Hour))

	res := call(t, r.as(admin).ListBans, &queryv1.HackathonAdminServiceListBansRequest{})
	if len(res.Items) != 2 || res.Items[0].Email != "nobody@example.test" || res.Items[1].Email != "ban-me@example.test" {
		t.Fatalf("%v", res.Items)
	}
	none := res.Items[0]
	if none.Name != nil || none.HasAccount || none.BannedBy != nil || none.Reason != "no account" {
		t.Errorf("a ban with no account: %+v", none)
	}
	spam := res.Items[1]
	if spam.GetName() != "User ban" || !spam.HasAccount || spam.GetBannedBy() != "User ban-admin" || spam.CreatedAt == nil {
		t.Errorf("a ban with one: %+v", spam)
	}
}

func TestTheBanListNamesWhoBannedByNameAndElseByEmail(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("ban-admin", "admin")
	r.exec(`INSERT INTO "user" (id, email) VALUES ('ha-nameless', 'nameless@example.test')`)
	r.exec(`INSERT INTO hackathon_ban (email, reason, banned_by) VALUES ('a@example.test', 'x', 'ha-nameless')`)
	res := call(t, r.as(admin).ListBans, &queryv1.HackathonAdminServiceListBansRequest{})
	if len(res.Items) != 1 || res.Items[0].GetBannedBy() != "nameless@example.test" {
		t.Errorf("%v", res.Items)
	}
}

func TestOnlyStaffReadTheBanList(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	rpctest.Refused(t, "a member", fails(t, r.as(r.user("member")).ListBans, &queryv1.HackathonAdminServiceListBansRequest{}), connect.CodePermissionDenied, "Admin access required")
	rpctest.Refused(t, "anonymous", fails(t, r.as("").ListBans, &queryv1.HackathonAdminServiceListBansRequest{}), connect.CodeUnauthenticated, "Not authenticated")
}

func TestBanningStoresTheLowercasedAddressTrimmedAndAuditsIt(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("ban-admin", "admin")
	res := r.ban(t, admin, "  Banned.Person@Example.com ", "  Harassment at Hacklytics 2026  ")
	if res.Email != "banned.person@example.com" || res.Reason != "Harassment at Hacklytics 2026" || res.GetBannedBy() != admin || res.Id == "" || res.CreatedAt == nil {
		t.Errorf("%+v", res)
	}
	var severity, resource, reason string
	err := r.pool.QueryRow(t.Context(), `SELECT severity::text, resource_id, metadata->>'reason' FROM audit_logs WHERE action = 'hackathon.ban'`).Scan(&severity, &resource, &reason)
	if err != nil {
		t.Fatal(err)
	}
	if severity != "warn" || resource != "banned.person@example.com" || reason != "Harassment at Hacklytics 2026" {
		t.Errorf("audit %s %s %q", severity, resource, reason)
	}
}

func TestBanningAgainUpdatesTheReasonInsteadOfFailingOnTheUniqueEmail(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin, other := r.staff("ban-admin", "admin"), r.staff("ban-admin2", "admin")
	first := r.ban(t, admin, "again@example.test", "first reason")
	second := r.ban(t, other, "AGAIN@example.test", "second reason")
	if second.Id != first.Id || second.Reason != "second reason" || second.GetBannedBy() != other || !second.CreatedAt.AsTime().Equal(first.CreatedAt.AsTime()) {
		t.Errorf("%+v then %+v", first, second)
	}
	if n := one[int](r, `SELECT count(*)::int FROM hackathon_ban WHERE email = 'again@example.test'`); n != 1 {
		t.Errorf("%d rows", n)
	}
}

func TestBanningChecksTheEmailAndTheReasonAfterTrimming(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("ban-admin", "admin")
	long := make([]byte, 501)
	for i := range long {
		long[i] = 'x'
	}
	for name, req := range map[string]*banReq{
		"no at sign":                 {Email: "nobody", Reason: "a good reason"},
		"no domain":                  {Email: "nobody@", Reason: "a good reason"},
		"padding is not a character": {Email: "a@example.test", Reason: "  ab  "},
		"a reason of two":            {Email: "a@example.test", Reason: "ab"},
		"a reason of 501":            {Email: "a@example.test", Reason: string(long)},
		"an empty reason":            {Email: "a@example.test"},
	} {
		if err := fails(t, r.as(admin).BanFromHackathons, req); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := fails(t, r.as(admin).LiftHackathonBan, &liftReq{Email: "nobody"}); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("lifting a bad address: %v", err)
	}
	if n := one[int](r, `SELECT count(*)::int FROM hackathon_ban`); n != 0 {
		t.Errorf("%d bans stored", n)
	}
}

// The ban and the rejection of existing applications are one write: a banned
// person's pending or accepted row would otherwise still be picked by a wave,
// mailed, or scanned in. The ban is by email and covers every hackathon that is
// still running; finished ones stay as the record of who took part.
func TestBanningRejectsTheirApplicationsInEveryRunningEditionAndLeavesFinishedOnes(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("ban-admin", "admin")
	person := r.user("person")
	elsewhere := r.user("bystander")
	open, other, done := r.hackathon("ban-open"), r.hackathon("ban-other", func(e *edition) { e.status = "in_progress" }), r.hackathon("ban-done", ended)
	cancelled := r.hackathon("ban-cancelled", func(e *edition) { e.status = "cancelled" })
	pending := r.participant(open, person, "pending")
	approved := r.participant(other, person, "approved")
	rejected := r.participant(r.hackathon("ban-closed", func(e *edition) { e.status = "closed" }), person, "rejected")
	finished := r.participant(done, person, "approved")
	off := r.participant(cancelled, person, "approved")
	bystander := r.participant(open, elsewhere, "approved")

	// The address is matched in any case.
	r.exec(`UPDATE "user" SET email = 'Person@Example.test' WHERE id = $1`, person)
	r.ban(t, admin, "person@example.test", "Testing the ban")

	for id, want := range map[string]string{pending: "rejected", approved: "rejected", rejected: "rejected", finished: "approved", off: "approved", bystander: "approved"} {
		if got := r.status(id); got != want {
			t.Errorf("a participant ended up %s, want %s", got, want)
		}
	}
}

func TestBanningDeclinesTheirVolunteerApplicationsOrAnApprovedOneKeepsTheRole(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("ban-admin", "admin")
	person := r.user("vol")
	open, done := r.hackathon("vol-open"), r.hackathon("vol-done", ended)
	app := func(h, status string) string {
		return one[string](r, `INSERT INTO hackathon_volunteer_application (user_id, hackathon_id, status, mode, answers, checked_in_at, checked_in_by_id) VALUES ($1, $2, $3, 'in_person', '{}', now(), $1) RETURNING id`, person, h, status)
	}
	approved, pending, finished := app(open, "approved"), app(r.hackathon("vol-open2"), "pending"), app(done, "approved")
	declined := app(r.hackathon("vol-open3"), "declined")

	r.ban(t, admin, "vol@example.test", "Testing the ban")
	row := func(id string) (status string, reviewer *string, checkedIn *time.Time, checkedInBy *string) {
		err := r.pool.QueryRow(t.Context(), `SELECT status, reviewed_by_id, checked_in_at, checked_in_by_id FROM hackathon_volunteer_application WHERE id = $1`, id).Scan(&status, &reviewer, &checkedIn, &checkedInBy)
		if err != nil {
			t.Fatal(err)
		}
		return
	}
	for _, id := range []string{approved, pending} {
		status, reviewer, checkedIn, checkedInBy := row(id)
		if status != "declined" || reviewer == nil || *reviewer != admin || checkedIn != nil || checkedInBy != nil {
			t.Errorf("an open application: %s reviewed by %v, checked in %v by %v", status, reviewer, checkedIn, checkedInBy)
		}
	}
	// The record of an edition that is over stays as it was, and a declined one is not touched again.
	if status, _, checkedIn, _ := row(finished); status != "approved" || checkedIn == nil {
		t.Errorf("a finished edition's application: %s %v", status, checkedIn)
	}
	if _, reviewer, _, _ := row(declined); reviewer != nil {
		t.Errorf("an already declined application was reviewed again by %v", reviewer)
	}
}

func TestBanningDeactivatesTheirJudgeRowsInRunningEditions(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("ban-admin", "admin")
	person := r.user("judge")
	row := func(h string) string {
		return one[string](r, `INSERT INTO judge (user_id, hackathon_id, is_active, checked_in_at) VALUES ($1, $2, true, now()) RETURNING id`, person, h)
	}
	running, finished := row(r.hackathon("judge-open")), row(r.hackathon("judge-done", ended))

	r.ban(t, admin, "judge@example.test", "Testing the ban")

	if !one[bool](r, `SELECT NOT is_active AND checked_in_at IS NULL FROM judge WHERE id = $1`, running) {
		t.Error("a running edition's judge stayed active")
	}
	if !one[bool](r, `SELECT is_active FROM judge WHERE id = $1`, finished) {
		t.Error("a finished edition's judge was changed")
	}
}

func TestBanningClearsAPendingJudgesApprovalDate(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("ban-admin", "admin")
	person := r.user("waiting")
	id := one[string](r, `INSERT INTO judge (user_id, hackathon_id, is_active, approve_on) VALUES ($1, $2, false, '2099-01-01') RETURNING id`, person, r.hackathon("judge-waiting"))

	r.ban(t, admin, "waiting@example.test", "Testing the ban")

	if !one[bool](r, `SELECT NOT is_active AND approve_on IS NULL FROM judge WHERE id = $1`, id) {
		t.Error("the approval date survived the ban")
	}
}

func TestLiftingABanRemovesItAndSaysWhetherThereWasOne(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("ban-admin", "admin")
	r.ban(t, admin, "lift@example.test", "Testing the ban")

	if res := call(t, r.as(admin).LiftHackathonBan, &liftReq{Email: " LIFT@example.test "}); !res.Lifted || r.banned("lift@example.test") {
		t.Errorf("lifted %v, still banned %v", res.Lifted, r.banned("lift@example.test"))
	}
	if r.audits("hackathon.unban") != 1 {
		t.Error("lifting a ban is audited")
	}
	if res := call(t, r.as(admin).LiftHackathonBan, &liftReq{Email: "lift@example.test"}); res.Lifted {
		t.Error("lifting a ban that is not there says it was")
	}
	if r.audits("hackathon.unban") != 1 {
		t.Error("lifting nothing was audited")
	}
}

func TestAnAnalyticsCallCountsByStatusShirtAndRestriction(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("an-admin", "admin")
	h, other := r.hackathon("an"), r.hackathon("an-other")
	n := 0
	add := func(h, status, shirt string, diet []string) {
		n++
		r.exec(`INSERT INTO hackathon_participant (hackathon_id, user_id, registration_status, shirt_size, dietary_restrictions) VALUES ($1, $2, $3, NULLIF($4, ''), $5)`,
			h, r.user("an"+strconv.Itoa(n)), status, shirt, diet)
	}
	add(h, "approved", "M", []string{"Vegan", " Vegan ", "Halal"})
	add(h, "approved", "M", []string{"Halal"})
	add(h, "pending", "L", nil)
	add(h, "checked_in", "", []string{"", "Nut allergy"})
	add(h, "waitlisted", "S", []string{})
	add(h, "rejected", "S", nil)
	add(other, "approved", "XL", []string{"Kosher"})

	res := call(t, r.as(admin).Analytics, &queryv1.HackathonAdminServiceAnalyticsRequest{HackathonId: h})
	b := res.StatusBreakdown
	if res.TotalRegistrations != 6 || b.Approved != 2 || b.Pending != 1 || b.Rejected != 1 || b.Waitlisted != 1 || b.CheckedIn != 1 {
		t.Errorf("%+v", res)
	}
	if got := res.ShirtSizes; len(got) != 3 || got["M"] != 2 || got["L"] != 1 || got["S"] != 2 {
		t.Errorf("shirts %v", got)
	}
	// Each restriction counts once, trimmed, and an empty one is not a restriction.
	if got := res.DietaryRestrictions; len(got) != 3 || got["Vegan"] != 2 || got["Halal"] != 2 || got["Nut allergy"] != 1 {
		t.Errorf("restrictions %v", got)
	}
	empty := call(t, r.as(admin).Analytics, &queryv1.HackathonAdminServiceAnalyticsRequest{HackathonId: r.hackathon("an-empty")})
	if empty.TotalRegistrations != 0 || empty.StatusBreakdown == nil || len(empty.ShirtSizes) != 0 {
		t.Errorf("an empty edition: %+v", empty)
	}
}
