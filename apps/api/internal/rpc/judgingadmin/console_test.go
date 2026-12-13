// ports: none, new in the Go backend. The flow is the one the plan's result line names: import the Devpost fixture, create rooms, open judging, reopen a grade.
package judgingadmin_test

import (
	"encoding/json"
	"os"
	"testing"

	"connectrpc.com/connect"

	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
)

// fixture is the Devpost export the intake tests read, and how many projects it holds.
func fixture(t *testing.T) (csv string, projects int) {
	t.Helper()
	raw, err := os.ReadFile("../../judging/intake/testdata/devpost_fixture.csv")
	if err != nil {
		t.Fatal(err)
	}
	golden, err := os.ReadFile("../../judging/intake/testdata/golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var g struct {
		Export struct{ Projects []json.RawMessage }
	}
	if err := json.Unmarshal(golden, &g); err != nil {
		t.Fatal(err)
	}
	return string(raw), len(g.Export.Projects)
}

func TestAnOrganizerImportsTheFixtureBuildsRoomsOpensJudgingAndReopensAGrade(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin := r.organiser("organizer")
	h := r.hackathon("Hacklytics 2027")
	csv, projects := fixture(t)

	imported, err := admin.ImportDevpost(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceImportDevpostRequest{HackathonId: h, Csv: csv}))
	if err != nil {
		t.Fatal(err)
	}
	if imported.Msg.Mode != "replace" || int(imported.Msg.Imported) != projects || imported.Msg.FileTag == "" || int(imported.Msg.Bytes) != len(csv) {
		t.Fatalf("import = %v", imported.Msg)
	}
	// The file holds hackers' emails: the audit row keeps counts and a tag of it.
	a := r.audits("judging.importDevpost")
	if len(a) != 1 || a[0].severity != "critical" || a[0].metadata["fileTag"] != imported.Msg.FileTag || a[0].metadata["requestedMode"] != "automatic" {
		t.Errorf("audit = %+v", a)
	}

	general := r.id(`SELECT id FROM judging_challenge WHERE hackathon_id = $1 AND label = 'General'`, h)
	building, err := admin.CreateBuilding(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceCreateBuildingRequest{HackathonId: h, Name: "  Klaus  "}))
	if err != nil || building.Msg.Name != "Klaus" {
		t.Fatalf("building = %v, %v", building, err)
	}
	room, err := admin.CreateRoom(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceCreateRoomRequest{HackathonId: h, Name: "Room 1", ChallengeId: general, BuildingId: &building.Msg.Id}))
	if err != nil || room.Msg.Kind != "room" || room.Msg.DisplayOrder != 0 {
		t.Fatalf("room = %v, %v", room, err)
	}

	// Judging does not open without a rating to give.
	_, err = admin.SetState(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceSetStateRequest{HackathonId: h, State: "open"}))
	if code(err) != connect.CodeFailedPrecondition {
		t.Fatalf("opening with no rubric: %v", err)
	}
	if _, err := admin.SaveRubric(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceSaveRubricRequest{HackathonId: h, Items: []*queryv1.JudgingAdminServiceRubricInput{{Kind: "rating", Label: "Craft"}}})); err != nil {
		t.Fatal(err)
	}
	opened, err := admin.SetState(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceSetStateRequest{HackathonId: h, State: "open"}))
	if err != nil || opened.Msg.State != "open" || opened.Msg.OpenedAt == nil || opened.Msg.ClosedAt != nil {
		t.Fatalf("opened = %v, %v", opened, err)
	}

	overview, err := admin.Overview(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceOverviewRequest{HackathonId: h}))
	if err != nil {
		t.Fatal(err)
	}
	counts := overview.Msg.Counts
	if int(counts.Entries.Devpost) != projects || counts.Entries.Portal != 0 || counts.Entries.Removed != 0 || counts.Rooms.Active != 1 || counts.Rubric.Ratings != 1 {
		t.Errorf("counts = %v, want %d projects, 1 room and 1 rating", counts, projects)
	}
	if overview.Msg.Config.State != "open" || overview.Msg.Hackathon.Name != "Hacklytics 2027" || overview.Msg.Locks.Structure {
		t.Errorf("overview = %v", overview.Msg)
	}
	if overview.Msg.Locks.Rubric == nil {
		t.Error("the rubric should be fixed once judging is open")
	}

	// A judge grades a project, and the organizer reopens the grade.
	r.exec(`INSERT INTO "user" (id, email) VALUES ('judge', 'judge@example.test')`)
	judge := r.judge(h, "judge")
	entry := r.id(`SELECT id FROM judging_entry WHERE hackathon_id = $1 LIMIT 1`, h)
	item := r.id(`SELECT id FROM judging_rubric_item WHERE hackathon_id = $1`, h)
	evaluation := r.evaluation(h, judge, entry, general, item)
	reopened, err := admin.ReopenGrade(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceReopenGradeRequest{HackathonId: h, EvaluationId: evaluation}))
	if err != nil || !reopened.Msg.Reopened {
		t.Fatalf("reopened = %v, %v", reopened, err)
	}
	if n := r.count(`SELECT count(*) FROM judging_evaluation WHERE hackathon_id = $1`, h); n != 0 {
		t.Errorf("%d evaluations are left", n)
	}
}

func TestInitializeGroupsMakesTheStarterGroupsOnce(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin := r.organiser("organizer")
	h := r.hackathon("Groups")
	initialize := func() bool {
		res, err := admin.InitializeGroups(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceInitializeGroupsRequest{HackathonId: h}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg.Created
	}
	if !initialize() {
		t.Error("the first call made nothing")
	}
	if got := r.strings(`SELECT label FROM judging_challenge WHERE hackathon_id = $1 ORDER BY display_order`, h); len(got) != 2 || got[0] != "General" || got[1] != "MLH Challenges" {
		t.Errorf("groups = %v", got)
	}
	r.exec(`DELETE FROM judging_challenge WHERE hackathon_id = $1`, h)
	if initialize() {
		t.Error("a second call made them again after an organizer deleted them")
	}
}

func TestChecklistCountsWhatIsDone(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin := r.organiser("organizer")
	h := r.hackathon("Checklist")
	check := func() *queryv1.JudgingAdminServiceChecklistResponse {
		res, err := admin.Checklist(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceChecklistRequest{HackathonId: h}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg
	}
	before := check()
	if before.Total != 7 || before.Items[0].Key != "projects" || before.Items[0].Done {
		t.Fatalf("checklist = %v", before)
	}
	r.entry(h, "Tidewater")
	after := check()
	if !after.Items[0].Done || after.Done <= before.Done {
		t.Errorf("done went from %d to %d with a project in; items = %v", before.Done, after.Done, after.Items)
	}
	_, err := admin.Checklist(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceChecklistRequest{HackathonId: uuidOf(404)}))
	if code(err) != connect.CodeNotFound {
		t.Errorf("checklist of a missing edition: %v", err)
	}
}

func TestPromoteSubmissionsCopiesPortalSubmissionsAndAuditsTheCounts(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin := r.organiser("organizer")
	h := r.hackathon("Promote")
	res, err := admin.PromoteSubmissions(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServicePromoteSubmissionsRequest{HackathonId: h}))
	if err != nil {
		t.Fatal(err)
	}
	if res.Msg.Promoted != 0 || res.Msg.AlreadyPromoted != 0 {
		t.Errorf("res = %v", res.Msg)
	}
	if a := r.audits("judging.promoteSubmissions"); len(a) != 1 || a[0].severity != "warn" {
		t.Errorf("audit = %+v", a)
	}
}
