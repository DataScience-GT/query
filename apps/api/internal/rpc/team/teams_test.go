// ports: packages/api/src/.internal-tests/participant-edge.test.ts (3. Roster changes during the freeze, 4. Registration status gates team actions, 5. Concurrent team mutations, 10. Post-mutation freshness, 13. A live solo submission blocks team formation), packages/api/src/.internal-tests/hackathon-flow.test.ts (6. Joining a team), packages/api/src/.internal-tests/routers.test.ts (7. Hackathon Teams, team.setOpen), packages/api/src/.internal-tests/hackathon-admin-edge.test.ts (Hackathon bans)
package team_test

import (
	"strings"
	"sync"
	"testing"

	"connectrpc.com/connect"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/rpctest"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/team"
)

func TestCreateTeamMakesTheCallerCaptainAndSeatsThem(t *testing.T) {
	t.Parallel()
	h := newHacking(t, 20*hour)
	h.register(t, h.edition, "ada", "approved")
	res, err := h.create(t, "ada", h.edition, "Data Wranglers")
	if err != nil {
		t.Fatal(err)
	}
	if res.Name != "Data Wranglers" || res.CaptainId != "ada" || res.MaxMembers != 4 || !res.IsOpen || res.HackathonId != h.edition || res.CreatedAt == nil {
		t.Errorf("got %v", res)
	}
	if got := query[string](t, h.rig, `SELECT team_id FROM hackathon_participant WHERE user_id = 'ada'`); got != res.Id {
		t.Errorf("ada sits on %s, want %s", got, res.Id)
	}
}

func TestCreateTeamTakesItsSizeAndDescriptionFromTheRequest(t *testing.T) {
	t.Parallel()
	h := newHacking(t, 20*hour)
	h.register(t, h.edition, "ada", "approved")
	res, err := h.as("ada").CreateTeam(t.Context(), connect.NewRequest(&queryv1.TeamServiceCreateTeamRequest{
		HackathonId: h.edition, Name: "Pair", Description: new("Two of us"), MaxMembers: new(int32(2)),
	}))
	if err != nil {
		t.Fatal(err)
	}
	if res.Msg.MaxMembers != 2 || res.Msg.GetDescription() != "Two of us" {
		t.Errorf("got %v", res.Msg)
	}
}

func TestCreateTeamChecksItsInput(t *testing.T) {
	t.Parallel()
	h := newHacking(t, 20*hour)
	h.register(t, h.edition, "ada", "approved")
	create := func(req *queryv1.TeamServiceCreateTeamRequest) error {
		_, err := h.as("ada").CreateTeam(t.Context(), connect.NewRequest(req))
		return err
	}
	invalid(t, "no name", create(&queryv1.TeamServiceCreateTeamRequest{HackathonId: h.edition}), "Team name is required")
	if connect.CodeOf(create(&queryv1.TeamServiceCreateTeamRequest{HackathonId: h.edition, Name: strings.Repeat("n", 101)})) != connect.CodeInvalidArgument {
		t.Error("a 101 character name was accepted")
	}
	if connect.CodeOf(create(&queryv1.TeamServiceCreateTeamRequest{HackathonId: h.edition, Name: "x", Description: new(strings.Repeat("d", 501))})) != connect.CodeInvalidArgument {
		t.Error("a 501 character description was accepted")
	}
	for _, size := range []int32{5, 1, 0} {
		if connect.CodeOf(create(&queryv1.TeamServiceCreateTeamRequest{HackathonId: h.edition, Name: "x", MaxMembers: new(size)})) != connect.CodeInvalidArgument {
			t.Errorf("a team of %d was accepted", size)
		}
	}
	invalid(t, "bad edition", create(&queryv1.TeamServiceCreateTeamRequest{HackathonId: "nope", Name: "x"}), "Invalid hackathon ID")
}

