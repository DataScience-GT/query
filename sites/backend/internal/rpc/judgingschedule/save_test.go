// ports: packages/api/src/.internal-tests/schedule-judges.test.ts (saving a schedule, and the backup solver)
package judgingschedule_test

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"

	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/judging/schedule"
)

// The window the saved schedule leaves room for: 18 slots of 10 minutes, after now.
func (r *rig) window() *queryv1.JudgingScheduleServiceTiming { return timing("16:00", "19:00") }

func (r *rig) preview(t *testing.T, as string, window *queryv1.JudgingScheduleServiceTiming) (*queryv1.JudgingScheduleServicePreviewResponse, error) {
	t.Helper()
	return call(t, r.as(as).Preview, &queryv1.JudgingScheduleServicePreviewRequest{HackathonId: r.hack, Timing: window})
}

func (r *rig) mustPreview(t *testing.T) *queryv1.JudgingScheduleServicePreviewResponse {
	t.Helper()
	res, err := r.preview(t, r.admin, r.window())
	if err != nil {
		t.Fatal(err)
	}
	if !res.Ok {
		t.Fatalf("the inventory fits the window: %v", res.Diagnostics)
	}
	return res
}

func (r *rig) save(t *testing.T, key string) (*queryv1.JudgingScheduleServiceSaveResponse, error) {
	t.Helper()
	return call(t, r.as(r.admin).Save, &queryv1.JudgingScheduleServiceSaveRequest{HackathonId: r.hack, Timing: r.window(), CandidateKey: key})
}

// saved is the judge of each presentation the save wrote, by project title and challenge.
func (r *rig) savedJudges() map[string]*string {
	rows, err := r.pool.Query(r.t.Context(), `SELECT e.title || ':' || c.label, a.assigned_judge_id::text
		FROM judging_appointment a JOIN judging_entry e ON e.id = a.entry_id JOIN judging_challenge c ON c.id = a.challenge_id`)
	if err != nil {
		r.t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]*string{}
	for rows.Next() {
		var key string
		var judge *string
		if err := rows.Scan(&key, &judge); err != nil {
			r.t.Fatal(err)
		}
		out[key] = judge
	}
	return out
}

func TestSaveGivesEveryPresentationAJudgeAsFarAsThereAreJudges(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.unsaved()
	preview := r.mustPreview(t)

	saved, err := r.save(t, preview.GetCandidateKey())
	if err != nil {
		t.Fatal(err)
	}

	if saved.Appointments != 4 || saved.Judged != 4 || saved.Solver != "ts" {
		t.Errorf("saved = %v", saved)
	}
	got := r.savedJudges()
	// Grace judges Acme's presentation; the three general ones are Ada's and Bea's.
	if j := got["Project 1:Acme"]; j == nil || *j != r.grace {
		t.Errorf("Acme's judge = %v", j)
	}
	for _, title := range []string{"Project 1:General", "Project 2:General", "Project 3:General"} {
		if j := got[title]; j == nil || (*j != r.ada && *j != r.bea) {
			t.Errorf("%s judge = %v", title, j)
		}
	}
	rows := r.audits("judging.schedule.save")
	if len(rows) != 1 || rows[0]["severity"] != "warn" || rows[0]["metadata"].(map[string]any)["judged"] != float64(4) {
		t.Errorf("audit = %v", rows)
	}
}

func TestSaveStillSavesWhenNoJudgeHasJoinedThePresentationsHaveNoneYet(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.unsaved()
	r.exec(`DELETE FROM judging_judge`)
	preview := r.mustPreview(t)

	saved, err := r.save(t, preview.GetCandidateKey())
	if err != nil {
		t.Fatal(err)
	}

	if saved.Appointments != 4 || saved.Judged != 0 {
		t.Errorf("saved = %v", saved)
	}
	for title, judge := range r.savedJudges() {
		if judge != nil {
			t.Errorf("%s has judge %s", title, *judge)
		}
	}
}

