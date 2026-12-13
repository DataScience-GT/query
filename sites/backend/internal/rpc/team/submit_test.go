// ports: packages/api/src/.internal-tests/participant-edge.test.ts (1. Project submission ownership, 4. Registration status gates team actions, 14. Withdrawal tracks the submission window), packages/api/src/.internal-tests/hackathon-flow.test.ts (7. Project submission window), packages/api/src/.internal-tests/routers.test.ts (7. Hackathon Teams, Judge and Project Submission Restrictions)
package team_test

import (
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/rpctest"
)

func TestSubmitProjectFilesTheTeamsProjectAndMarksTheCaptainSubmitted(t *testing.T) {
	t.Parallel()
	h := newHacking(t, 20*hour)
	req := entry(h.edition)
	req.Technologies, req.Tracks, req.Challenges = []string{"Go", "SQL"}, []string{"Health"}, []string{"Best Data"}
	req.IsCreateX, req.GithubUrl, req.DemoUrl, req.VideoUrl = ptr(true), ptr("https://github.com/team/repo"), ptr("https://demo.example"), ptr("")
	got, err := h.submit(t, "captain", req)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "Flood Risk Mapper" || got.Status != "submitted" || got.GetTeamId() != h.team || got.SubmittedAt == nil || !got.GetIsCreateX() ||
		!slices.Equal(got.Technologies, []string{"Go", "SQL"}) || got.GetGithubUrl() != "https://github.com/team/repo" || got.GetDemoUrl() != "https://demo.example" || got.VideoUrl != nil {
		t.Errorf("got %v", got)
	}
	if !query[bool](t, h.rig, `SELECT has_submitted_project FROM hackathon_participant WHERE id = $1`, h.captainSeat) {
		t.Error("the captain is not marked submitted")
	}
	if by := query[string](t, h.rig, `SELECT submitted_by_id FROM hackathon_project WHERE id = $1`, got.Id); by != h.captainSeat {
		t.Errorf("filed by %s, want the captain's participant %s", by, h.captainSeat)
	}
}

// A project that has been inserted is findable afterwards, so a resubmit updates
// the row the first submit created rather than filing a second.
func TestSubmitProjectUpdatesTheExistingProjectInsteadOfFilingADuplicate(t *testing.T) {
	t.Parallel()
	h := newHacking(t, 20*hour)
	first, err := h.submit(t, "captain", entry(h.edition))
	if err != nil {
		t.Fatal(err)
	}
	renamed := entry(h.edition)
	renamed.Name = "  Renamed  "
	second, err := h.submit(t, "captain", renamed)
	if err != nil {
		t.Fatal(err)
	}
	if second.Id != first.Id || second.Name != "Renamed" {
		t.Errorf("first %v, second %v", first, second)
	}
	if n := query[int](t, h.rig, `SELECT count(*) FROM hackathon_project`); n != 1 {
		t.Errorf("%d projects, want 1", n)
	}
}

// Only ever forward. Writing "submitted" unconditionally let a team editing a demo
// link after promotion knock their project out of "judging", which re-opened the
// withdraw guard and let them withdraw a project judges were scoring.
func TestAResubmitNeverMovesAProjectBackOutOfJudging(t *testing.T) {
	t.Parallel()
	h := newHacking(t, 20*hour)
	first, _ := h.submit(t, "captain", entry(h.edition))
	for _, status := range []string{"judging", "winner"} {
		h.exec(t, `UPDATE hackathon_project SET status = $2 WHERE id = $1`, first.Id, status)
		got, err := h.submit(t, "captain", entry(h.edition))
		if err != nil {
			t.Fatal(err)
		}
		if got.Status != status {
			t.Errorf("a %s project came back as %s", status, got.Status)
		}
	}
}