func TestCreateTeamRefusesWhoIsNotRegisteredOrAlreadyOnATeam(t *testing.T) {
	t.Parallel()
	h := newHacking(t, 20*hour)
	h.user(t, "stranger")
	_, err := h.create(t, "stranger", h.edition, "x")
	rpctest.Refused(t, "unregistered", err, connect.CodeNotFound, "You are not registered for this hackathon.")
	_, err = h.create(t, "captain", h.edition, "second")
	rpctest.Refused(t, "on a team", err, connect.CodeAlreadyExists, "You are already in a team for this hackathon.")
	_, err = h.as("").CreateTeam(t.Context(), connect.NewRequest(&queryv1.TeamServiceCreateTeamRequest{HackathonId: h.edition, Name: "x"}))
	rpctest.Refused(t, "signed out", err, connect.CodeUnauthenticated, "Not authenticated")
}

// Both clicks read team_id = null and both insert a team; what stops the orphan,
// a team with a captain who is not in it, still listed and still accepting joins,
// is that the seat claim is "where team_id is null", so the loser matches no row and
// takes its own insert down with the transaction.
func TestAParticipantWhoDoubleClicksCreateMakesOneTeam(t *testing.T) {
	t.Parallel()
	h := newHacking(t, 20*hour)
	h.register(t, h.edition, "ada", "approved")
	var wg sync.WaitGroup
	errs := make([]error, 4)
	for i := range errs {
		wg.Go(func() { _, errs[i] = h.create(t, "ada", h.edition, "meow") })
	}
	wg.Wait()
	if n := query[int](t, h.rig, `SELECT count(*) FROM hackathon_team WHERE name = 'meow'`); n != 1 {
		t.Errorf("%d teams were made, want 1", n)
	}
	var won int
	for _, err := range errs {
		if err == nil {
			won++
			continue
		}
		if connect.CodeOf(err) != connect.CodeAlreadyExists || !strings.Contains(err.Error(), "already in a team") {
			t.Errorf("the loser got %v", err)
		}
	}
	if won != 1 {
		t.Errorf("%d clicks won, want 1", won)
	}
}

func TestJoinTeamTakesASeatOnATeamWithRoom(t *testing.T) {
	t.Parallel()
	h := newHacking(t, 20*hour)
	seat := h.register(t, h.edition, "ada", "approved")
	if err := h.join(t, "ada", h.edition, h.team); err != nil {
		t.Fatal(err)
	}
	if got := query[string](t, h.rig, `SELECT team_id FROM hackathon_participant WHERE id = $1`, seat); got != h.team {
		t.Errorf("ada sits on %s, want %s", got, h.team)
	}
}

func TestJoinTeamRefusesWhatItShould(t *testing.T) {
	t.Parallel()
	h := newHacking(t, 20*hour)
	h.register(t, h.edition, "ada", "approved")
	h.user(t, "stranger")
	other := h.register(t, h.edition, "grace", "approved")
	h.seat(t, other, h.team)
	elsewhere := h.otherEditionTeam(t)
	tests := []struct {
		name, caller, edition, team string
		code                        connect.Code
		message                     string
	}{
		{"an unregistered user", "stranger", h.edition, h.team, connect.CodeNotFound, "You are not registered for this hackathon."},
		{"someone already on a team", "grace", h.edition, h.team, connect.CodeAlreadyExists, "You are already in a team."},
		{"a team that does not exist", "ada", h.edition, "11111111-1111-4111-8111-111111111111", connect.CodeNotFound, "Team not found."},
		{"another edition's team", "ada", h.edition, elsewhere, connect.CodeNotFound, "Team not found."},
	}
	for _, tc := range tests {
		rpctest.Refused(t, tc.name, h.join(t, tc.caller, tc.edition, tc.team), tc.code, tc.message)
	}
	invalid(t, "bad team id", h.join(t, "ada", h.edition, "nope"), "Invalid team ID")
}

// otherEditionTeam is a team of another edition, led by its own captain.
func (h hacking) otherEditionTeam(t *testing.T) string {
	t.Helper()
	h.user(t, "elsewhere-captain")
	return h.rig.team(t, h.edition2(t), "Elsewhere", "elsewhere-captain")
}

func (h hacking) edition2(t *testing.T) string {
	t.Helper()
	return h.rig.edition(t, "Elsewhere", 20*hour)
}