// problemFile is the CP-SAT problem file as the tests read it.
type problemFile struct {
	Fingerprint string `json:"fingerprint"`
	SlotCount   int    `json:"slotCount"`
	SameGap     int    `json:"sameGap"`
	CrossGap    int    `json:"crossGap"`
	Rooms       []struct {
		ID, ChallengeID, BuildingID string
	} `json:"rooms"`
	Tasks []struct {
		EntryID, ChallengeID string
		Sponsor              bool
	} `json:"tasks"`
	Judges []struct {
		ID           string   `json:"id"`
		Kind         string   `json:"kind"`
		RoomID       *string  `json:"roomId"`
		ChallengeIDs []string `json:"challengeIds"`
		Max          int      `json:"maxConsecutive"`
	} `json:"judges"`
}

func TestSavePutsTheJudgesInTheCPSATProblemAndSavesTheAssignmentsCPSATChose(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.unsaved()
	admin := r.as(r.admin)
	window := r.window()

	problem := mustCall(t, admin.CpsatProblem, &queryv1.JudgingScheduleServiceCpsatProblemRequest{HackathonId: r.hack, Timing: window})
	var file problemFile
	if err := json.Unmarshal([]byte(problem.Contents), &file); err != nil {
		t.Fatal(err)
	}
	if problem.Judges != 3 || len(file.Judges) != 3 {
		t.Fatalf("judges = %d in the answer, %d in the file", problem.Judges, len(file.Judges))
	}
	for _, j := range file.Judges {
		if j.ID == r.grace && (j.Kind != "guest" || j.RoomID == nil || *j.RoomID != r.a1 || !slices.Equal(j.ChallengeIDs, []string{r.acme})) {
			t.Errorf("Grace = %+v", j)
		}
	}

	// The in-app schedule with its judges, the two general judges swapped.
	preview := r.mustPreview(t)
	var placements []map[string]any
	var placed []schedule.Placement
	for _, a := range preview.Appointments {
		slot := int(a.StartsAt.AsTime().Sub(window.WindowStart.AsTime()).Minutes()) / 10
		placements = append(placements, map[string]any{"entryId": a.EntryId, "challengeId": a.ChallengeId, "roomId": a.RoomId, "slot": slot})
		placed = append(placed, schedule.Placement{EntryID: a.EntryId, ChallengeID: a.ChallengeId, RoomID: a.RoomId, Slot: slot})
	}
	inputs := schedule.PlanInputs{Slots: file.SlotCount, SameGap: file.SameGap, CrossGap: file.CrossGap}
	for _, room := range file.Rooms {
		inputs.Rooms = append(inputs.Rooms, schedule.PlanRoom{ID: room.ID, ChallengeID: room.ChallengeID, BuildingID: room.BuildingID})
	}
	for _, task := range file.Tasks {
		inputs.Tasks = append(inputs.Tasks, schedule.PlanTask{EntryID: task.EntryID, ChallengeID: task.ChallengeID, Sponsor: task.Sponsor})
	}
	var judges []schedule.JudgeInput
	for _, j := range file.Judges {
		judges = append(judges, schedule.JudgeInput{ID: j.ID, Kind: j.Kind, ChallengeIDs: j.ChallengeIDs, RoomID: j.RoomID, MaxConsecutive: j.Max})
	}
	var swapped []map[string]any
	chosen := map[string]string{}
	for _, a := range schedule.AssignJudges(inputs, placed, judges, nil).Assignment {
		judge := a.JudgeID
		switch judge {
		case r.ada:
			judge = r.bea
		case r.bea:
			judge = r.ada
		}
		swapped = append(swapped, map[string]any{"entryId": a.EntryID, "challengeId": a.ChallengeID, "judgeId": judge})
		chosen[a.EntryID+":"+a.ChallengeID] = judge
	}
	text := solution(map[string]any{"fingerprint": file.Fingerprint}, "feasible", placements, map[string]any{"assignments": swapped})

	checked := mustCall(t, admin.PreviewCpsat, &queryv1.JudgingScheduleServicePreviewCpsatRequest{HackathonId: r.hack, Timing: window, Solution: text})
	if j := checked.Judging; j.Judges != 3 || j.Presentations != 4 || j.Unassigned != 0 || j.Source != "cp-sat" {
		t.Errorf("judging = %v", j)
	}

	mustCall(t, admin.SaveCpsat, &queryv1.JudgingScheduleServiceSaveCpsatRequest{HackathonId: r.hack, Timing: window, Solution: text, CandidateKey: checked.CandidateKey})

	rows, err := r.pool.Query(t.Context(), `SELECT entry_id::text || ':' || challenge_id::text, assigned_judge_id::text FROM judging_appointment`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var key string
		var judge *string
		if err := rows.Scan(&key, &judge); err != nil {
			t.Fatal(err)
		}
		if judge == nil || *judge != chosen[key] {
			t.Errorf("%s: judge %v, want %s", key, judge, chosen[key])
		}
		n++
	}
	if n != 4 {
		t.Errorf("appointments = %d", n)
	}
	audit := r.audits("judging.schedule.save")
	if len(audit) != 1 || audit[0]["metadata"].(map[string]any)["solver"] != "cp-sat" || audit[0]["metadata"].(map[string]any)["judges"] != "cp-sat" {
		t.Errorf("audit = %v", audit)
	}
}

