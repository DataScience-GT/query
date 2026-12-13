// ports: packages/api/src/.internal-tests/query-semantics.db.test.ts (public project lists), packages/api/src/.internal-tests/hackathon-admin-edge.test.ts (Publishing: what an unannounced hackathon leaks)
package hackathoncontent_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/protojson"

	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/rpctest"
)

// gallery is an edition with an admin, two teams, a solo hacker and a draft, a
// finished edition with a team, and a draft edition.
type gallery struct {
	*rig
	open, draft, done string
	team              map[string]string
	project           map[string]string
	participant       map[string]string
}

func newGallery(t *testing.T) gallery {
	t.Helper()
	r := newRig(t)
	g := gallery{rig: r, team: map[string]string{}, project: map[string]string{}, participant: map[string]string{}}
	g.admin(t, "admin", "super_admin")
	for _, id := range []string{"alice", "bob", "carol", "dan", "eve", "frank"} {
		r.user(t, id)
	}
	g.open, g.draft, g.done = r.hackathon(t, "open", "open"), r.hackathon(t, "draft", "draft"), r.hackathon(t, "done", "completed")
	g.team["t1"] = r.team(t, g.open, "t1", "alice")
	g.team["t2"] = r.team(t, g.open, "t2", "carol")
	g.team["t3"] = r.team(t, g.done, "t3", "dan")
	for _, p := range []struct{ user, hackathon, team string }{
		{"alice", g.open, "t1"}, {"bob", g.open, "t1"}, {"carol", g.open, "t2"}, {"dan", g.open, ""}, {"eve", g.open, ""}, {"dan2", g.done, "t3"},
	} {
		uid := strings.TrimSuffix(p.user, "2")
		var team *string
		if p.team != "" {
			team = ptr(g.team[p.team])
		}
		g.participant[p.user] = r.register(t, p.hackathon, uid, "approved", team)
	}
	g.project["t1"] = r.project(t, g.open, "t1", "submitted", ptr(g.team["t1"]), ptr(g.participant["alice"]), 5*time.Hour)
	g.project["t2"] = r.project(t, g.open, "t2", "judging", ptr(g.team["t2"]), ptr(g.participant["carol"]), 4*time.Hour)
	g.project["dan"] = r.project(t, g.open, "dan", "winner", nil, ptr(g.participant["dan"]), time.Hour)
	g.project["eve"] = r.project(t, g.open, "eve", "draft", nil, ptr(g.participant["eve"]), 30*time.Minute)
	g.project["t3"] = r.project(t, g.done, "t3", "submitted", ptr(g.team["t3"]), ptr(g.participant["dan2"]), 2*time.Hour)
	return g
}

func names[T interface{ GetName() string }](items []T) []string {
	out := make([]string, len(items))
	for i, item := range items {
		out[i] = item.GetName()
	}
	return out
}

func (g gallery) publicProjects(t *testing.T, caller, hackathon string, limit, offset *int32) ([]*queryv1.HackathonContentServiceProject, error) {
	t.Helper()
	res, err := g.as(caller).GetPublicProjects(t.Context(), connect.NewRequest(&queryv1.HackathonContentServiceGetPublicProjectsRequest{HackathonId: hackathon, Limit: limit, Offset: offset}))
	if err != nil {
		return nil, err
	}
	return res.Msg.Items, nil
}

func (g gallery) projects(t *testing.T, caller, hackathon string) ([]*queryv1.HackathonContentServiceProject, error) {
	t.Helper()
	res, err := g.as(caller).Projects(t.Context(), connect.NewRequest(&queryv1.HackathonContentServiceProjectsRequest{HackathonId: hackathon}))
	if err != nil {
		return nil, err
	}
	return res.Msg.Items, nil
}