func TestJoinTeamRefusesAClosedTeamAndAFullOne(t *testing.T) {
	t.Parallel()
	h := newHacking(t, 20*hour)
	h.register(t, h.edition, "ada", "approved")
	h.exec(t, `UPDATE hackathon_team SET is_open = false WHERE id = $1`, h.team)
	rpctest.Refused(t, "closed", h.join(t, "ada", h.edition, h.team), connect.CodePermissionDenied, "This team is closed.")

	h.exec(t, `UPDATE hackathon_team SET is_open = true WHERE id = $1`, h.team)
	for _, id := range []string{"m2", "m3", "m4"} {
		h.seat(t, h.register(t, h.edition, id, "approved"), h.team)
	}
	rpctest.Refused(t, "full", h.join(t, "ada", h.edition, h.team), connect.CodePermissionDenied, "This team is full.")
	// A smaller team fills at its own size.
	h.exec(t, `UPDATE hackathon_team SET max_members = 5 WHERE id = $1`, h.team)
	if err := h.join(t, "ada", h.edition, h.team); err != nil {
		t.Errorf("a team of 5 with 4 in it: %v", err)
	}
}

// Roster size is the participant rows pointing at the team, taken under the team
// row lock, so the second joiner waits for the first to commit and then counts the
// first one's row.
func TestOnlyOneOfTwoJoinsTakesTheLastFreeSeat(t *testing.T) {
	t.Parallel()
	h := newHacking(t, 20*hour)
	for _, id := range []string{"m2", "m3"} {
		h.seat(t, h.register(t, h.edition, id, "approved"), h.team)
	}
	h.register(t, h.edition, "a", "approved")
	h.register(t, h.edition, "b", "approved")
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, who := range []string{"a", "b"} {
		wg.Go(func() { errs[i] = h.join(t, who, h.edition, h.team) })
	}
	wg.Wait()
	if (errs[0] == nil) == (errs[1] == nil) {
		t.Fatalf("got %v and %v, want exactly one to win", errs[0], errs[1])
	}
	if n := query[int](t, h.rig, `SELECT count(*) FROM hackathon_participant WHERE team_id = $1`, h.team); n != 4 {
		t.Errorf("the team holds %d, want 4", n)
	}
	loser := errs[0]
	if loser == nil {
		loser = errs[1]
	}
	rpctest.Refused(t, "the loser", loser, connect.CodePermissionDenied, "This team is full.")
}

// Registration is an application, not admission. Every participant is created
// pending, and pending used to pass, so teams formed and projects were submitted
// with no review having happened.
func TestOnlyAdmittedApplicantsFormTeams(t *testing.T) {
	t.Parallel()
	h := newHacking(t, 20*hour)
	tests := []struct{ status, message string }{
		{"rejected", "Your registration for this hackathon is rejected."},
		{"waitlisted", "Your registration for this hackathon is waitlisted."},
		{"pending", "Your registration is still being reviewed. You can form a team once you have been accepted."},
	}
	for _, tc := range tests {
		user := "u-" + tc.status
		h.register(t, h.edition, user, tc.status)
		_, err := h.create(t, user, h.edition, "meow")
		rpctest.Refused(t, tc.status+" creating", err, connect.CodePermissionDenied, tc.message)
		rpctest.Refused(t, tc.status+" joining", h.join(t, user, h.edition, h.team), connect.CodePermissionDenied, tc.message)
	}
	h.register(t, h.edition, "admitted", "approved")
	if _, err := h.create(t, "admitted", h.edition, "meow"); err != nil {
		t.Error(err)
	}
}

func TestLeaveTeamGivesUpTheSeatAndASecondLeaveIsRefused(t *testing.T) {
	t.Parallel()
	h := newHacking(t, 20*hour)
	h.seat(t, h.register(t, h.edition, "mate", "approved"), h.team)
	res, err := h.leave(t, "mate", h.edition)
	if err != nil || !res.Success || res.Message != nil {
		t.Fatalf("got %v, %v", res, err)
	}
	if n := query[int](t, h.rig, `SELECT count(*) FROM hackathon_participant WHERE user_id = 'mate' AND team_id IS NULL`); n != 1 {
		t.Error("mate still has a seat")
	}
	_, err = h.leave(t, "mate", h.edition)
	rpctest.Refused(t, "second leave", err, connect.CodeNotFound, "You are not in a team.")
}