// misses is a built-in solver that gives up without a proof.
func misses(r *rig) func(schedule.PlanInputs) (schedule.SolverResult, error) {
	return func(schedule.PlanInputs) (schedule.SolverResult, error) {
		return schedule.SolverResult{PlanResult: schedule.PlanResult{Diagnostics: []schedule.PlanDiagnostic{
			{Kind: schedule.DiagnosticUnplaced, EntryID: r.e1, ChallengeID: r.general},
		}}}, nil
	}
}

// throws is a built-in solver that breaks one of its own checks.
func throws(schedule.PlanInputs) (schedule.SolverResult, error) {
	return schedule.SolverResult{}, errors.New("aamoghCPSolver built a schedule that breaks its own rules")
}

// backupRig is a rig with no schedule saved, so the planner has one to build.
func backupRig(t *testing.T, opts ...option) *rig {
	t.Helper()
	r := newRig(t, opts...)
	r.unsaved()
	return r
}

func TestPreviewBuildsWithTheBuiltInSolverAloneWhenItFindsASchedule(t *testing.T) {
	t.Parallel()
	r := backupRig(t, withCPSAT)
	built := r.mustPreview(t)
	if built.Solver != "ts" || len(r.cp.calls()) != 0 {
		t.Errorf("solver = %q, CP-SAT started %d times", built.Solver, len(r.cp.calls()))
	}
}

func TestPreviewNeverStartsCPSATAMissSaysABackupIsPossibleAndThatIsAll(t *testing.T) {
	t.Parallel()
	r := backupRig(t, withCPSAT)
	r.svc.SetSolver(misses(r))

	built, err := r.preview(t, r.admin, r.window())
	if err != nil {
		t.Fatal(err)
	}

	if built.Ok || !built.BackupPossible || len(built.Diagnostics) != 1 || !strings.Contains(built.Diagnostics[0], "No schedule fits every presentation") || len(r.cp.calls()) != 0 {
		t.Errorf("preview = %v, CP-SAT started %d times", built, len(r.cp.calls()))
	}
}

func TestPreviewSaysNoBackupIsPossibleWhenThisServerCannotRunCPSAT(t *testing.T) {
	t.Parallel()
	r := backupRig(t)
	r.svc.SetSolver(misses(r))
	built, err := r.preview(t, r.admin, r.window())
	if err != nil {
		t.Fatal(err)
	}
	if built.Ok || built.BackupPossible {
		t.Errorf("preview = %v", built)
	}
}