func TestGetPublicProjectsReturnsSubmittedJudgingAndWinnerEntriesNewestFirst(t *testing.T) {
	t.Parallel()
	g := newGallery(t)
	items, err := g.publicProjects(t, "", g.open, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	// eve's is a draft. Newest first: dan 1h, t2 4h, t1 5h.
	if got := names(items); !slices.Equal(got, []string{"dan", "t2", "t1"}) {
		t.Fatalf("names = %q", got)
	}
	if team := items[2].Team; team.GetId() != g.team["t1"] || team.GetName() != "t1" {
		t.Errorf("t1's team is %v", team)
	}
	if items[0].Team != nil {
		t.Errorf("a solo entry has team %v", items[0].Team)
	}
	// The gallery is anonymous: the team carries only its id and name.
	if team := items[2].Team; len(team.Participants) != 0 || team.CaptainId != nil || team.IsOpen != nil {
		t.Errorf("the public team carries %v", team)
	}
}

// submittedById is a participant id, the entire content of that participant's
// event pass QR, and it is on every solo submission.
func TestNoProjectReadCarriesTheParticipantIDBehindAPassQR(t *testing.T) {
	t.Parallel()
	g := newGallery(t)
	items, _ := g.publicProjects(t, "", g.open, nil, nil)
	all, _ := g.projects(t, "admin", g.open)
	for _, p := range append(items, all...) {
		out, err := protojson.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		for _, id := range g.participant {
			if strings.Contains(string(out), id) {
				t.Errorf("%s carries the participant id %s", p.Name, id)
			}
		}
	}
}

func TestGetPublicProjectsPages(t *testing.T) {
	t.Parallel()
	g := newGallery(t)
	items, err := g.publicProjects(t, "", g.open, ptr(int32(1)), ptr(int32(1)))
	if err != nil {
		t.Fatal(err)
	}
	if got := names(items); !slices.Equal(got, []string{"t2"}) {
		t.Errorf("names = %q", got)
	}
}

func TestGetPublicProjectsBoundsItsPage(t *testing.T) {
	t.Parallel()
	g := newGallery(t)
	for name, req := range map[string]*queryv1.HackathonContentServiceGetPublicProjectsRequest{
		"no limit":          {HackathonId: g.open, Limit: ptr(int32(0))},
		"a huge limit":      {HackathonId: g.open, Limit: ptr(int32(201))},
		"a negative offset": {HackathonId: g.open, Offset: ptr(int32(-1))},
		"a bad id":          {HackathonId: "nope"},
	} {
		_, err := g.as("").GetPublicProjects(t.Context(), connect.NewRequest(req))
		if connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: got %v, want invalid_argument", name, err)
		}
	}
}

func TestProjectsNestsTeamParticipantsAndAccountsWithOnlyTheAllowedColumns(t *testing.T) {
	t.Parallel()
	g := newGallery(t)
	g.exec(t, `UPDATE "user" SET name = 'Alice Account', image = 'https://example.com/a.png' WHERE id = 'alice'`)
	items, err := g.projects(t, "", g.open)
	if err != nil {
		t.Fatal(err)
	}
	// The public sees submitted work only; staff also see eve's draft.
	if len(items) != 3 {
		t.Fatalf("the public got %d projects, want 3", len(items))
	}
	if staff, _ := g.projects(t, "admin", g.open); len(staff) != 4 {
		t.Errorf("staff got %d projects, want 4", len(staff))
	}
	var t1 *queryv1.HackathonContentServiceProject
	for _, p := range items {
		if p.Name == "t1" {
			t1 = p
		}
	}
	team := t1.Team
	if team.Name != "t1" || team.GetCaptainId() != "alice" || !team.GetIsOpen() || team.GetMaxMembers() != 4 || team.GetHackathonId() != g.open || team.CreatedAt == nil {
		t.Errorf("team = %v", team)
	}
	var users []string
	for _, m := range team.Participants {
		users = append(users, m.UserId)
		if m.HackathonId != g.open || m.GetTeamId() != g.team["t1"] {
			t.Errorf("member = %v", m)
		}
		if m.UserId == "alice" && (m.GetName() != "Alice Account" || m.GetImage() != "https://example.com/a.png") {
			t.Errorf("alice = %v", m)
		}
	}
	slices.Sort(users)
	if !slices.Equal(users, []string{"alice", "bob"}) {
		t.Errorf("participants = %q", users)
	}
}

// content.projects was a public procedure with no status filter, unlike its
// sibling getPublicProjects, which exists precisely to hide drafts.
func TestProjectsHidesInProgressDraftsFromTheirRivals(t *testing.T) {
	t.Parallel()
	g := newGallery(t)
	for _, caller := range []string{"", "frank", "alice"} {
		items, err := g.projects(t, caller, g.open)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range items {
			if p.Status == "draft" {
				t.Errorf("%q sees the draft %s", caller, p.Name)
			}
		}
	}
}