func TestACaptainWhoIsAloneLeavesByDisbanding(t *testing.T) {
	t.Parallel()
	h := newHacking(t, 20*hour)
	res, err := h.leave(t, "captain", h.edition)
	if err != nil || !res.Success || res.GetMessage() != "Team disbanded." {
		t.Fatalf("got %v, %v", res, err)
	}
	if n := query[int](t, h.rig, `SELECT count(*) FROM hackathon_team WHERE id = $1`, h.team); n != 0 {
		t.Error("the team is still there")
	}
	if n := query[int](t, h.rig, `SELECT count(*) FROM hackathon_participant WHERE user_id = 'captain' AND team_id IS NULL`); n != 1 {
		t.Error("the captain still has a seat")
	}
}

// There is no ownership transfer, and telling a stuck captain to do something the
// product cannot do leaves them no move.
func TestACaptainCannotLeaveATeamThatStillHasOtherMembers(t *testing.T) {
	t.Parallel()
	h := newHacking(t, 20*hour)
	h.seat(t, h.register(t, h.edition, "mate", "approved"), h.team)
	_, err := h.leave(t, "captain", h.edition)
	rpctest.Refused(t, "captain", err, connect.CodePermissionDenied, "The captain cannot leave a team that still has other members. Disband the team, or ask a teammate to leave first.")
}

// Disbanding takes the team's project with it, so a submission has to be withdrawn
// deliberately, not as a side effect. That has to be something they can do:
// otherwise both flows are dead ends.
func TestASubmittedProjectMustBeWithdrawnBeforeTheTeamGoes(t *testing.T) {
	t.Parallel()
	h := newHacking(t, 20*hour)
	if _, err := h.submit(t, "captain", entry(h.edition)); err != nil {
		t.Fatal(err)
	}
	_, err := h.leave(t, "captain", h.edition)
	rpctest.Refused(t, "leave", err, connect.CodePermissionDenied, "Your team has a submitted project. It must be withdrawn before you can leave.")
	rpctest.Refused(t, "disband", h.disband(t, "captain", h.edition, h.team), connect.CodePermissionDenied, "Your team has a submitted project. It must be withdrawn before you can disband the team.")
	if n := query[int](t, h.rig, `SELECT count(*) FROM hackathon_project WHERE team_id = $1`, h.team); n != 1 {
		t.Error("the submitted project was deleted")
	}

	if err := h.withdraw(t, "captain", h.edition); err != nil {
		t.Fatal(err)
	}
	if err := h.disband(t, "captain", h.edition, h.team); err != nil {
		t.Fatal(err)
	}
	// The draft goes with the team, and every seat is free.
	if n := query[int](t, h.rig, `SELECT (SELECT count(*) FROM hackathon_team) + (SELECT count(*) FROM hackathon_project) + (SELECT count(*) FROM hackathon_participant WHERE team_id IS NOT NULL)`); n != 0 {
		t.Errorf("%d rows are left", n)
	}
}

func TestDisbandTeamIsForTheCaptainOnly(t *testing.T) {
	t.Parallel()
	h := newHacking(t, 20*hour)
	h.seat(t, h.register(t, h.edition, "mate", "approved"), h.team)
	rpctest.Refused(t, "mate", h.disband(t, "mate", h.edition, h.team), connect.CodePermissionDenied, "Only the captain can disband the team.")
	rpctest.Refused(t, "missing", h.disband(t, "captain", h.edition, "11111111-1111-4111-8111-111111111111"), connect.CodeNotFound, "Team not found.")
	if err := h.disband(t, "captain", h.edition, h.team); err != nil {
		t.Fatal(err)
	}
	if n := query[int](t, h.rig, `SELECT count(*) FROM hackathon_participant WHERE team_id IS NOT NULL`); n != 0 {
		t.Error("a member kept a seat on the deleted team")
	}
}