func TestPreviewSaysNoBackupIsPossibleForAProofThatNoScheduleFits(t *testing.T) {
	t.Parallel()
	r := backupRig(t, withCPSAT)
	r.svc.SetSolver(func(schedule.PlanInputs) (schedule.SolverResult, error) {
		return schedule.SolverResult{PlanResult: schedule.PlanResult{Diagnostics: []schedule.PlanDiagnostic{
			{Kind: schedule.DiagnosticCapacity, ChallengeID: r.general, Presentations: 9, Rooms: 2, Capacity: 4},
		}}}, nil
	})
	built, err := r.preview(t, r.admin, r.window())
	if err != nil {
		t.Fatal(err)
	}
	if built.Ok || built.BackupPossible || len(built.Diagnostics) != 1 || !strings.Contains(built.Diagnostics[0], "hold 4 in this window") || len(r.cp.calls()) != 0 {
		t.Errorf("preview = %v", built)
	}
}

func TestPreviewAnswersAMissNotAnErrorWhenTheSolverThrowsAndCPSATCanRun(t *testing.T) {
	t.Parallel()
	r := backupRig(t, withCPSAT)
	r.svc.SetSolver(throws)

	built, err := r.preview(t, r.admin, r.window())
	if err != nil {
		t.Fatal(err)
	}

	if built.Ok || !built.BackupPossible || !slices.Equal(built.Diagnostics, []string{"The built-in solver stopped on an internal error."}) || len(r.cp.calls()) != 0 {
		t.Errorf("preview = %v", built)
	}
}

func TestPreviewRefusesWithOneClearMessageWhenTheSolverThrowsAndCPSATCannotRun(t *testing.T) {
	t.Parallel()
	r := backupRig(t)
	r.svc.SetSolver(throws)
	_, err := r.preview(t, r.admin, r.window())
	refused(t, err, connect.CodeFailedPrecondition, "The built-in solver stopped on an internal error and this server cannot run the backup solver, CP-SAT.")
}

func TestPreviewSaysSoAndStartsNothingWhenNoProjectIsEnteredYet(t *testing.T) {
	t.Parallel()
	r := backupRig(t, withCPSAT)
	r.exec(`DELETE FROM judging_entry_challenge`)
	_, err := r.preview(t, r.admin, r.window())
	refused(t, err, connect.CodeFailedPrecondition, "No project is entered in a scheduled challenge yet. Import or promote projects, then build the schedule.")
	if len(r.cp.calls()) != 0 {
		t.Errorf("CP-SAT started %d times", len(r.cp.calls()))
	}
}

func (r *rig) solve(t *testing.T, as string) (*queryv1.JudgingScheduleServiceSolveCpsatResponse, error) {
	t.Helper()
	return call(t, r.as(as).SolveCpsat, &queryv1.JudgingScheduleServiceSolveCpsatRequest{HackathonId: r.hack, Timing: r.window()})
}

// builtInSchedule is the schedule the built-in solver builds, as CP-SAT would print it.
func (r *rig) builtInSchedule(t *testing.T) []map[string]any {
	t.Helper()
	var placements []map[string]any
	for _, a := range r.mustPreview(t).Appointments {
		placements = append(placements, map[string]any{"entryId": a.EntryId, "challengeId": a.ChallengeId, "roomId": a.RoomId, "slot": a.Slot})
	}
	return placements
}

// prints is what cpsat.py prints for status and placements, answering the problem it
// was given.
func prints(status string, placements []map[string]any) func(map[string]any) (int, string) {
	return func(problem map[string]any) (int, string) {
		extra := map[string]any{}
		if status == "infeasible" {
			extra["reasons"] = []string{"Not enough room slots."}
		}
		return 0, solution(problem, status, placements, extra)
	}
}

