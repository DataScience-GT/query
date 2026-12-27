// ports: packages/api/src/.internal-tests/hot-path-round-trips.db.test.ts (team.myProjects), packages/api/src/.internal-tests/query-semantics.db.test.ts (team.myProjects and ownProjectWhere), packages/api/src/.internal-tests/derived-counts.db.test.ts (team.list returns the roster size), packages/api/src/.internal-tests/hackathon-admin-edge.test.ts (Publishing: what an unannounced hackathon leaks)
package team_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/protojson"

	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/rpctest"
)

// filed is an open edition with a team of two whose captain filed their project,
// a solo hacker with an entry on it and another on a finished edition's team, a
// solo draft, and people with no project.
type filed struct {
	*rig
	open, done      string
	alice, bob, dan string // participant ids
	t1, t3          string
	p1, soloDan     string // project ids
}

func newFiled(t *testing.T) filed {
	t.Helper()
	r := newRig(t)
	f := filed{rig: r}
	f.open, f.done = r.edition(t, "open", 0), r.edition(t, "done", -30*24*hour)
	f.alice, f.bob = r.register(t, f.open, "alice", "checked_in"), r.register(t, f.open, "bob", "checked_in")
	f.dan = r.register(t, f.open, "dan", "checked_in")
	eve := r.register(t, f.open, "eve", "checked_in")
	r.register(t, f.open, "frank", "approved")
	f.t1 = r.team(t, f.open, "t1", "alice")
	r.seat(t, f.alice, f.t1)
	r.seat(t, f.bob, f.t1)
	danDone := r.register(t, f.done, "dan", "checked_in")
	f.t3 = r.team(t, f.done, "t3", "dan")
	r.seat(t, danDone, f.t3)
	project := func(edition, name, status string, team, by *string, age time.Duration) string {
		return query[string](t, r, `INSERT INTO hackathon_project (hackathon_id, team_id, submitted_by_id, name, description, status, submitted_at)
			VALUES ($1, $2, $3, $4, 'a description', $5, $6) RETURNING id`, edition, team, by, name, status, r.now.Add(-age))
	}
	f.p1 = project(f.open, "t1", "submitted", &f.t1, &f.alice, 5*hour)
	f.soloDan = project(f.open, "dan", "submitted", nil, &f.dan, hour)
	project(f.open, "eve", "draft", nil, &eve, 30*time.Minute)
	project(f.done, "t3", "submitted", &f.t3, &danDone, 2*hour)
	return f
}