// A link left empty on a resubmit leaves the stored one as it was: the TypeScript
// update wrote undefined, which drizzle leaves out.
func TestAResubmitWithNoLinkKeepsTheLinkAlreadyFiled(t *testing.T) {
	t.Parallel()
	h := newHacking(t, 20*hour)
	req := entry(h.edition)
	req.DemoUrl = ptr("https://demo.example")
	if _, err := h.submit(t, "captain", req); err != nil {
		t.Fatal(err)
	}
	req = entry(h.edition)
	req.DemoUrl, req.GithubUrl = ptr(""), ptr("https://github.com/a/b")
	got, err := h.submit(t, "captain", req)
	if err != nil {
		t.Fatal(err)
	}
	if got.GetDemoUrl() != "https://demo.example" || got.GetGithubUrl() != "https://github.com/a/b" {
		t.Errorf("got demo %v, github %v", got.DemoUrl, got.GithubUrl)
	}
}

// Promotion into judging matches these strings to challenges by label, so only what
// this edition offers is kept. They are dropped, not refused: the form pre-fills a
// saved project's tracks but only shows current ones.
func TestSubmitProjectKeepsOnlyTheTracksAndChallengesTheEditionOffers(t *testing.T) {
	t.Parallel()
	h := newHacking(t, 20*hour)
	req := entry(h.edition)
	req.Tracks, req.Challenges = []string{"Health", "Retired Track", "Climate"}, []string{"Removed Challenge", "Best Data"}
	got, err := h.submit(t, "captain", req)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.Tracks, []string{"Health", "Climate"}) || !slices.Equal(got.Challenges, []string{"Best Data"}) {
		t.Errorf("tracks %q, challenges %q", got.Tracks, got.Challenges)
	}
	// An edition that offers nothing keeps what was picked.
	h.exec(t, `UPDATE hackathon SET tracks = '{}', challenges = NULL WHERE id = $1`, h.edition)
	got, err = h.submit(t, "captain", req)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Tracks) != 3 || len(got.Challenges) != 2 {
		t.Errorf("tracks %q, challenges %q", got.Tracks, got.Challenges)
	}
}

func TestASoloHackerSubmitsAndResubmitsTheirOwnEntry(t *testing.T) {
	t.Parallel()
	h := newHacking(t, 20*hour)
	seat := h.register(t, h.edition, "solo", "checked_in")
	first, err := h.submit(t, "solo", entry(h.edition))
	if err != nil {
		t.Fatal(err)
	}
	if first.TeamId != nil || query[string](t, h.rig, `SELECT submitted_by_id FROM hackathon_project WHERE id = $1`, first.Id) != seat {
		t.Errorf("got %v", first)
	}
	second, err := h.submit(t, "solo", entry(h.edition))
	if err != nil || second.Id != first.Id {
		t.Errorf("resubmit got %v, %v", second, err)
	}
	if n := query[int](t, h.rig, `SELECT count(*) FROM hackathon_project`); n != 1 {
		t.Errorf("%d projects, want 1", n)
	}
}

// A double click files the project once: two first submissions racing hit the
// unique index.
func TestADoubleClickedFirstSubmissionFilesOneProject(t *testing.T) {
	t.Parallel()
	h := newHacking(t, 20*hour)
	var wg sync.WaitGroup
	errs := make([]error, 4)
	for i := range errs {
		wg.Go(func() { _, errs[i] = h.submit(t, "captain", entry(h.edition)) })
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			rpctest.Refused(t, "the loser", err, connect.CodeAlreadyExists, "Your project was already submitted. Refresh to edit it.")
		}
	}
	if n := query[int](t, h.rig, `SELECT count(*) FROM hackathon_project`); n != 1 {
		t.Errorf("%d projects, want 1", n)
	}
}

// BUG in TypeScript, fixed there: captain ownership was only enforced when teamId
// was sent. Without it, a team member who is not the captain filed for the team.
func TestSubmitProjectRefusesATeamMemberWhoIsNotTheCaptain(t *testing.T) {
	t.Parallel()
	h := newHacking(t, 20*hour)
	h.seat(t, h.register(t, h.edition, "mate", "checked_in"), h.team)
	_, err := h.submit(t, "mate", entry(h.edition))
	rpctest.Refused(t, "mate", err, connect.CodePermissionDenied, "Only the team captain can submit the project.")
	if n := query[int](t, h.rig, `SELECT count(*) FROM hackathon_project`); n != 0 {
		t.Errorf("%d projects were filed", n)
	}
}