// getById enforced the draft rule on the hackathon row, but its public children
// each queried by hackathon id with no such check, so anyone holding the uuid could
// read an unannounced edition's gallery and results. NotFound and not
// PermissionDenied, because confirming a hidden edition exists is most of the leak.
func TestAnEditionThatIsStaffOnlyHidesItsGalleryAndResultsFromThePublic(t *testing.T) {
	t.Parallel()
	g := newGallery(t)
	for _, caller := range []string{"", "frank"} {
		_, err := g.publicProjects(t, caller, g.draft, nil, nil)
		rpctest.Refused(t, "getPublicProjects", err, connect.CodeNotFound, "Hackathon not found")
		_, err = g.projects(t, caller, g.draft)
		rpctest.Refused(t, "projects", err, connect.CodeNotFound, "Hackathon not found")
		_, err = g.as(caller).GetResults(t.Context(), connect.NewRequest(&queryv1.HackathonContentServiceGetResultsRequest{HackathonId: g.draft}))
		rpctest.Refused(t, "getResults", err, connect.CodeNotFound, "Hackathon not found")
	}
	// Staff may read it.
	if items, err := g.publicProjects(t, "admin", g.draft, nil, nil); err != nil || len(items) != 0 {
		t.Errorf("staff got %v, %v", items, err)
	}
	// And an edition that does not exist is not found for anybody.
	_, err := g.publicProjects(t, "admin", "11111111-1111-4111-8111-111111111111", nil, nil)
	rpctest.Refused(t, "missing", err, connect.CodeNotFound, "Hackathon not found")
}

// A cancelled edition stays visible: both detail pages ship a Cancelled badge, and
// people who already registered need to see it is off.
func TestACancelledEditionStaysVisible(t *testing.T) {
	t.Parallel()
	g := newGallery(t)
	cancelled := g.hackathon(t, "cancelled", "cancelled")
	if _, err := g.publicProjects(t, "", cancelled, nil, nil); err != nil {
		t.Error(err)
	}
}

