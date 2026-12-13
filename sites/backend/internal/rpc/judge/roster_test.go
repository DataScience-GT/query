// ports: packages/api/src/.internal-tests/judge-edge.test.ts (1. Approving a judge, 3. Removing a judge), packages/api/src/.internal-tests/query-semantics.db.test.ts (judge.list), packages/api/src/.internal-tests/routers.test.ts (13. Judge roster), packages/api/src/.internal-tests/judge-interest.test.ts, packages/api/src/.internal-tests/staff-check-in.db.test.ts (the judge.setCheckedIn and judge.setActive cases), packages/api/src/.internal-tests/discord-link.db.test.ts (deactivating and removing a judge)
package judge_test

import (
	"errors"
	"slices"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/DataScience-GT/query/sites/backend/internal/cache"
	"github.com/DataScience-GT/query/sites/backend/internal/discord"
	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/mail"
	"github.com/DataScience-GT/query/sites/backend/internal/portalctx"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/rpctest"
)

const stamp = "2006-01-02T15:04:05.000Z"

func (r *rig) list(t *testing.T, admin string, hackathon *string) []*queryv1.JudgeServiceListedJudge {
	t.Helper()
	res, err := r.as(admin).List(t.Context(), connect.NewRequest(&queryv1.JudgeServiceListRequest{HackathonId: hackathon}))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg.Items
}

func names(rows []*queryv1.JudgeServiceListedJudge) []string {
	var out []string
	for _, j := range rows {
		out = append(out, j.GetName())
	}
	return out
}

func TestTheListIsEveryEditionsJudgesNewestFirstAndCanBeScopedToOne(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	open, other, admin := r.edition(t, "open"), r.edition(t, "other"), r.user(t, "admin", "admin")
	alice, bob, carol := r.user(t, "alice"), r.user(t, "bob"), r.user(t, "carol")
	for i, p := range []struct{ user, hackathon string }{{alice, open}, {bob, open}, {carol, other}} {
		r.exec(t, `INSERT INTO judge (user_id, hackathon_id, name, created_at) VALUES ($1, $2, $3, $4)`, p.user, p.hackathon, "Judge "+p.user, time.Now().Add(time.Duration(i-3)*time.Hour))
	}
	r.exec(t, `INSERT INTO judge_assignment (judge_id, hackathon_id, track) SELECT id, hackathon_id, 'ml' FROM judge WHERE user_id = $1`, alice)

	if got := names(r.list(t, admin, nil)); !slices.Equal(got, []string{"Judge carol", "Judge bob", "Judge alice"}) {
		t.Errorf("every edition: %v", got)
	}
	if got := names(r.list(t, admin, &open)); !slices.Equal(got, []string{"Judge bob", "Judge alice"}) {
		t.Errorf("open: %v", got)
	}
	if got := names(r.list(t, admin, &other)); !slices.Equal(got, []string{"Judge carol"}) {
		t.Errorf("other: %v", got)
	}

	// The account and the application's edition come with it.
	rows := r.list(t, admin, &open)
	a := rows[1]
	if a.User.GetId() != alice || a.User.Email != "alice@gatech.edu" || len(a.Assignments) != 1 || a.Assignments[0].GetTrack() != "ml" ||
		a.Assignments[0].Hackathon.Id != open || a.Assignments[0].Hackathon.Name != "Judge open" || a.CreatedAt == nil {
		t.Errorf("alice %+v", a)
	}
	if len(rows[0].Assignments) != 0 {
		t.Errorf("bob has %+v", rows[0].Assignments)
	}
	if got := r.list(t, admin, ptr("00000000-0000-4000-8000-000000000000")); len(got) != 0 {
		t.Errorf("no such edition: %v", got)
	}
}