// Team ownership comes from the team row, not from the request: otherwise this is
// an IDOR.
func TestSubmitProjectRefusesATeamIDThatIsNotTheCallersToSubmitFor(t *testing.T) {
	t.Parallel()
	h := newHacking(t, 20*hour)
	h.register(t, h.edition, "solo", "checked_in")
	req := entry(h.edition)
	req.TeamId = &h.team
	_, err := h.submit(t, "solo", req)
	rpctest.Refused(t, "someone else's team", err, connect.CodePermissionDenied, "Only the team captain can submit the project.")
	req.TeamId = ptr("11111111-1111-4111-8111-111111111111")
	_, err = h.submit(t, "solo", req)
	rpctest.Refused(t, "a team that is not there", err, connect.CodeNotFound, "Team not found for this hackathon.")
}

// An organiser pulled it: re-saving would put it back in the gallery. The column
// covers a pull made from the admin projects screen, and a removed judging entry
// covers one made from judging.
func TestSubmitProjectRefusesToResubmitAProjectAnOrganiserPulled(t *testing.T) {
	t.Parallel()
	const message = "An organizer withdrew this project, so it can no longer be resubmitted."
	h := newHacking(t, 20*hour)
	first, _ := h.submit(t, "captain", entry(h.edition))
	h.exec(t, `UPDATE hackathon_project SET status = 'draft', withdrawn_by_admin_at = now() WHERE id = $1`, first.Id)
	_, err := h.submit(t, "captain", entry(h.edition))
	rpctest.Refused(t, "pulled from the projects screen", err, connect.CodePermissionDenied, message)

	h = newHacking(t, 20*hour)
	first, _ = h.submit(t, "captain", entry(h.edition))
	h.exec(t, `INSERT INTO judging_entry (hackathon_id, source, source_project_id, title, demo_links, technologies, universities, prize_categories, deleted_at)
		VALUES ($1, 'portal', $2, 'x', '{}', '{}', '{}', '{}', now())`, h.edition, first.Id)
	_, err = h.submit(t, "captain", entry(h.edition))
	rpctest.Refused(t, "removed from judging", err, connect.CodePermissionDenied, message)
}

func TestSubmitProjectRefusesACancelledEdition(t *testing.T) {
	t.Parallel()
	h := newHacking(t, 20*hour)
	h.exec(t, `UPDATE hackathon SET status = 'cancelled' WHERE id = $1`, h.edition)
	_, err := h.submit(t, "captain", entry(h.edition))
	rpctest.Refused(t, "cancelled", err, connect.CodePermissionDenied, "This hackathon has been cancelled.")
}

func TestSubmitProjectFollowsTheSubmissionWindow(t *testing.T) {
	t.Parallel()
	const (
		notYet = "Project submission is not open yet. It starts 12 hours after the hacking begins."
		over   = "Project submission closed. The submission window ended 36 hours after the hacking started."
		frozen = "Project edits are closed. Submissions must be final 34 hours after the hacking starts."
	)
	h := newHacking(t, 2*hour)
	_, err := h.submit(t, "captain", entry(h.edition))
	rpctest.Refused(t, "at +2h", err, connect.CodePermissionDenied, notYet)
	h.moveTo(t, 12*hour-ms)
	_, err = h.submit(t, "captain", entry(h.edition))
	rpctest.Refused(t, "a millisecond before it opens", err, connect.CodePermissionDenied, notYet)

	h.moveTo(t, 12*hour)
	if _, err := h.submit(t, "captain", entry(h.edition)); err != nil {
		t.Errorf("the instant it opens: %v", err)
	}
	// An edit landing exactly on the +34h freeze still goes through, and one
	// millisecond later does not.
	h.moveTo(t, 34*hour)
	if _, err := h.submit(t, "captain", entry(h.edition)); err != nil {
		t.Errorf("an edit at +34h: %v", err)
	}
	h.moveTo(t, 34*hour+ms)
	_, err = h.submit(t, "captain", entry(h.edition))
	rpctest.Refused(t, "an edit at +34h and a millisecond", err, connect.CodePermissionDenied, frozen)
	// A first submission still lands until the hard deadline.
	h.exec(t, `DELETE FROM hackathon_project`)
	h.moveTo(t, 36*hour)
	if _, err := h.submit(t, "captain", entry(h.edition)); err != nil {
		t.Errorf("a first submission at +36h: %v", err)
	}
	h.exec(t, `DELETE FROM hackathon_project`)
	h.moveTo(t, 36*hour+ms)
	_, err = h.submit(t, "captain", entry(h.edition))
	rpctest.Refused(t, "past the deadline", err, connect.CodePermissionDenied, over)
}