func (f filed) myProjects(t *testing.T, caller string) []*queryv1.TeamServiceProject {
	t.Helper()
	res, err := f.as(caller).MyProjects(t.Context(), connect.NewRequest(&queryv1.TeamServiceMyProjectsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg.Items
}

func projectNames(items []*queryv1.TeamServiceProject) []string {
	names := make([]string, len(items))
	for i, p := range items {
		names[i] = p.Name
	}
	return names
}

func TestMyProjectsGivesATeamMemberTheTeamsProject(t *testing.T) {
	t.Parallel()
	f := newFiled(t)
	for _, who := range []string{"alice", "bob"} {
		if got := projectNames(f.myProjects(t, who)); !slices.Equal(got, []string{"t1"}) {
			t.Errorf("%s got %q", who, got)
		}
	}
}

func TestMyProjectsGivesASoloHackerTheirOwnEntryAndATeamMemberOnAnotherEditionTheirsNewestFirst(t *testing.T) {
	t.Parallel()
	f := newFiled(t)
	// dan: the solo entry on the open edition (1h ago) and t3's entry on the finished one (2h ago).
	if got := projectNames(f.myProjects(t, "dan")); !slices.Equal(got, []string{"dan", "t3"}) {
		t.Errorf("got %q", got)
	}
}

func TestMyProjectsIncludesADraftTheCallerFiledAndNobodyElses(t *testing.T) {
	t.Parallel()
	f := newFiled(t)
	if got := projectNames(f.myProjects(t, "eve")); !slices.Equal(got, []string{"eve"}) {
		t.Errorf("got %q", got)
	}
}

// A caller with no registration matches nothing, and not every project.
func TestMyProjectsMatchesNothingForACallerWithNoRegistrationOrNoProject(t *testing.T) {
	t.Parallel()
	f := newFiled(t)
	f.user(t, "loner")
	for _, who := range []string{"loner", "frank"} {
		if got := f.myProjects(t, who); len(got) != 0 {
			t.Errorf("%s got %q", who, projectNames(got))
		}
	}
}

func TestMyProjectsNestsTheTeamAndGivesASoloEntryNone(t *testing.T) {
	t.Parallel()
	f := newFiled(t)
	got := f.myProjects(t, "dan")
	if got[0].Team != nil || got[1].Team.GetId() != f.t3 || got[1].Team.GetName() != "t3" {
		t.Errorf("got %v", got)
	}
}

// The participant id on a project is the whole content of that person's pass QR,
// and on a team entry it belongs to the captain and not the caller.
func TestNoProjectReadCarriesTheParticipantIDBehindAPassQR(t *testing.T) {
	t.Parallel()
	f := newFiled(t)
	var projects []*queryv1.TeamServiceProject
	projects = append(projects, f.myProjects(t, "bob")...)
	projects = append(projects, f.mySubmission(t, "bob", f.open).Value)
	f.at(t, f.open, 20*hour)
	submitted, err := f.submit(t, "alice", entry(f.open))
	if err != nil {
		t.Fatal(err)
	}
	projects = append(projects, submitted)
	for _, p := range projects {
		b, err := protojson.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		for _, id := range []string{f.alice, f.bob, f.dan} {
			if strings.Contains(string(b), id) {
				t.Errorf("project %s carries the participant id %s", p.Name, id)
			}
		}
	}
}

// One round trip: the caller's team ids and solo registrations are subqueries, not
// a read of their own first.
func TestMyProjectsFindsATeamProjectInOneRoundTrip(t *testing.T) {
	t.Parallel()
	f := newFiled(t)
	res, err := f.counted("bob").MyProjects(t.Context(), connect.NewRequest(&queryv1.TeamServiceMyProjectsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	if n := f.roundTrips(); n != 1 {
		t.Errorf("took %d round trips, want 1", n)
	}
	if got := projectNames(res.Msg.Items); !slices.Equal(got, []string{"t1"}) {
		t.Errorf("got %q", got)
	}
}

func TestMyProjectsIsRefusedToASignedOutCaller(t *testing.T) {
	t.Parallel()
	f := newFiled(t)
	_, err := f.as("").MyProjects(t.Context(), connect.NewRequest(&queryv1.TeamServiceMyProjectsRequest{}))
	rpctest.Refused(t, "signed out", err, connect.CodeUnauthenticated, "Not authenticated")
}

func (f filed) mySubmission(t *testing.T, caller, edition string) *queryv1.TeamServiceMySubmissionResponse {
	t.Helper()
	res, err := f.as(caller).MySubmission(t.Context(), connect.NewRequest(&queryv1.TeamServiceMySubmissionRequest{HackathonId: edition}))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg
}

// The team wins whoever asks: bob did not file it. A solo entry is found only with
// no team: alice filed the team's entry, but without a team she owns no solo one.
// Another edition's team is not this edition's entry.
func TestMySubmissionIsTheRecordAResubmitOverwrites(t *testing.T) {
	t.Parallel()
	f := newFiled(t)
	for _, who := range []string{"alice", "bob"} {
		if got := f.mySubmission(t, who, f.open); got.Value.GetId() != f.p1 || got.Value.Name != "t1" || got.InJudging {
			t.Errorf("%s got %v", who, got)
		}
	}
	if got := f.mySubmission(t, "dan", f.open); got.Value.GetId() != f.soloDan || got.Value.TeamId != nil {
		t.Errorf("dan on the open edition got %v", got)
	}
	if got := f.mySubmission(t, "dan", f.done); got.Value.Name != "t3" {
		t.Errorf("dan on the finished edition got %v", got)
	}
	for who, edition := range map[string]string{"frank": f.open, "bob": f.done} {
		if got := f.mySubmission(t, who, edition); got.Value != nil || got.InJudging {
			t.Errorf("%s got %v, want nothing", who, got)
		}
	}
}

// A solo hacker's submission is not the team's, and a hacker who left a team does
// not see the team's entry as theirs.
func TestMySubmissionDropsATeamTheCallerLeft(t *testing.T) {
	t.Parallel()
	f := newFiled(t)
	f.exec(t, `UPDATE hackathon_participant SET team_id = NULL WHERE id = $1`, f.bob)
	if got := f.mySubmission(t, "bob", f.open); got.Value != nil {
		t.Errorf("got %v", got)
	}
}

// Whether the project made it into judging, so the submit page can send the team to
// their judging times instead of leaving them guessing.
func TestMySubmissionSaysWhetherJudgingHasTheProject(t *testing.T) {
	t.Parallel()
	f := newFiled(t)
	f.exec(t, `INSERT INTO judging_entry (hackathon_id, source, source_project_id, title, demo_links, technologies, universities, prize_categories)
		VALUES ($1, 'portal', $2, 'x', '{}', '{}', '{}', '{}')`, f.open, f.p1)
	if got := f.mySubmission(t, "alice", f.open); !got.InJudging || got.Value.GetId() != f.p1 {
		t.Errorf("got %v", got)
	}
	f.exec(t, `UPDATE judging_entry SET deleted_at = now()`)
	if got := f.mySubmission(t, "alice", f.open); got.InJudging {
		t.Errorf("a removed entry still counts: %v", got)
	}
}

func TestSubmissionWindowIsTheClockSubmitProjectEnforces(t *testing.T) {
	t.Parallel()
	h := newHacking(t, 2*hour)
	get := func() *queryv1.TeamServiceSubmissionWindowResponse {
		res, err := h.as("captain").SubmissionWindow(t.Context(), connect.NewRequest(&queryv1.TeamServiceSubmissionWindowRequest{HackathonId: h.edition}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg
	}
	start := h.now.Add(-2 * hour)
	w := get()
	if !w.OpensAt.AsTime().Equal(start.Add(12*hour)) || !w.EditsCloseAt.AsTime().Equal(start.Add(34*hour)) || !w.ClosesAt.AsTime().Equal(start.Add(36*hour)) {
		t.Errorf("got %v", w)
	}
	if w.IsOpen || !w.NotYetOpen || w.CanEditExisting || w.Cancelled {
		t.Errorf("at +2h: %v", w)
	}
	for offset, want := range map[time.Duration][3]bool{12 * hour: {true, false, true}, 34 * hour: {true, false, true}, 35 * hour: {true, false, false}, 36 * hour: {true, false, false}, 37 * hour: {false, false, false}} {
		h.moveTo(t, offset)
		if w := get(); [3]bool{w.IsOpen, w.NotYetOpen, w.CanEditExisting} != want {
			t.Errorf("at %v: %v, want open/notYet/canEdit %v", offset, w, want)
		}
	}
	h.exec(t, `UPDATE hackathon SET status = 'cancelled' WHERE id = $1`, h.edition)
	if !get().Cancelled {
		t.Error("a cancelled edition is not reported cancelled")
	}
	_, err := h.as("captain").SubmissionWindow(t.Context(), connect.NewRequest(&queryv1.TeamServiceSubmissionWindowRequest{HackathonId: "11111111-1111-4111-8111-111111111111"}))
	rpctest.Refused(t, "missing", err, connect.CodeNotFound, "Hackathon not found.")
}

func (r *rig) list(t *testing.T, caller, edition string) ([]*queryv1.TeamServiceTeam, error) {
	t.Helper()
	res, err := r.as(caller).List(t.Context(), connect.NewRequest(&queryv1.TeamServiceListRequest{HackathonId: edition}))
	if err != nil {
		return nil, err
	}
	return res.Msg.Items, nil
}

// Every participant row of each team is loaded, so that is the roster size; there is
// no stored counter to drift.
func TestListReturnsEveryTeamWithItsCaptainAndRosterSize(t *testing.T) {
	t.Parallel()
	f := newFiled(t)
	newer := f.team(t, f.open, "newer", "frank")
	f.exec(t, `UPDATE hackathon_participant SET team_id = $1 WHERE user_id = 'frank'`, newer)
	f.exec(t, `UPDATE "user" SET name = 'Alice Account', image = 'https://example.com/a.png' WHERE id = 'alice'`)
	f.exec(t, `UPDATE hackathon_team SET created_at = created_at + interval '1 minute' WHERE id = $1`, newer)
	teams, err := f.list(t, "bob", f.open)
	if err != nil {
		t.Fatal(err)
	}
	if len(teams) != 2 || teams[0].Id != newer {
		t.Fatalf("got %v", teams)
	}
	// Newest first.
	t1 := teams[1]
	if t1.Name != "t1" || t1.CurrentMembers != 2 || teams[0].CurrentMembers != 1 || len(teams[0].Participants) != 1 {
		t.Errorf("t1 %v, newer %v", t1, teams[0])
	}
	if t1.Captain.GetId() != "alice" || t1.Captain.GetName() != "Alice Account" || t1.Captain.GetImage() != "https://example.com/a.png" || !t1.IsOpen || t1.MaxMembers != 4 {
		t.Errorf("t1 = %v", t1)
	}
	var seated []string
	for _, m := range t1.Participants {
		seated = append(seated, m.UserId)
		if m.User.GetId() != m.UserId {
			t.Errorf("member %v", m)
		}
	}
	slices.Sort(seated)
	if !slices.Equal(seated, []string{"alice", "bob"}) {
		t.Errorf("seated = %q", seated)
	}
	// Any signed-in caller reads every team, so a seat carries neither the decision on
	// each application nor the participant id behind a pass QR.
	b, _ := protojson.Marshal(t1)
	for _, id := range []string{f.alice, f.bob} {
		if strings.Contains(string(b), id) {
			t.Errorf("the roster carries the participant id %s", id)
		}
	}
	if strings.Contains(string(b), "checked_in") {
		t.Error("the roster carries a registration status")
	}
}

// Bounded by a short cache: the tab refetches after every join, leave and disband.
func TestListIsKeptBrieflyAndAJoinEvictsIt(t *testing.T) {
	t.Parallel()
	f := newFiled(t)
	_, _ = f.list(t, "bob", f.open)
	f.exec(t, `UPDATE hackathon_team SET name = 'renamed' WHERE id = $1`, f.t1)
	if teams, _ := f.list(t, "bob", f.open); teams[0].Name != "t1" {
		t.Errorf("the list was not served from the cache: %q", teams[0].Name)
	}
	unused := f.team(t, f.open, "unused", "frank") // a row the cache does not know of
	f.exec(t, `UPDATE hackathon_participant SET team_id = $1 WHERE user_id = 'frank'`, unused)
	f.register(t, f.open, "late", "approved")
	if err := f.join(t, "late", f.open, f.t1); err != nil {
		t.Fatal(err)
	}
	teams, _ := f.list(t, "bob", f.open)
	if len(teams) != 2 {
		t.Fatalf("got %d teams after a join, want 2", len(teams))
	}
	for _, team := range teams {
		if team.Name == "renamed" && team.CurrentMembers != 3 {
			t.Errorf("the joined team has %d members, want 3", team.CurrentMembers)
		}
	}
}

// An unannounced edition is one nobody outside the team is meant to know exists.
func TestListHidesAStaffOnlyEditionFromEveryoneButStaff(t *testing.T) {
	t.Parallel()
	f := newFiled(t)
	draft := query[string](t, f.rig, `INSERT INTO hackathon (name, status, start_date, end_date) VALUES ('secret', 'draft', now(), now()) RETURNING id`)
	_, err := f.list(t, "bob", draft)
	rpctest.Refused(t, "draft", err, connect.CodeNotFound, "Hackathon not found")
	f.user(t, "boss")
	f.exec(t, `INSERT INTO admin (user_id, role) VALUES ('boss', 'admin')`)
	if teams, err := f.list(t, "boss", draft); err != nil || len(teams) != 0 {
		t.Errorf("staff got %v, %v", teams, err)
	}
	_, err = f.list(t, "bob", "11111111-1111-4111-8111-111111111111")
	rpctest.Refused(t, "missing", err, connect.CodeNotFound, "Hackathon not found")
	_, err = f.list(t, "", f.open)
	rpctest.Refused(t, "signed out", err, connect.CodeUnauthenticated, "Not authenticated")
}

// A member's school shows on their own team's roster and on no other, though
// every signed-in caller reads every team.
func TestListShowsSchoolsOnTheCallersOwnTeamOnly(t *testing.T) {
	t.Parallel()
	f := newFiled(t)
	f.exec(t, `UPDATE hackathon_participant SET school = 'Georgia Tech' WHERE id = $1`, f.alice)
	f.exec(t, `UPDATE hackathon_participant SET school = 'Emory' WHERE id = $1`, f.bob)
	schools := func(caller string) map[string]string {
		teams, err := f.list(t, caller, f.open)
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]string{}
		for _, tm := range teams {
			for _, m := range tm.Participants {
				got[m.UserId] = m.User.GetSchool()
			}
		}
		return got
	}

	if got := schools("bob"); got["alice"] != "Georgia Tech" || got["bob"] != "Emory" {
		t.Errorf("own team: %v", got)
	}
	// Dan has no team on this edition. A stranger's call after a member's must not
	// be served the member's copy from the cache.
	if got := schools("dan"); got["alice"] != "" || got["bob"] != "" {
		t.Errorf("another team: %v", got)
	}
	if got := schools("alice"); got["bob"] != "Emory" {
		t.Errorf("own team after a stranger: %v", got)
	}
}