func TestApprovingFlipsTheJudgeAndMirrorsItOntoTheApplicationAndWritesNothingElse(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, admin, u := r.edition(t, "approve"), r.user(t, "admin", "admin"), r.user(t, "judge")
	id := r.rostered(t, u, h, false)
	r.exec(t, `INSERT INTO judge_assignment (judge_id, hackathon_id) VALUES ($1, $2)`, id, h)
	tables := `(SELECT count(*) FROM judging_judge) + (SELECT count(*) FROM judging_presence) + (SELECT count(*) FROM judge_vote) + (SELECT count(*) FROM judge_assignment)`
	before := r.count(t, `SELECT `+tables)

	res, err := r.as(admin).SetActive(t.Context(), connect.NewRequest(&queryv1.JudgeServiceSetActiveRequest{JudgeId: id, IsActive: true}))
	if err != nil || !res.Msg.Success || !res.Msg.IsActive {
		t.Fatalf("approve: %v, %v", res, err)
	}
	var active bool
	var status string
	r.scan(t, `SELECT j.is_active, a.status FROM judge j JOIN judge_assignment a ON a.judge_id = j.id WHERE j.id = $1`, id)(&active, &status)
	if !active || status != "approved" {
		t.Errorf("approved: %v %q", active, status)
	}

	if err := r.setActive(t, admin, id, false); err != nil {
		t.Fatal(err)
	}
	r.scan(t, `SELECT j.is_active, a.status FROM judge j JOIN judge_assignment a ON a.judge_id = j.id WHERE j.id = $1`, id)(&active, &status)
	if active || status != "pending" || r.count(t, `SELECT `+tables) != before {
		t.Errorf("suspended: %v %q, %d rows of %d", active, status, r.count(t, `SELECT `+tables), before)
	}
}

func TestApprovingAJudgeThatDoesNotExistIsNotFound(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin := r.user(t, "admin", "admin")
	err := r.setActive(t, admin, "66666666-6666-4666-8666-666666666666", true)
	rpctest.Refused(t, "approve", err, connect.CodeNotFound, "Judge not found")
}

func TestAPlainAdminMayApproveAJudgeButNotRemoveOne(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, admin, u := r.edition(t, "plain"), r.user(t, "admin", "admin"), r.user(t, "judge")
	id := r.rostered(t, u, h, false)

	if err := r.setActive(t, admin, id, true); err != nil {
		t.Fatal(err)
	}
	_, err := r.as(admin).Remove(t.Context(), connect.NewRequest(&queryv1.JudgeServiceRemoveRequest{JudgeId: id}))
	rpctest.Refused(t, "remove", err, connect.CodePermissionDenied, "Super admin access required")
	if r.count(t, `SELECT count(*) FROM judge`) != 1 {
		t.Error("the judge was removed")
	}
}

func TestApprovalIsOnlyForFullStaff(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u := r.edition(t, "gate"), r.user(t, "judge")
	id := r.rostered(t, u, h, false)
	for _, who := range []string{r.user(t, "scanner", "volunteer"), r.user(t, "stranger"), r.user(t, "bug", "bug_tester")} {
		if err := r.setActive(t, who, id, true); code(err) != connect.CodePermissionDenied {
			t.Errorf("%s: %v", who, err)
		}
	}
	if err := r.setActive(t, "", id, true); code(err) != connect.CodeUnauthenticated {
		t.Errorf("anonymous: %v", err)
	}
}

func TestApprovingEmailsTheJudgeOnTheTransitionOnly(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, admin, u := r.edition(t, "mail"), r.user(t, "admin", "admin"), r.user(t, "judge")
	id := r.rostered(t, u, h, false)

	for _, active := range []bool{true, true, false, true} {
		if err := r.setActive(t, admin, id, active); err != nil {
			t.Fatal(err)
		}
	}
	want := mail.JudgeApproved(mail.HackathonParams{To: "judge@gatech.edu", HackathonName: "Judge mail", Host: origin})
	sent := r.out.Sent()
	if len(sent) != 2 || sent[0].To != want.To || sent[0].Subject != want.Subject || sent[0].CTAURL != origin+"/judge" {
		t.Errorf("sent %+v", sent)
	}
}

func TestTheApprovalStandsWhenTheEmailFails(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, admin, u := r.edition(t, "mail-fails"), r.user(t, "admin", "admin"), r.user(t, "judge")
	id := r.rostered(t, u, h, false)
	r.out.Fail = func(mail.Email) error { return errors.New("550 mailbox full") }

	if err := r.setActive(t, admin, id, true); err != nil {
		t.Fatal(err)
	}
	var active bool
	r.scan(t, `SELECT is_active FROM judge WHERE id = $1`, id)(&active)
	if !active {
		t.Error("not approved")
	}
}