// The gallery is read by most of the venue at once when demos open, so it is kept.
func TestTheGalleryIsServedFromTheCacheUntilItsKeyIsEvicted(t *testing.T) {
	t.Parallel()
	g := newGallery(t)
	if _, err := g.publicProjects(t, "", g.open, nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := g.projects(t, "", g.open); err != nil {
		t.Fatal(err)
	}
	g.exec(t, `UPDATE hackathon_project SET name = 'renamed' WHERE id = $1`, g.project["t1"])
	items, _ := g.publicProjects(t, "", g.open, nil, nil)
	if slices.Contains(names(items), "renamed") {
		t.Error("the gallery was not served from the cache")
	}
	all, _ := g.projects(t, "", g.open)
	if slices.Contains(names(all), "renamed") {
		t.Error("projects was not served from the cache")
	}
	// A page is cached under its own key, so a page nobody read yet is read fresh.
	if page, _ := g.publicProjects(t, "", g.open, ptr(int32(2)), nil); !slices.Contains(names(page), "t2") {
		t.Errorf("page = %q", names(page))
	}
	g.cache.DeletePattern("hackathon:" + g.open + ":public-projects*")
	g.cache.Delete("hackathon:" + g.open + ":projects")
	items, _ = g.publicProjects(t, "", g.open, nil, nil)
	if !slices.Contains(names(items), "renamed") {
		t.Errorf("after eviction: %q", names(items))
	}
	all, _ = g.projects(t, "", g.open)
	if !slices.Contains(names(all), "renamed") {
		t.Errorf("after eviction: %q", names(all))
	}
}

// One cache entry serves staff and the public: the rows are cached whole and
// filtered on the way out.
func TestProjectsKeepsOneCachedListForStaffAndThePublic(t *testing.T) {
	t.Parallel()
	g := newGallery(t)
	if staff, _ := g.projects(t, "admin", g.open); len(staff) != 4 {
		t.Fatalf("staff got %d", len(staff))
	}
	if public, _ := g.projects(t, "", g.open); len(public) != 3 {
		t.Errorf("the public got %d from the staff's cached list, want 3", len(public))
	}
	if staff, _ := g.projects(t, "admin", g.open); len(staff) != 4 {
		t.Errorf("staff got %d after the public's read, want 4", len(staff))
	}
}

func (g gallery) update(t *testing.T, caller string, req *queryv1.HackathonContentServiceAdminUpdateProjectRequest) (*queryv1.HackathonContentServiceProject, error) {
	t.Helper()
	res, err := g.as(caller).AdminUpdateProject(t.Context(), connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return res.Msg.Project, nil
}

func TestAdminUpdateProjectFixesCopyAndLinksAndLeavesTheRest(t *testing.T) {
	t.Parallel()
	g := newGallery(t)
	g.exec(t, `UPDATE hackathon_project SET github_url = 'https://github.com/a/b', demo_url = 'https://dead.example', video_url = 'https://video.example' WHERE id = $1`, g.project["t1"])
	got, err := g.update(t, "admin", &queryv1.HackathonContentServiceAdminUpdateProjectRequest{
		ProjectId: g.project["t1"], Name: ptr("t1 fixed"), DemoUrl: ptr("https://live.example"), VideoUrl: ptr(""),
	})
	if err != nil {
		t.Fatal(err)
	}
	// A name and a demo link are changed, the video is cleared, the repository and
	// the description are left alone.
	if got.Name != "t1 fixed" || got.GetDemoUrl() != "https://live.example" || got.VideoUrl != nil || got.GetGithubUrl() != "https://github.com/a/b" || got.Description != "a description" || got.Status != "submitted" {
		t.Errorf("got %v", got)
	}
	if n := query[int](t, g.rig, `SELECT count(*) FROM hackathon_project WHERE id = $1 AND name = 't1 fixed' AND video_url IS NULL AND updated_at > now() - interval '1 minute'`, g.project["t1"]); n != 1 {
		t.Error("the row was not written")
	}
}

func TestAdminUpdateProjectEvictsWhatTheGalleryCached(t *testing.T) {
	t.Parallel()
	g := newGallery(t)
	_, _ = g.publicProjects(t, "", g.open, nil, nil)
	_, _ = g.projects(t, "", g.open)
	if _, err := g.update(t, "admin", &queryv1.HackathonContentServiceAdminUpdateProjectRequest{ProjectId: g.project["t1"], Name: ptr("renamed")}); err != nil {
		t.Fatal(err)
	}
	items, _ := g.publicProjects(t, "", g.open, nil, nil)
	all, _ := g.projects(t, "", g.open)
	if !slices.Contains(names(items), "renamed") || !slices.Contains(names(all), "renamed") {
		t.Errorf("public %q, projects %q", names(items), names(all))
	}
}

func TestAdminUpdateProjectRefusesWhatItShould(t *testing.T) {
	t.Parallel()
	g := newGallery(t)
	id := g.project["t1"]
	_, err := g.update(t, "admin", &queryv1.HackathonContentServiceAdminUpdateProjectRequest{ProjectId: "11111111-1111-4111-8111-111111111111", Name: ptr("x")})
	rpctest.Refused(t, "missing project", err, connect.CodeNotFound, "Project not found")

	_, err = g.update(t, "admin", &queryv1.HackathonContentServiceAdminUpdateProjectRequest{ProjectId: id, GithubUrl: ptr("not a url"), VideoUrl: ptr("also not")})
	invalid(t, "bad links", err, "Invalid URL", "Invalid URL")
	_, err = g.update(t, "admin", &queryv1.HackathonContentServiceAdminUpdateProjectRequest{ProjectId: id, Name: ptr("")})
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("an empty name: got %v, want invalid_argument", err)
	}

	_, err = g.update(t, "frank", &queryv1.HackathonContentServiceAdminUpdateProjectRequest{ProjectId: id, Name: ptr("x")})
	rpctest.Refused(t, "a hacker", err, connect.CodePermissionDenied, "Admin access required")
	g.admin(t, "volunteer", "volunteer")
	_, err = g.update(t, "volunteer", &queryv1.HackathonContentServiceAdminUpdateProjectRequest{ProjectId: id, Name: ptr("x")})
	rpctest.Refused(t, "a volunteer", err, connect.CodePermissionDenied, "Admin access required")
	g.admin(t, "tester", "bug_tester")
	_, err = g.update(t, "tester", &queryv1.HackathonContentServiceAdminUpdateProjectRequest{ProjectId: id, Name: ptr("x")})
	rpctest.Refused(t, "a bug tester", err, connect.CodePermissionDenied, "Bug testers have read-only access. Ask an admin to make this change.")
	if name := query[string](t, g.rig, `SELECT name FROM hackathon_project WHERE id = $1`, id); name != "t1" {
		t.Errorf("the project was renamed to %q", name)
	}
}

func (g gallery) withdraw(t *testing.T, id string, force bool) error {
	t.Helper()
	_, err := g.as("admin").AdminWithdrawProject(t.Context(), connect.NewRequest(&queryv1.HackathonContentServiceAdminWithdrawProjectRequest{ProjectId: id, Force: force}))
	return err
}

func (g gallery) audit(t *testing.T, id string) (severity, metadata string) {
	t.Helper()
	if err := g.pool.QueryRow(t.Context(), `SELECT severity::text, metadata::text FROM audit_logs WHERE action = 'hackathon.adminWithdrawProject' AND resource_id = $1 AND user_id = 'admin'`, id).Scan(&severity, &metadata); err != nil {
		t.Fatal(err)
	}
	return severity, metadata
}

func TestAdminWithdrawProjectPullsASubmissionBackToDraftAndAuditsIt(t *testing.T) {
	t.Parallel()
	g := newGallery(t)
	if err := g.withdraw(t, g.project["t1"], false); err != nil {
		t.Fatal(err)
	}
	var status string
	var submitted, withdrawn *time.Time
	if err := g.pool.QueryRow(t.Context(), `SELECT status, submitted_at, withdrawn_by_admin_at FROM hackathon_project WHERE id = $1`, g.project["t1"]).Scan(&status, &submitted, &withdrawn); err != nil {
		t.Fatal(err)
	}
	if status != "draft" || submitted != nil || withdrawn == nil {
		t.Errorf("status %q, submitted %v, withdrawn %v", status, submitted, withdrawn)
	}
	severity, metadata := g.audit(t, g.project["t1"])
	if severity != "warn" || !strings.Contains(metadata, `"forced": false`) || !strings.Contains(metadata, `"previousStatus": "submitted"`) || !strings.Contains(metadata, g.open) {
		t.Errorf("audit: %s %s", severity, metadata)
	}
}

// The participant path refuses once judging holds the project, but a plagiarised
// entry is exactly the case that arises after judging starts.
func TestAdminWithdrawProjectAsksForConfirmationBeforePullingAProjectOutOfJudging(t *testing.T) {
	t.Parallel()
	g := newGallery(t)
	const message = "This project is in judging. Withdrawing it removes it from judging and the results — confirm to continue."
	// In judging by status.
	rpctest.Refused(t, "judging by status", g.withdraw(t, g.project["t2"], false), connect.CodeAlreadyExists, message)
	// In judging because it was promoted into a live entry.
	entry := query[string](t, g.rig, `INSERT INTO judging_entry (hackathon_id, source, source_project_id, title, demo_links, technologies, universities, prize_categories)
		VALUES ($1, 'portal', $2, 't1', '{}', '{}', '{}', '{}') RETURNING id`, g.open, g.project["t1"])
	rpctest.Refused(t, "judging by entry", g.withdraw(t, g.project["t1"], false), connect.CodeAlreadyExists, message)
	if status := query[string](t, g.rig, `SELECT status FROM hackathon_project WHERE id = $1`, g.project["t1"]); status != "submitted" {
		t.Errorf("the refused withdrawal moved the project to %q", status)
	}

	// Forced: the entry goes with it, soft deleted, or judges keep seeing the project
	// and it can still be published as a placing.
	if err := g.withdraw(t, g.project["t1"], true); err != nil {
		t.Fatal(err)
	}
	var deleted *time.Time
	var by *string
	if err := g.pool.QueryRow(t.Context(), `SELECT deleted_at, deleted_by_id FROM judging_entry WHERE id = $1`, entry).Scan(&deleted, &by); err != nil {
		t.Fatal(err)
	}
	if deleted == nil || by == nil || *by != "admin" {
		t.Errorf("entry deleted %v by %v", deleted, by)
	}
	severity, metadata := g.audit(t, g.project["t1"])
	if severity != "critical" || !strings.Contains(metadata, `"forced": true`) {
		t.Errorf("audit: %s %s", severity, metadata)
	}
}

func TestAdminWithdrawProjectEvictsTheGalleryAndTheResults(t *testing.T) {
	t.Parallel()
	g := newGallery(t)
	_, _ = g.publicProjects(t, "", g.open, nil, nil)
	_, _ = g.projects(t, "", g.open)
	g.results(t, g.open)
	if err := g.withdraw(t, g.project["t1"], false); err != nil {
		t.Fatal(err)
	}
	items, _ := g.publicProjects(t, "", g.open, nil, nil)
	all, _ := g.projects(t, "", g.open)
	if slices.Contains(names(items), "t1") || slices.Contains(names(all), "t1") {
		t.Errorf("public %q, projects %q", names(items), names(all))
	}
	if _, ok := g.cacheHas("hackathon:" + g.open + ":results"); ok {
		t.Error("the results are still cached")
	}
}

func TestAdminWithdrawProjectRefusesWhatItShould(t *testing.T) {
	t.Parallel()
	g := newGallery(t)
	rpctest.Refused(t, "missing", g.withdraw(t, "11111111-1111-4111-8111-111111111111", false), connect.CodeNotFound, "Project not found")
	_, err := g.as("frank").AdminWithdrawProject(t.Context(), connect.NewRequest(&queryv1.HackathonContentServiceAdminWithdrawProjectRequest{ProjectId: g.project["t1"]}))
	rpctest.Refused(t, "a hacker", err, connect.CodePermissionDenied, "Admin access required")
}

// A legacy pool-dispatch result and room-judging placements, as the results tab
// reads them.
func (g gallery) seedResults(t *testing.T) {
	t.Helper()
	legacy := query[string](t, g.rig, `INSERT INTO judging_project (hackathon_id, source_project_id, name, table_number, team_members) VALUES ($1, NULL, 'Old judging name', 1, 'Ada, Grace') RETURNING id`, g.done)
	g.exec(t, `INSERT INTO hackathon_result (hackathon_id, project_id, source_project_id, track, placement, weighted_score, published_at) VALUES ($1, $2, NULL, 'overall', 2, 7.5, now())`, g.done, legacy)
	g.exec(t, `INSERT INTO hackathon_result (hackathon_id, project_id, source_project_id, track, placement, weighted_score, published_at) VALUES ($1, $2, $3, 'Best Data', 1, 9.25, now())`, g.done, legacy, g.project["t3"])
	g.exec(t, `INSERT INTO hackathon_result (hackathon_id, project_id, track, placement, published_at) VALUES ($1, $2, 'unpublished', 1, NULL)`, g.done, legacy)

	// Room judging, on the open edition: a portal entry from t1, a Devpost entry, an
	// entry an organiser pulled, an entry pulled from prizes, and an unpublished placing.
	entry := func(source string, project *string, title string, links []string, deleted, ineligible bool) string {
		if links == nil {
			links = []string{}
		}
		return query[string](t, g.rig, `INSERT INTO judging_entry (hackathon_id, source, source_project_id, title, submission_url, demo_links, technologies, universities, prize_categories, deleted_at, prize_ineligible_at)
			VALUES ($1, $2, $3, $4, $5, $6, '{}', '{}', '{}', CASE WHEN $7 THEN now() END, CASE WHEN $8 THEN now() END) RETURNING id`,
			g.open, source, project, title, "https://devpost.com/"+title, links, deleted, ineligible)
	}
	place := func(entryID, scope, label string, placement int, published bool) {
		g.exec(t, `INSERT INTO judging_placement (hackathon_id, entry_id, scope, scope_label, placement, score, published_at) VALUES ($1, $2, $3, $4, $5, 8.5, CASE WHEN $6 THEN now() END)`, g.open, entryID, scope, label, placement, published)
	}
	portal := entry("portal", ptr(g.project["t1"]), "Portal entry", []string{"https://repo", "https://slides"}, false, false)
	devpost := entry("devpost", nil, "Devpost entry", []string{"https://try-it-out", "https://other"}, false, false)
	pulled := entry("portal", ptr(g.project["t2"]), "Pulled entry", nil, true, false)
	ineligible := entry("devpost", nil, "Ineligible entry", nil, false, true)
	place(portal, "overall", "Overall", 1, true)
	place(devpost, "overall", "Overall", 2, true)
	place(portal, "challenge-1", "Best Use of Data", 1, true)
	place(devpost, "challenge-2", "alpha", 1, true)
	place(pulled, "overall", "Overall", 3, true)
	place(ineligible, "overall", "Overall", 4, true)
	place(devpost, "challenge-3", "Unpublished", 1, false)
}

func (g gallery) results(t *testing.T, hackathon string) []*queryv1.HackathonContentServiceResult {
	t.Helper()
	res, err := g.as("").GetResults(t.Context(), connect.NewRequest(&queryv1.HackathonContentServiceGetResultsRequest{HackathonId: hackathon}))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg.Items
}

func TestGetResultsReadsTheLegacyRowsOfAPastEdition(t *testing.T) {
	t.Parallel()
	g := newGallery(t)
	g.seedResults(t)
	got := g.results(t, g.done)
	if len(got) != 2 {
		t.Fatalf("got %d results, want the 2 published ones: %v", len(got), got)
	}
	// Overall first, then each scope by label.
	overall, track := got[0], got[1]
	if overall.Scope != "overall" || overall.ScopeLabel != "Overall" || overall.Placement != 2 || overall.ProjectName != "Old judging name" ||
		overall.GetTeamName() != "Ada, Grace" || overall.GithubUrl != nil || overall.DemoUrl != nil || overall.GetScore() != 7.5 || overall.EntryId != nil || overall.SubmissionUrl != nil {
		t.Errorf("overall = %v", overall)
	}
	// A result tied to a project that was filed through the portal names that
	// project and its team.
	if track.Scope != "Best Data" || track.ScopeLabel != "Best Data" || track.ProjectName != "t3" || track.GetTeamName() != "t3" || track.GetScore() != 9.25 {
		t.Errorf("track = %v", track)
	}
}

func TestGetResultsReadsPublishedPlacingsAndHidesWhatWasPulled(t *testing.T) {
	t.Parallel()
	g := newGallery(t)
	g.seedResults(t)
	got := g.results(t, g.open)
	var order []string
	for _, r := range got {
		order = append(order, fmt.Sprintf("%s/%d/%s", r.ScopeLabel, r.Placement, r.ProjectName))
	}
	// Overall first, then each scope by label, then by placing. The pulled entry, the
	// one pulled from prizes and the unpublished placing are gone.
	want := []string{"Overall/1/Portal entry", "Overall/2/Devpost entry", "alpha/1/Devpost entry", "Best Use of Data/1/Portal entry"}
	if !slices.Equal(order, want) {
		t.Fatalf("order = %q, want %q", order, want)
	}
	portal, devpost := got[0], got[1]
	// A portal entry's demo links also hold its repository and slides, so only its own
	// demo URL is a demo.
	if portal.GetEntryId() == "" || portal.GetTeamName() != "t1" || portal.DemoUrl != nil || portal.GetSubmissionUrl() != "https://devpost.com/Portal entry" || portal.GetScore() != 8.5 {
		t.Errorf("portal = %v", portal)
	}
	// A Devpost entry has nothing else to go on but its "Try it out" links.
	if devpost.GetDemoUrl() != "https://try-it-out" || devpost.TeamName != nil || devpost.GithubUrl != nil {
		t.Errorf("devpost = %v", devpost)
	}
}

// Sorted as String.prototype.localeCompare sorts: "alpha" before "Best", where a
// plain byte sort puts every capital first.
func TestGetResultsSortsLabelsTheWayLocaleCompareDoes(t *testing.T) {
	t.Parallel()
	g := newGallery(t)
	g.seedResults(t)
	got := g.results(t, g.open)
	if got[2].ScopeLabel != "alpha" || got[3].ScopeLabel != "Best Use of Data" {
		t.Errorf("labels = %q, %q", got[2].ScopeLabel, got[3].ScopeLabel)
	}
}

func TestGetResultsIsKeptUntilItsKeyIsEvicted(t *testing.T) {
	t.Parallel()
	g := newGallery(t)
	g.seedResults(t)
	before := len(g.results(t, g.open))
	g.exec(t, `UPDATE judging_placement SET published_at = NULL`)
	if after := len(g.results(t, g.open)); after != before {
		t.Errorf("unpublishing showed at once: %d results, was %d", after, before)
	}
	g.cache.Delete("hackathon:" + g.open + ":results")
	if after := len(g.results(t, g.open)); after != 0 {
		t.Errorf("after eviction: %d results, want none", after)
	}
}

func TestMyParticipantRecordIsTheCallersOwnRowWithItsTeam(t *testing.T) {
	t.Parallel()
	g := newGallery(t)
	g.exec(t, `UPDATE hackathon_participant SET shirt_size = 'M', first_name = 'Alice', food_group = 'Grains', dietary_restrictions = '{vegan,nut-free}', excitement = 9 WHERE id = $1`, g.participant["alice"])
	res, err := g.as("alice").MyParticipantRecord(t.Context(), connect.NewRequest(&queryv1.HackathonContentServiceMyParticipantRecordRequest{HackathonId: g.open}))
	if err != nil {
		t.Fatal(err)
	}
	got := res.Msg.Value
	if got.Id != g.participant["alice"] || got.UserId != "alice" || got.RegistrationStatus != "approved" || got.GetShirtSize() != "M" || got.GetFirstName() != "Alice" ||
		got.GetBloomRole() != "Grains" || !slices.Equal(got.DietaryRestrictions, []string{"vegan", "nut-free"}) || got.GetExcitement() != 9 || got.RegisteredAt == nil {
		t.Errorf("got %v", got)
	}
	if got.Team.GetId() != g.team["t1"] || got.Team.GetName() != "t1" || got.Team.GetCaptainId() != "alice" || got.Team.MaxMembers != 4 {
		t.Errorf("team = %v", got.Team)
	}
	// A solo registration has no team.
	res, _ = g.as("dan").MyParticipantRecord(t.Context(), connect.NewRequest(&queryv1.HackathonContentServiceMyParticipantRecordRequest{HackathonId: g.open}))
	if res.Msg.Value == nil || res.Msg.Value.Team != nil {
		t.Errorf("dan's record = %v", res.Msg.Value)
	}
}

func TestMyParticipantRecordIsEmptyForSomebodyWhoNeverRegisteredAndRefusesASignedOutCaller(t *testing.T) {
	t.Parallel()
	g := newGallery(t)
	res, err := g.as("frank").MyParticipantRecord(t.Context(), connect.NewRequest(&queryv1.HackathonContentServiceMyParticipantRecordRequest{HackathonId: g.open}))
	if err != nil || res.Msg.Value != nil {
		t.Errorf("got %v, %v", res, err)
	}
	_, err = g.as("").MyParticipantRecord(t.Context(), connect.NewRequest(&queryv1.HackathonContentServiceMyParticipantRecordRequest{HackathonId: g.open}))
	rpctest.Refused(t, "signed out", err, connect.CodeUnauthenticated, "Not authenticated")
}

// The gallery is one cached query behind one visibility check.
func TestGetPublicProjectsAndProjectsCostOneRoundTripBeyondTheVisibilityCheck(t *testing.T) {
	t.Parallel()
	g := newGallery(t)
	g.user(t, "viewer")
	if _, err := g.counted("viewer").GetPublicProjects(t.Context(), connect.NewRequest(&queryv1.HackathonContentServiceGetPublicProjectsRequest{HackathonId: g.open})); err != nil {
		t.Fatal(err)
	}
	// The visibility check, then the page with its teams: TypeScript read the same two.
	if n := g.roundTrips(); n != 2 {
		t.Errorf("a cold page took %d round trips, want 2", n)
	}
	if _, err := g.counted("viewer").GetPublicProjects(t.Context(), connect.NewRequest(&queryv1.HackathonContentServiceGetPublicProjectsRequest{HackathonId: g.open})); err != nil {
		t.Fatal(err)
	}
	if n := g.roundTrips(); n != 1 {
		t.Errorf("a cached page took %d round trips, want 1", n)
	}
}

// Every page is a slice of one cached list, so a caller cannot mint cache keys by
// choosing offsets.
func TestGetPublicProjectsPagesShareOneCacheEntry(t *testing.T) {
	t.Parallel()
	g := newGallery(t)
	g.user(t, "viewer")
	items, err := g.publicProjects(t, "viewer", g.open, ptr(int32(1)), ptr(int32(1)))
	if err != nil || !slices.Equal(names(items), []string{"t2"}) {
		t.Fatalf("page = %q, %v", names(items), err)
	}
	if items, err = g.publicProjects(t, "viewer", g.open, nil, ptr(int32(9999))); err != nil || len(items) != 0 {
		t.Errorf("past the end = %d items, %v", len(items), err)
	}
}