// joinTeam refuses a closed team, so the flag decides who can get in.
func TestSetOpenRefusesAnyoneButTheCaptain(t *testing.T) {
	t.Parallel()
	h := newHacking(t, 20*hour)
	h.register(t, h.edition, "member", "approved")
	rpctest.Refused(t, "member", h.setOpen(t, "member", h.edition, h.team, false), connect.CodePermissionDenied, "Only the captain can open or close the team.")
	rpctest.Refused(t, "missing", h.setOpen(t, "captain", h.edition, "11111111-1111-4111-8111-111111111111", false), connect.CodeNotFound, "Team not found.")
	if !query[bool](t, h.rig, `SELECT is_open FROM hackathon_team WHERE id = $1`, h.team) {
		t.Error("the team was closed")
	}
}

func TestSetOpenLetsTheCaptainCloseTheTeamAndDropsTheCachedRoster(t *testing.T) {
	t.Parallel()
	h := newHacking(t, 20*hour)
	key := "hackathon:" + h.edition + ":teams"
	h.cache.Set(key, []string{"stale"}, 60*hour)
	if err := h.setOpen(t, "captain", h.edition, h.team, false); err != nil {
		t.Fatal(err)
	}
	if _, ok := h.cacheHas(key); ok {
		t.Error("the cached roster list is still there")
	}
	if query[bool](t, h.rig, `SELECT is_open FROM hackathon_team WHERE id = $1`, h.team) {
		t.Error("the team is still open")
	}
	h.register(t, h.edition, "ada", "approved")
	rpctest.Refused(t, "joining a closed team", h.join(t, "ada", h.edition, h.team), connect.CodePermissionDenied, "This team is closed.")
	if err := h.setOpen(t, "captain", h.edition, h.team, true); err != nil {
		t.Fatal(err)
	}
	if err := h.join(t, "ada", h.edition, h.team); err != nil {
		t.Error(err)
	}
}

// Joining a team after submitting solo orphans the solo row: ownProject then
// resolves to the team's entry, so the solo one stays submitted, stays in the
// gallery, and is promoted into judging with nobody able to withdraw it.
func TestALiveSoloSubmissionBlocksTeamFormation(t *testing.T) {
	t.Parallel()
	h := newHacking(t, 20*hour)
	solo := h.register(t, h.edition, "solo", "checked_in")
	h.exec(t, `INSERT INTO hackathon_project (hackathon_id, submitted_by_id, name, description, status) VALUES ($1, $2, 'Solo', 'a description', 'submitted')`, h.edition, solo)
	const message = "You already have a solo project submitted. Ask an organizer to withdraw it before you join a team."
	_, err := h.create(t, "solo", h.edition, "meow")
	rpctest.Refused(t, "create", err, connect.CodeAlreadyExists, message)
	rpctest.Refused(t, "join", h.join(t, "solo", h.edition, h.team), connect.CodeAlreadyExists, message)
	if n := query[int](t, h.rig, `SELECT count(*) FROM hackathon_team WHERE name = 'meow'`); n != 0 {
		t.Errorf("%d teams were written", n)
	}

	// Once withdrawn back to draft they may join; so may someone who never submitted.
	if err := h.withdraw(t, "solo", h.edition); err != nil {
		t.Fatal(err)
	}
	if err := h.join(t, "solo", h.edition, h.team); err != nil {
		t.Errorf("after withdrawing: %v", err)
	}
	h.register(t, h.edition, "never", "approved")
	if err := h.join(t, "never", h.edition, h.team); err != nil {
		t.Errorf("never submitted: %v", err)
	}
}

// A person banned from hackathons cannot take part, and can still undo what they
// already did.
func TestABannedPersonCannotFormTeamsButCanStillLeaveOne(t *testing.T) {
	t.Parallel()
	h := newHacking(t, 20*hour)
	h.register(t, h.edition, "banned", "approved")
	h.register(t, h.edition, "mate", "approved")
	h.seat(t, query[string](t, h.rig, `SELECT id FROM hackathon_participant WHERE user_id = 'mate'`), h.team)
	h.exec(t, `INSERT INTO hackathon_ban (email, reason) VALUES ('banned@gatech.edu', 'test')`)
	const message = "You can't take part in Hacklytics events. If you think this is a mistake, email hello@hacklytics.io."
	_, err := h.create(t, "banned", h.edition, "x")
	rpctest.Refused(t, "create", err, connect.CodePermissionDenied, message)
	rpctest.Refused(t, "join", h.join(t, "banned", h.edition, h.team), connect.CodePermissionDenied, message)
	_, err = h.submit(t, "banned", entry(h.edition))
	rpctest.Refused(t, "submit", err, connect.CodePermissionDenied, message)

	// Banned after joining: the way out stays open.
	h.exec(t, `INSERT INTO hackathon_ban (email, reason) VALUES ('mate@gatech.edu', 'test')`)
	if _, err := h.leave(t, "mate", h.edition); err != nil {
		t.Errorf("a banned member could not leave: %v", err)
	}
}