// seat is an open seat in a room for a member judge of the edition.
func (r *rig) seat(t *testing.T, user, hackathon string) string {
	t.Helper()
	var member, challenge, room, seat string
	r.scan(t, `INSERT INTO judging_judge (hackathon_id, kind, user_id, display_name) VALUES ($1, 'member', $2, 'Member') RETURNING id`, hackathon, user)(&member)
	r.scan(t, `INSERT INTO judging_challenge (hackathon_id, label) VALUES ($1, 'General') RETURNING id`, hackathon)(&challenge)
	r.scan(t, `INSERT INTO judging_room (hackathon_id, challenge_id, name) VALUES ($1, $2, 'Room') RETURNING id`, hackathon, challenge)(&room)
	r.scan(t, `INSERT INTO judging_presence (judge_id, room_id, hackathon_id) VALUES ($1, $2, $3) RETURNING id`, member, room, hackathon)(&seat)
	return seat
}

func (r *rig) seated(t *testing.T, seat string) bool {
	t.Helper()
	var left *time.Time
	r.scan(t, `SELECT left_at FROM judging_presence WHERE id = $1`, seat)(&left)
	return left == nil
}

func TestTakingApprovalAwayEndsTheCheckInAndTheSeatAndTheLogKeepsWhoseItWas(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, admin, u := r.edition(t, "deactivate"), r.user(t, "admin", "admin"), r.user(t, "judge")
	id := r.rostered(t, u, h, true)
	if _, err := r.setCheckedIn(t, admin, h, id, true); err != nil {
		t.Fatal(err)
	}
	seat := r.seat(t, u, h)
	var checkedInAt time.Time
	r.scan(t, `SELECT checked_in_at FROM judge WHERE id = $1`, id)(&checkedInAt)

	if err := r.setActive(t, admin, id, false); err != nil {
		t.Fatal(err)
	}
	var at *time.Time
	var by *string
	r.scan(t, `SELECT checked_in_at, checked_in_by_id FROM judge WHERE id = $1`, id)(&at, &by)
	if at != nil || by != nil || r.seated(t, seat) {
		t.Errorf("stamp %v by %v, seat still open: %v", at, by, r.seated(t, seat))
	}
	undone := r.audits(t, "judge.undoCheckIn", id)
	if len(undone) != 1 || undone[0]["reason"] != "deactivated" || undone[0]["previousCheckedInById"] != admin ||
		undone[0]["previousCheckedInAt"] != checkedInAt.UTC().Format(stamp) || undone[0]["hackathonId"] != h {
		t.Errorf("audit %v", undone)
	}

	// Approved again, they are seen at the desk again.
	if err := r.setActive(t, admin, id, true); err != nil {
		t.Fatal(err)
	}
	r.scan(t, `SELECT checked_in_at, checked_in_by_id FROM judge WHERE id = $1`, id)(&at, &by)
	if at != nil || by != nil {
		t.Errorf("the stamp came back: %v %v", at, by)
	}
}