// Acceptance is a decision made weeks earlier; it says nothing about whether
// somebody turned up. Judging is in person against a table number.
func TestSubmitProjectNeedsTheBadgeScan(t *testing.T) {
	t.Parallel()
	h := newHacking(t, 20*hour)
	tests := []struct{ status, message string }{
		{"rejected", "Your registration for this hackathon is rejected."},
		{"waitlisted", "Your registration for this hackathon is waitlisted."},
		{"pending", "Your registration is still being reviewed. You can form a team once you have been accepted."},
		{"approved", "You need to check in at the event before submitting. Find a volunteer and have your badge scanned."},
	}
	for _, tc := range tests {
		user := "u-" + tc.status
		h.register(t, h.edition, user, tc.status)
		_, err := h.submit(t, user, entry(h.edition))
		rpctest.Refused(t, tc.status, err, connect.CodePermissionDenied, tc.message)
	}
	h.user(t, "stranger")
	_, err := h.submit(t, "stranger", entry(h.edition))
	rpctest.Refused(t, "unregistered", err, connect.CodeNotFound, "You are not registered for this hackathon.")
}

func TestSubmitProjectChecksTheForm(t *testing.T) {
	t.Parallel()
	h := newHacking(t, 20*hour)
	with := func(change func(*queryv1.TeamServiceSubmitProjectRequest)) error {
		req := entry(h.edition)
		change(req)
		_, err := h.submit(t, "captain", req)
		return err
	}
	invalid(t, "a short description", with(func(r *queryv1.TeamServiceSubmitProjectRequest) { r.Description = "too short" }), "Description must be at least 10 characters")
	invalid(t, "a blank name", with(func(r *queryv1.TeamServiceSubmitProjectRequest) { r.Name = "   " }), "Project name is required")
	invalid(t, "a long name", with(func(r *queryv1.TeamServiceSubmitProjectRequest) { r.Name = strings.Repeat("n", 121) }), "Project name must be 120 characters or fewer")
	invalid(t, "bad links", with(func(r *queryv1.TeamServiceSubmitProjectRequest) {
		r.GithubUrl, r.VideoUrl = ptr("nope"), ptr("also nope")
	}), "Must be a valid URL", "Must be a valid URL")
	for name, change := range map[string]func(*queryv1.TeamServiceSubmitProjectRequest){
		"a long description": func(r *queryv1.TeamServiceSubmitProjectRequest) { r.Description = strings.Repeat("d", 5001) },
		"31 technologies":    func(r *queryv1.TeamServiceSubmitProjectRequest) { r.Technologies = make([]string, 31) },
		"a long technology":  func(r *queryv1.TeamServiceSubmitProjectRequest) { r.Technologies = []string{strings.Repeat("t", 61)} },
		"21 tracks":          func(r *queryv1.TeamServiceSubmitProjectRequest) { r.Tracks = make([]string, 21) },
		"21 challenges":      func(r *queryv1.TeamServiceSubmitProjectRequest) { r.Challenges = make([]string, 21) },
		"a bad edition":      func(r *queryv1.TeamServiceSubmitProjectRequest) { r.HackathonId = "nope" },
		"a bad team":         func(r *queryv1.TeamServiceSubmitProjectRequest) { r.TeamId = ptr("nope") },
	} {
		if err := with(change); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: got %v, want invalid_argument", name, err)
		}
	}
	// A web link and an empty one are links; a link of any other scheme is not.
	if err := with(func(r *queryv1.TeamServiceSubmitProjectRequest) {
		r.GithubUrl, r.DemoUrl, r.VideoUrl = ptr("https://github.com/a/b"), ptr("http://demo.example/x"), ptr("")
	}); err != nil {
		t.Error(err)
	}
	for _, bad := range []string{"ftp://files.example/x", "javascript:alert(1)"} {
		if err := with(func(r *queryv1.TeamServiceSubmitProjectRequest) { r.DemoUrl = ptr(bad) }); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: got %v, want invalid_argument", bad, err)
		}
	}
	if n := query[int](t, h.rig, `SELECT count(*) FROM hackathon_project WHERE name = ''`); n != 0 {
		t.Error("a nameless project was filed")
	}
}