// Membership is embedded in the public roster and in each participant's
// registration list, and the tab refetches straight after. None of these mutations
// was in the TypeScript map's namespace, so the fallback swept team:* and left the
// cached state serving the pre-join page.
func TestATeamChangeEvictsTheRosterAndTheRegistrationsItChanged(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(h hacking) error{
		"join": func(h hacking) error { return h.join(t, "ada", h.edition, h.team) },
		"create": func(h hacking) error {
			_, err := h.create(t, "ada", h.edition, "new")
			return err
		},
		"leave": func(h hacking) error {
			h.seat(t, query[string](t, h.rig, `SELECT id FROM hackathon_participant WHERE user_id = 'ada'`), h.team)
			_, err := h.leave(t, "ada", h.edition)
			return err
		},
		"disband": func(h hacking) error { return h.disband(t, "captain", h.edition, h.team) },
	} {
		h := newHacking(t, 20*hour)
		h.register(t, h.edition, "ada", "approved")
		keys := []string{"hackathon:registrations:ada", "hackathon:" + h.edition + ":participants", "hackathon:" + h.edition + ":teams"}
		for _, k := range keys {
			h.cache.Set(k, []int{1}, 60*hour)
		}
		h.cache.Set("hackathon:"+h.edition+":projects", []int{1}, 60*hour)
		if err := change(h); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for _, k := range keys {
			if _, ok := h.cacheHas(k); ok {
				t.Errorf("%s left %s cached", name, k)
			}
		}
		// What the change did not touch stays.
		if _, ok := h.cacheHas("hackathon:" + h.edition + ":projects"); !ok {
			t.Errorf("%s evicted the project gallery", name)
		}
	}
}

func TestLeaveTeamAndWithdrawProjectMayNotBeCalledSignedOut(t *testing.T) {
	t.Parallel()
	h := newHacking(t, 20*hour)
	_, err := h.leave(t, "", h.edition)
	rpctest.Refused(t, "leave", err, connect.CodeUnauthenticated, "Not authenticated")
	rpctest.Refused(t, "withdraw", h.withdraw(t, "", h.edition), connect.CodeUnauthenticated, "Not authenticated")
}

// A rejected captain's team is kept when deleting it would take a draft with it.
func TestATeamKeptForItsDraftIsNotListedAndItsOldCaptainIsRefused(t *testing.T) {
	t.Parallel()
	h := newHacking(t, 20*hour)
	h.exec(t, `INSERT INTO hackathon_project (hackathon_id, team_id, submitted_by_id, name, description, status) VALUES ($1, $2, $3, 'Draft', 'a description', 'draft')`, h.edition, h.team, h.captainSeat)
	h.exec(t, `UPDATE hackathon_participant SET registration_status = 'rejected' WHERE id = $1`, h.captainSeat)
	if _, err := team.ReleaseRejected(t.Context(), dbq.New(h.pool), []string{h.captainSeat}, h.now); err != nil {
		t.Fatal(err)
	}

	if teams, err := h.list(t, "captain", h.edition); err != nil || len(teams) != 0 {
		t.Errorf("listed %v, %v", teams, err)
	}
	_, err := h.as("captain").DisbandTeam(t.Context(), connect.NewRequest(&queryv1.TeamServiceDisbandTeamRequest{HackathonId: h.edition, TeamId: h.team}))
	rpctest.Refused(t, "disband", err, connect.CodePermissionDenied, "Only the captain can disband the team.")
	if n := query[int](t, h.rig, `SELECT count(*) FROM hackathon_project WHERE team_id = $1`, h.team); n != 1 {
		t.Error("the draft is gone")
	}
}