func TestSolveCpsatBuildsTheScheduleWithCPSATNamesTheSolverAndSaveCpsatWritesIt(t *testing.T) {
	t.Parallel()
	r := backupRig(t, withCPSAT)
	placements := r.builtInSchedule(t)
	r.svc.SetSolver(misses(r))
	r.cp.answer = prints("feasible", placements)

	missed, err := r.preview(t, r.admin, r.window())
	if err != nil || missed.Ok || !missed.BackupPossible || len(r.cp.calls()) != 0 {
		t.Fatalf("preview = %v, %v, CP-SAT started %d times", missed, err, len(r.cp.calls()))
	}

	built, err := r.solve(t, r.admin)
	if err != nil {
		t.Fatal(err)
	}

	if built.Solver != "cp-sat" || len(built.Appointments) != 4 || built.SolverStatus != "feasible" || built.Judging.Presentations != 4 {
		t.Errorf("built = %v", built)
	}
	// It was given the problem with the judges, no schedule to start from, and the
	// default time limit.
	calls := r.cp.calls()
	if len(calls) != 1 || r.cp.seconds[0] != "20" || len(calls[0]["tasks"].([]any)) != 4 || calls[0]["hint"] != nil {
		t.Fatalf("calls = %v, seconds %v", calls, r.cp.seconds)
	}
	var ids []string
	for _, j := range calls[0]["judges"].([]any) {
		ids = append(ids, j.(map[string]any)["id"].(string))
	}
	if slices.Sort(ids); !slices.Equal(ids, slices.Sorted(slices.Values([]string{r.ada, r.bea, r.grace}))) {
		t.Errorf("judges = %v", ids)
	}

	// What came back is what SaveCpsat checks and writes.
	mustCall(t, r.as(r.admin).SaveCpsat, &queryv1.JudgingScheduleServiceSaveCpsatRequest{HackathonId: r.hack, Timing: r.window(), Solution: built.Solution, CandidateKey: built.CandidateKey})
	rows := r.audits("judging.schedule.save")
	if len(rows) != 1 || rows[0]["metadata"].(map[string]any)["solver"] != "cp-sat" {
		t.Errorf("audit = %v", rows)
	}
}

func TestSolveCpsatRunsWhenTheSolverThrowsWithNoScheduleToStartFrom(t *testing.T) {
	t.Parallel()
	r := backupRig(t, withCPSAT)
	r.cp.answer = prints("optimal", r.builtInSchedule(t))
	r.svc.SetSolver(throws)

	built, err := r.solve(t, r.admin)
	if err != nil {
		t.Fatal(err)
	}
	if built.Solver != "cp-sat" || built.SolverStatus != "optimal" || r.cp.calls()[0]["hint"] != nil {
		t.Errorf("built = %v, hint %v", built, r.cp.calls()[0]["hint"])
	}
}

func TestSolveCpsatStartsFromTheBuiltInSolversScheduleWhenItHasOne(t *testing.T) {
	t.Parallel()
	r := backupRig(t, withCPSAT)
	r.cp.answer = prints("optimal", r.builtInSchedule(t))
	if _, err := r.solve(t, r.admin); err != nil {
		t.Fatal(err)
	}
	if hint, _ := r.cp.calls()[0]["hint"].([]any); len(hint) != 4 {
		t.Errorf("hint = %v", r.cp.calls()[0]["hint"])
	}
}

func TestSolveCpsatTellsTheOrganiserWhyCPSATFoundNone(t *testing.T) {
	t.Parallel()
	r := backupRig(t, withCPSAT)
	r.svc.SetSolver(misses(r))

	r.cp.answer = prints("infeasible", []map[string]any{})
	_, err := r.solve(t, r.admin)
	refused(t, err, connect.CodeInvalidArgument, "CP-SAT proved no schedule fits this window and these rooms. Not enough room slots. Widen the window, shorten the slots or add rooms.")

	r.cp.answer = func(map[string]any) (int, string) { return 3, "" }
	_, err = r.solve(t, r.admin)
	refused(t, err, connect.CodeInvalidArgument, "CP-SAT ran out of time before finding a schedule. Give it more seconds, or download the problem and run the script with a larger --time-limit.")

	r.cp.answer = func(map[string]any) (int, string) { return 1, "" }
	_, err = r.solve(t, r.admin)
	refused(t, err, connect.CodeInvalidArgument, "CP-SAT stopped with exit code 1.")
}