func TestSubmitProjectEvictsTheGalleryAndTheRegistrations(t *testing.T) {
	t.Parallel()
	h := newHacking(t, 20*hour)
	keys := []string{"hackathon:" + h.edition + ":projects", "hackathon:" + h.edition + ":public-projects:100:0", "hackathon:" + h.edition + ":public-projects:10:20", "hackathon:registrations:captain"}
	for _, k := range keys {
		h.cache.Set(k, []int{1}, 60*hour)
	}
	h.cache.Set("hackathon:"+h.edition+":teams", []int{1}, 60*hour)
	if _, err := h.submit(t, "captain", entry(h.edition)); err != nil {
		t.Fatal(err)
	}
	for _, k := range keys {
		if _, ok := h.cacheHas(k); ok {
			t.Errorf("%s is still cached", k)
		}
	}
	if _, ok := h.cacheHas("hackathon:" + h.edition + ":teams"); !ok {
		t.Error("the roster list was evicted by a submission")
	}
	// A refused submission evicts nothing.
	h.cache.Set(keys[0], []int{1}, 60*hour)
	h.register(t, h.edition, "solo", "approved")
	if _, err := h.submit(t, "solo", entry(h.edition)); err == nil {
		t.Fatal("an unscanned hacker submitted")
	}
	if _, ok := h.cacheHas(keys[0]); !ok {
		t.Error("a refused submission evicted the gallery")
	}
}

// Withdrawal ran on the team window (+34h) while submitting ran to +36h, so for the
// last two hours a project could be filed and then not taken back.
func TestWithdrawProjectTracksTheSubmissionWindowAndNotTheTeamOne(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		offset  time.Duration
		message string
	}{{20 * hour, ""}, {35 * hour, ""}, {36 * hour, ""}, {37 * hour, "The submission window has closed. Ask an organizer if a project needs to be pulled."}, {2 * hour, "Project submission is not open yet. It starts 12 hours after the hacking begins."}} {
		h := newHacking(t, 20*hour)
		if _, err := h.submit(t, "captain", entry(h.edition)); err != nil {
			t.Fatal(err)
		}
		h.moveTo(t, tc.offset)
		err := h.withdraw(t, "captain", h.edition)
		if tc.message == "" {
			if err != nil {
				t.Errorf("at %v: %v", tc.offset, err)
			}
			continue
		}
		rpctest.Refused(t, tc.offset.String(), err, connect.CodePermissionDenied, tc.message)
	}
}