func (r *rig) setCheckedIn(t *testing.T, caller, hackathon, judgeID string, in bool) (*queryv1.JudgeServiceSetCheckedInResponse, error) {
	t.Helper()
	res, err := r.as(caller).SetCheckedIn(t.Context(), connect.NewRequest(&queryv1.JudgeServiceSetCheckedInRequest{HackathonId: hackathon, JudgeId: judgeID, CheckedIn: in}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func TestAJudgeIsCheckedInByHandWithATrailOfWhoVouchedAndTheUndoKeepsIt(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, admin, u := r.edition(t, "desk"), r.user(t, "admin", "admin"), r.user(t, "judge")
	id := r.rostered(t, u, h, true)
	r.exec(t, `UPDATE judge SET name = 'Ada Judge' WHERE id = $1`, id)

	got, err := r.setCheckedIn(t, admin, h, id, true)
	if err != nil || !got.Success || got.Name != "Ada Judge" || !got.CheckedIn {
		t.Fatalf("check in: %v, %v", got, err)
	}
	var by *string
	var at time.Time
	r.scan(t, `SELECT checked_in_by_id, checked_in_at FROM judge WHERE id = $1`, id)(&by, &at)
	if by == nil || *by != admin {
		t.Errorf("checked in by %v", by)
	}
	if audit := r.audits(t, "judge.checkIn", id); len(audit) != 1 || audit[0]["method"] != "manual" || audit[0]["hackathonId"] != h {
		t.Errorf("audit %v", audit)
	}
	// A repeat keeps the first time.
	if _, err := r.setCheckedIn(t, admin, h, id, true); code(err) != connect.CodeAlreadyExists {
		t.Errorf("repeat: %v", err)
	}

	got, err = r.setCheckedIn(t, admin, h, id, false)
	if err != nil || got.CheckedIn || got.Name != "Ada Judge" {
		t.Fatalf("undo: %v, %v", got, err)
	}
	var cleared *time.Time
	r.scan(t, `SELECT checked_in_at FROM judge WHERE id = $1`, id)(&cleared)
	undone := r.audits(t, "judge.undoCheckIn", id)
	// The stamp is gone, so the log keeps whose check-in it was and when.
	if cleared != nil || len(undone) != 1 || undone[0]["previousCheckedInById"] != admin || undone[0]["previousCheckedInAt"] != at.UTC().Format(stamp) {
		t.Errorf("cleared %v, audit %v", cleared, undone)
	}
}

func TestUndoingACheckInThatWasNeverMadeIsAConflict(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, admin, u := r.edition(t, "undo-none"), r.user(t, "admin", "admin"), r.user(t, "suspended")
	id := r.rostered(t, u, h, false)
	if _, err := r.setCheckedIn(t, admin, h, id, false); code(err) != connect.CodeAlreadyExists {
		t.Errorf("undo: %v", err)
	}
}

func TestOnlyAnAdminChecksAJudgeInByHandAndOnlyAnApprovedOneForTheirOwnEdition(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, other, admin, u := r.edition(t, "desk-gate"), r.edition(t, "desk-other"), r.user(t, "admin", "admin"), r.user(t, "judge")
	id, scanner := r.rostered(t, u, h, true), r.user(t, "scanner", "volunteer")

	_, err := r.setCheckedIn(t, scanner, h, id, false)
	rpctest.Refused(t, "volunteer", err, connect.CodePermissionDenied, "Admin access required")

	_, err = r.setCheckedIn(t, admin, other, id, true)
	rpctest.Refused(t, "another edition", err, connect.CodeNotFound, "Judge not found for this hackathon.")

	suspended := r.rostered(t, r.user(t, "suspended"), h, false)
	_, err = r.setCheckedIn(t, admin, h, suspended, true)
	rpctest.Refused(t, "suspended", err, connect.CodePermissionDenied, "Judge suspended is not an approved judge for this hackathon.")
	var at *time.Time
	r.scan(t, `SELECT checked_in_at FROM judge WHERE id = $1`, suspended)(&at)
	if at != nil {
		t.Error("a suspended judge was checked in")
	}
}

func TestUndoingACheckInClosesTheJudgesSeat(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, admin, u := r.edition(t, "undo-seat"), r.user(t, "admin", "admin"), r.user(t, "judge")
	id := r.rostered(t, u, h, true)
	if _, err := r.setCheckedIn(t, admin, h, id, true); err != nil {
		t.Fatal(err)
	}
	seat := r.seat(t, u, h)

	if _, err := r.setCheckedIn(t, admin, h, id, false); err != nil {
		t.Fatal(err)
	}
	if r.seated(t, seat) {
		t.Error("the seat is still open")
	}
}

func TestAnAdminSetsTheInPersonAnswerAndClearsItBackToNotAsked(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, admin, u := r.edition(t, "attend-admin"), r.user(t, "admin", "admin"), r.user(t, "judge")
	id := r.rostered(t, u, h, true)
	set := func(who string, can *bool) (*queryv1.JudgeServiceSetCanAttendInPersonResponse, error) {
		res, err := r.as(who).SetCanAttendInPerson(t.Context(), connect.NewRequest(&queryv1.JudgeServiceSetCanAttendInPersonRequest{JudgeId: id, CanAttendInPerson: can}))
		if err != nil {
			return nil, err
		}
		return res.Msg, nil
	}
	var got *bool
	for _, want := range []*bool{ptr(false), nil, ptr(true)} {
		res, err := set(admin, want)
		if err != nil || !res.Success || (res.CanAttendInPerson == nil) != (want == nil) {
			t.Fatalf("set %v: %v, %v", want, res, err)
		}
		r.scan(t, `SELECT can_attend_in_person FROM judge WHERE id = $1`, id)(&got)
		if (got == nil) != (want == nil) || (got != nil && *got != *want) {
			t.Errorf("stored %v, want %v", got, want)
		}
	}
	// The setter is the organizers', not the judge's.
	if _, err := set(u, ptr(false)); code(err) != connect.CodePermissionDenied {
		t.Errorf("judge: %v", err)
	}
	r.scan(t, `SELECT can_attend_in_person FROM judge WHERE id = $1`, id)(&got)
	if got == nil || !*got {
		t.Errorf("a judge changed it: %v", got)
	}
	missing := &queryv1.JudgeServiceSetCanAttendInPersonRequest{JudgeId: "66666666-6666-4666-8666-666666666666"}
	if _, err := r.as(admin).SetCanAttendInPerson(t.Context(), connect.NewRequest(missing)); code(err) != connect.CodeNotFound {
		t.Errorf("missing: %v", err)
	}
}

func TestAJudgeWhoHasVotedCannotBeRemoved(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, root, u := r.edition(t, "votes"), r.user(t, "root", "super_admin"), r.user(t, "judge")
	id := r.rostered(t, u, h, true)
	r.exec(t, `INSERT INTO judging_project (hackathon_id, name, table_number) VALUES ($1, 'P', 1)`, h)
	r.exec(t, `INSERT INTO judge_vote (judge_id, project_id, score) SELECT $1, id, 5 FROM judging_project`, id)

	_, err := r.as(root).Remove(t.Context(), connect.NewRequest(&queryv1.JudgeServiceRemoveRequest{JudgeId: id}))
	rpctest.Refused(t, "remove", err, connect.CodeInvalidArgument, "This judge has already submitted votes and cannot be removed without discarding them.")
	if r.count(t, `SELECT count(*) FROM judge`) != 1 || r.count(t, `SELECT count(*) FROM judge_vote`) != 1 {
		t.Error("the judge or the votes went")
	}
}

func TestASuperAdminRemovesAJudge(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, root, u := r.edition(t, "remove"), r.user(t, "root", "super_admin"), r.user(t, "judge")
	id := r.rostered(t, u, h, true)
	res, err := r.as(root).Remove(t.Context(), connect.NewRequest(&queryv1.JudgeServiceRemoveRequest{JudgeId: id}))
	if err != nil || !res.Msg.Success || r.count(t, `SELECT count(*) FROM judge`) != 0 {
		t.Fatalf("remove: %v, %v", res, err)
	}
	// Removing what is gone is still a success, as it was.
	if _, err := r.as(root).Remove(t.Context(), connect.NewRequest(&queryv1.JudgeServiceRemoveRequest{JudgeId: id})); err != nil {
		t.Errorf("again: %v", err)
	}
}

func TestRemovingAJudgeTurnsIsJudgeOffOnTheirVeryNextRequest(t *testing.T) {
	t.Parallel()
	r := cached(t)
	h, root, u := r.edition(t, "forget"), r.user(t, "root", "super_admin"), r.user(t, "judge")
	id := r.rostered(t, u, h, true)
	isJudge := func() *queryv1.JudgeServiceIsJudgeResponse {
		res, err := r.as(u).IsJudge(t.Context(), connect.NewRequest(&queryv1.JudgeServiceIsJudgeRequest{HackathonId: &h}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg
	}
	if got := isJudge(); !got.IsJudge || got.GetJudgeId() != id {
		t.Fatalf("before: %+v", got)
	}
	// The sidebar's context is cached too.
	r.cache.Set(portalctx.Key(u), "kept", time.Minute)

	if _, err := r.as(root).Remove(t.Context(), connect.NewRequest(&queryv1.JudgeServiceRemoveRequest{JudgeId: id})); err != nil {
		t.Fatal(err)
	}
	if got := isJudge(); got.IsJudge || got.JudgeId != nil {
		t.Errorf("after: %+v", got)
	}
	if _, kept := cache.Get[string](r.cache, portalctx.Key(u)); kept {
		t.Error("the portal context outlived the judge")
	}
}

func TestDeactivatingAJudgeTakesTheJudgeRoleBackAndReactivatingGivesItAgain(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, admin, u := r.edition(t, "deact"), r.user(t, "admin", "admin"), r.user(t, "judge")
	id := r.rostered(t, u, h, true)
	r.link(t, u, h)
	r.holds(t, u, discord.Metadata{Judge: 1})

	if err := r.setActive(t, admin, id, false); err != nil {
		t.Fatal(err)
	}
	r.holds(t, u, discord.ZeroMetadata)
	if err := r.setActive(t, admin, id, true); err != nil {
		t.Fatal(err)
	}
	r.holds(t, u, discord.Metadata{Judge: 1})
}

func TestRemovingAJudgeTakesTheRoleBack(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, root, u := r.edition(t, "rmjudge"), r.user(t, "root", "super_admin"), r.user(t, "judge")
	id := r.rostered(t, u, h, true)
	r.link(t, u, h)
	if _, err := r.as(root).Remove(t.Context(), connect.NewRequest(&queryv1.JudgeServiceRemoveRequest{JudgeId: id})); err != nil {
		t.Fatal(err)
	}
	r.holds(t, u, discord.ZeroMetadata)
}

func TestAddingAJudgeGivesTheRoleToSomeoneAlreadyLinked(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, admin, u := r.edition(t, "add-discord"), r.user(t, "admin", "admin"), r.user(t, "linked")
	// A volunteer role is what lets them link before they are a judge.
	r.exec(t, `INSERT INTO admin (user_id, role) VALUES ($1, 'volunteer')`, u)
	r.link(t, u, h)
	r.holds(t, u, discord.Metadata{Volunteer: 1})

	if _, err := r.as(admin).Create(t.Context(), connect.NewRequest(&queryv1.JudgeServiceCreateRequest{UserId: &u, HackathonId: h})); err != nil {
		t.Fatal(err)
	}
	r.holds(t, u, discord.Metadata{Judge: 1, Volunteer: 1})
}

func TestTheInterestListIsForStaffAndCarriesTheRealCount(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin, plain := r.user(t, "admin", "admin"), r.user(t, "plain")
	list := func(who string) (*queryv1.JudgeServiceInterestListResponse, error) {
		res, err := r.as(who).InterestList(t.Context(), connect.NewRequest(&queryv1.JudgeServiceInterestListRequest{}))
		if err != nil {
			return nil, err
		}
		return res.Msg, nil
	}

	if _, err := list(""); code(err) != connect.CodeUnauthenticated {
		t.Errorf("signed out: %v", err)
	}
	if _, err := list(plain); code(err) != connect.CodePermissionDenied {
		t.Errorf("non-admin: %v", err)
	}
	if _, err := list(r.user(t, "interest-bug", "bug_tester")); code(err) != connect.CodePermissionDenied {
		t.Errorf("bug tester: %v", err)
	}
	if got, err := list(admin); err != nil || got.Total != 0 || len(got.Rows) != 0 {
		t.Errorf("empty: %v, %v", got, err)
	}

	r.exec(t, `INSERT INTO judge_interest (edition, name, email, company, title, created_at) VALUES ('hacklytics-2027', 'Old', 'old@b.co', 'C', 'Principal', now() - interval '1 day'), ('hacklytics-2027', 'New', 'new@b.co', 'C', NULL, now())`)
	got, err := list(admin)
	if err != nil || got.Total != 2 || len(got.Rows) != 2 || got.Rows[0].Name != "New" || got.Rows[1].GetTitle() != "Principal" || got.Rows[0].Title != nil {
		t.Errorf("rows: %v, %v", got, err)
	}

	// `total` is the real count and `rows` is capped.
	r.exec(t, `INSERT INTO judge_interest (edition, name, email, company) SELECT 'hacklytics-2027', 'n', 'n' || i || '@b.co', 'C' FROM generate_series(1, 2100) i`)
	got, err = list(admin)
	if err != nil || got.Total != 2102 || len(got.Rows) != 2000 {
		t.Errorf("capped: total %d, %d rows, %v", got.GetTotal(), len(got.GetRows()), err)
	}
}

func TestABugTesterCannotReadTheRosterWhosePhonesAndDietsItHolds(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	bug := r.user(t, "roster-bug", "bug_tester")
	_, err := r.as(bug).List(t.Context(), connect.NewRequest(&queryv1.JudgeServiceListRequest{}))
	if code(err) != connect.CodePermissionDenied {
		t.Errorf("bug tester list: %v", err)
	}
}