func TestSolveCpsatIsRefusedWhenThisServerCannotRunCPSAT(t *testing.T) {
	t.Parallel()
	r := backupRig(t)
	_, err := r.solve(t, r.admin)
	refused(t, err, connect.CodeFailedPrecondition, "CP-SAT is not installed on this server. Download the problem and run the script instead.")
}

func TestSolveCpsatCannotBeStartedByABugTesterWhoMayStillPreview(t *testing.T) {
	t.Parallel()
	r := backupRig(t, withCPSAT)
	r.svc.SetSolver(misses(r))
	tester := r.person("bug_tester")

	missed, err := r.preview(t, tester, r.window())
	if err != nil || missed.Ok || !missed.BackupPossible {
		t.Fatalf("preview = %v, %v", missed, err)
	}
	_, err = r.solve(t, tester)
	refused(t, err, connect.CodePermissionDenied, "Bug testers have read-only access. Ask an admin to make this change.")
	if len(r.cp.calls()) != 0 {
		t.Errorf("CP-SAT started %d times", len(r.cp.calls()))
	}
}

func TestSolveCpsatRefusesASecondRunForTheEditionWhileOneIsGoing(t *testing.T) {
	t.Parallel()
	r := backupRig(t, withCPSAT)
	r.cp.answer = prints("feasible", r.builtInSchedule(t))
	r.cp.hold = make(chan struct{})
	first := make(chan *queryv1.JudgingScheduleServiceSolveCpsatResponse, 1)
	go func() {
		res, _ := r.solve(t, r.person("admin"))
		first <- res
	}()
	<-r.cp.arrived

	// Another organiser, the same edition.
	_, err := r.solve(t, r.person("admin"))
	refused(t, err, connect.CodeResourceExhausted, "A backup run is already going for this event. Wait for it to finish, then try again.")
	if len(r.cp.calls()) != 1 {
		t.Errorf("CP-SAT started %d times", len(r.cp.calls()))
	}

	close(r.cp.hold)
	if res := <-first; res == nil || res.Solver != "cp-sat" {
		t.Errorf("first run = %v", res)
	}

	// Done: the next one runs.
	if res, err := r.solve(t, r.person("admin")); err != nil || res.Solver != "cp-sat" || len(r.cp.calls()) != 2 {
		t.Errorf("next run = %v, %v, CP-SAT started %d times", res, err, len(r.cp.calls()))
	}
}

func TestSolveCpsatLetsTheNextRunStartAfterOneThatCrashed(t *testing.T) {
	t.Parallel()
	r := backupRig(t, withCPSAT)
	placements := r.builtInSchedule(t)
	r.cp.answer = func(map[string]any) (int, string) { return 1, "" }
	if _, err := r.solve(t, r.admin); err == nil {
		t.Fatal("a crash was answered")
	}

	r.cp.answer = prints("feasible", placements)
	if res, err := r.solve(t, r.admin); err != nil || res.Solver != "cp-sat" {
		t.Errorf("next run = %v, %v", res, err)
	}
}

func TestSolveCpsatLimitsEachPersonToAFewRunsInARow(t *testing.T) {
	t.Parallel()
	r := backupRig(t, withCPSAT)
	r.cp.answer = func(map[string]any) (int, string) { return 3, "" }
	impatient := r.person("admin")

	for range 5 {
		_, err := r.solve(t, impatient)
		refused(t, err, connect.CodeInvalidArgument, "CP-SAT ran out of time before finding a schedule. Give it more seconds, or download the problem and run the script with a larger --time-limit.")
	}
	_, err := r.solve(t, impatient)
	refused(t, err, connect.CodeResourceExhausted, "Too many backup runs in a row. Wait a minute, then try again.")
	if len(r.cp.calls()) != 5 {
		t.Errorf("CP-SAT started %d times", len(r.cp.calls()))
	}

	// Someone else is not held to it.
	_, err = r.solve(t, r.person("admin"))
	refused(t, err, connect.CodeInvalidArgument, "CP-SAT ran out of time before finding a schedule. Give it more seconds, or download the problem and run the script with a larger --time-limit.")
}