func TestWithdrawProjectPutsTheSubmissionBackToDraft(t *testing.T) {
	t.Parallel()
	h := newHacking(t, 20*hour)
	first, _ := h.submit(t, "captain", entry(h.edition))
	h.cache.Set("hackathon:"+h.edition+":projects", []int{1}, 60*hour)
	if err := h.withdraw(t, "captain", h.edition); err != nil {
		t.Fatal(err)
	}
	var status string
	var submitted *time.Time
	if err := h.pool.QueryRow(t.Context(), `SELECT status, submitted_at FROM hackathon_project WHERE id = $1`, first.Id).Scan(&status, &submitted); err != nil {
		t.Fatal(err)
	}
	if status != "draft" || submitted != nil {
		t.Errorf("status %q, submitted %v", status, submitted)
	}
	if query[bool](t, h.rig, `SELECT has_submitted_project FROM hackathon_participant WHERE id = $1`, h.captainSeat) {
		t.Error("the captain is still marked submitted")
	}
	if _, ok := h.cacheHas("hackathon:" + h.edition + ":projects"); ok {
		t.Error("the gallery is still cached")
	}
	// A withdrawn project may be filed again.
	if _, err := h.submit(t, "captain", entry(h.edition)); err != nil {
		t.Errorf("resubmitting: %v", err)
	}
}

// Once judging has it, withdrawing would pull a project out from under scores that
// already reference it. Judging has it when the status says so or when it was
// promoted into a judging entry that is still live.
func TestWithdrawProjectRefusesOnceJudgingHasTheProject(t *testing.T) {
	t.Parallel()
	const message = "Judging has started for this project. Ask an organizer if it needs to be pulled."
	for _, status := range []string{"judging", "winner"} {
		h := newHacking(t, 20*hour)
		first, _ := h.submit(t, "captain", entry(h.edition))
		h.exec(t, `UPDATE hackathon_project SET status = $2 WHERE id = $1`, first.Id, status)
		rpctest.Refused(t, status, h.withdraw(t, "captain", h.edition), connect.CodePermissionDenied, message)
	}
	h := newHacking(t, 20*hour)
	first, _ := h.submit(t, "captain", entry(h.edition))
	h.exec(t, `INSERT INTO judging_entry (hackathon_id, source, source_project_id, title, demo_links, technologies, universities, prize_categories)
		VALUES ($1, 'portal', $2, 'x', '{}', '{}', '{}', '{}')`, h.edition, first.Id)
	rpctest.Refused(t, "a live entry", h.withdraw(t, "captain", h.edition), connect.CodePermissionDenied, message)
	// A removed entry does not count: the organiser pulled it.
	h.exec(t, `UPDATE judging_entry SET deleted_at = now()`)
	if err := h.withdraw(t, "captain", h.edition); err != nil {
		t.Errorf("with the entry removed: %v", err)
	}
}

func TestWithdrawProjectRefusesWhatItShould(t *testing.T) {
	t.Parallel()
	h := newHacking(t, 20*hour)
	h.user(t, "stranger")
	rpctest.Refused(t, "unregistered", h.withdraw(t, "stranger", h.edition), connect.CodeNotFound, "You are not registered for this hackathon.")
	h.seat(t, h.register(t, h.edition, "mate", "checked_in"), h.team)
	rpctest.Refused(t, "no project", h.withdraw(t, "mate", h.edition), connect.CodeNotFound, "You do not have a submitted project.")
	if _, err := h.submit(t, "captain", entry(h.edition)); err != nil {
		t.Fatal(err)
	}
	// Only the captain files or withdraws on a team's behalf.
	rpctest.Refused(t, "a member", h.withdraw(t, "mate", h.edition), connect.CodePermissionDenied, "Only the team captain can withdraw the project.")
}

// A solo hacker withdraws their own entry.
func TestASoloHackerWithdrawsTheirOwnEntry(t *testing.T) {
	t.Parallel()
	h := newHacking(t, 20*hour)
	h.register(t, h.edition, "solo", "checked_in")
	if _, err := h.submit(t, "solo", entry(h.edition)); err != nil {
		t.Fatal(err)
	}
	if err := h.withdraw(t, "solo", h.edition); err != nil {
		t.Error(err)
	}
	if n := query[int](t, h.rig, `SELECT count(*) FROM hackathon_project WHERE status = 'draft'`); n != 1 {
		t.Errorf("%d drafts, want 1", n)
	}
}
