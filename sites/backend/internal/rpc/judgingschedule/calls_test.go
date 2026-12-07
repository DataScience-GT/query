// ports: none, the methods the TypeScript tests reached only through the planner
package judgingschedule_test

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"

	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/judging"
	"github.com/DataScience-GT/query/sites/backend/internal/judging/schedule"
)

func TestDropDeletesTheSavedScheduleAndItsAppointmentsAndAuditsIt(t *testing.T) {
	t.Parallel()
	r := newRig(t)

	res, err := call(t, r.as(r.admin).Drop, &queryv1.JudgingScheduleServiceDropRequest{HackathonId: r.hack})
	if err != nil {
		t.Fatal(err)
	}

	if res.ScheduleId != r.schedule || res.Appointments != 4 {
		t.Errorf("dropped = %v", res)
	}
	if n := r.count(`SELECT count(*) FROM judging_schedule`) + r.count(`SELECT count(*) FROM judging_appointment`); n != 0 {
		t.Errorf("%d rows left", n)
	}
	rows := r.audits("judging.schedule.drop")
	if len(rows) != 1 || rows[0]["severity"] != "warn" {
		t.Errorf("audit = %v", rows)
	}
}

func TestDropRefusesWithoutAScheduleAndOnceTheFirstResultIsIn(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.exec(`UPDATE judging_schedule SET first_result_at = $1`, r.now)
	_, err := call(t, r.as(r.admin).Drop, &queryv1.JudgingScheduleServiceDropRequest{HackathonId: r.hack})
	refused(t, err, connect.CodeAlreadyExists, "Judges have submitted results against this schedule, so it can no longer be dropped. Move appointments one at a time instead.")
	if n := r.count(`SELECT count(*) FROM judging_appointment`); n != 4 {
		t.Errorf("%d appointments left", n)
	}

	r.exec(`UPDATE judging_schedule SET first_result_at = NULL`)
	r.unsaved()
	_, err = call(t, r.as(r.admin).Drop, &queryv1.JudgingScheduleServiceDropRequest{HackathonId: r.hack})
	refused(t, err, connect.CodeNotFound, "No schedule is saved for this hackathon. Preview one and save it first.")
}

func TestARequestsTimingIsRefusedWithEveryProblemItHas(t *testing.T) {
	t.Parallel()
	r := backupRig(t)
	bad := timing("16:00", "15:30")
	bad.SameBuildingBreakMinutes, bad.CrossBuildingBreakMinutes = ptr(int32(30)), ptr(int32(10))

	_, err := r.preview(t, r.admin, bad)

	var ce *connect.Error
	if !asConnect(err, &ce) || ce.Code() != connect.CodeInvalidArgument {
		t.Fatalf("err = %v", err)
	}
	for _, problem := range []string{"End the judging window after it starts.", "The break for changing buildings cannot be shorter than the break within one building."} {
		if !strings.Contains(err.Error(), problem) {
			t.Errorf("%q is not in %v", problem, err)
		}
	}
}

func asConnect(err error, target **connect.Error) bool { return errors.As(err, target) }

func TestPreviewAndSaveRefuseAWindowThatHasStartedAndAScheduleThatIsSaved(t *testing.T) {
	t.Parallel()
	r := backupRig(t)
	_, err := r.preview(t, r.admin, timing("14:30", "17:30"))
	refused(t, err, connect.CodeInvalidArgument, "The judging window has already started. Pick a start time in the future.")
	_, err = call(t, r.as(r.admin).Save, &queryv1.JudgingScheduleServiceSaveRequest{HackathonId: r.hack, Timing: timing("14:30", "17:30"), CandidateKey: strings.Repeat("0", 64)})
	refused(t, err, connect.CodeInvalidArgument, "The judging window has already started. Pick a start time in the future.")

	preview := r.mustPreview(t)
	if _, err := r.save(t, preview.GetCandidateKey()); err != nil {
		t.Fatal(err)
	}
	const exists = "A schedule is already saved. Move appointments one at a time, or drop it before building a new one."
	_, err = r.preview(t, r.admin, r.window())
	refused(t, err, connect.CodeAlreadyExists, exists)
	_, err = r.save(t, preview.GetCandidateKey())
	refused(t, err, connect.CodeAlreadyExists, exists)
	if n := r.count(`SELECT count(*) FROM judging_appointment`); n != 4 {
		t.Errorf("%d appointments", n)
	}
}

func TestSaveRefusesAKeyThatIsNotTheScheduleItWouldWrite(t *testing.T) {
	t.Parallel()
	r := backupRig(t)
	_, err := r.save(t, strings.Repeat("0", 64))
	refused(t, err, connect.CodeAlreadyExists, "Projects, rooms, tables, judges or timing changed since this preview, so it is not the schedule that would be saved. Preview again and check it before saving.")
	_, err = r.save(t, "not a key")
	if ce := new(*connect.Error); !asConnect(err, ce) || (*ce).Code() != connect.CodeInvalidArgument {
		t.Errorf("a malformed key: %v", err)
	}
}

func TestSaveRefusesWhenTheProjectsMovedBetweenTheSolveAndTheWrite(t *testing.T) {
	t.Parallel()
	var r *rig
	var once sync.Once
	r = backupRig(t, withDB(func(pool *pgxpool.Pool) judging.DB {
		// A project leaves the challenge between the solve and the lock.
		return hookDB{Pool: pool, before: func() {
			once.Do(func() {
				r.exec(`DELETE FROM judging_entry_challenge WHERE entry_id = $1 AND challenge_id = $2`, r.e3, r.general)
			})
		}}
	}))
	preview := r.mustPreview(t)
	_, err := r.save(t, preview.GetCandidateKey())
	refused(t, err, connect.CodeAlreadyExists, "Projects, rooms or tables changed while the schedule was being saved. Preview again and check it before saving.")
	if n := r.count(`SELECT count(*) FROM judging_schedule`); n != 0 {
		t.Errorf("%d schedules written", n)
	}
}

func TestSaveNeedsAYesToShortenedBreaks(t *testing.T) {
	t.Parallel()
	r := backupRig(t)
	// The built-in solver finds a schedule that changes building on the shorter break.
	r.svc.SetSolver(func(in schedule.PlanInputs) (schedule.SolverResult, error) {
		res, err := schedule.AamoghCPSolver(in)
		res.Relaxed = true
		res.ReducedBreaks = []schedule.ReducedBreak{{EntryID: r.e1, FromRoomID: r.g1, ToRoomID: r.a1, Gap: 1}}
		return res, err
	})
	preview := r.mustPreview(t)
	if !preview.Relaxed || len(preview.ReducedBreaks) != 1 {
		t.Fatalf("preview = %v", preview)
	}

	_, err := r.save(t, preview.GetCandidateKey())
	refused(t, err, connect.CodeFailedPrecondition, "This schedule gives 1 change of building only the 10-minute break. Confirm the shorter breaks to save it.")

	saved, err := call(t, r.as(r.admin).Save, &queryv1.JudgingScheduleServiceSaveRequest{HackathonId: r.hack, Timing: r.window(), CandidateKey: preview.GetCandidateKey(), AcknowledgeReducedBreaks: true})
	if err != nil || !saved.Relaxed || saved.ReducedBreaks != 1 {
		t.Fatalf("saved = %v, %v", saved, err)
	}
	if n := r.count(`SELECT count(*) FROM judging_schedule WHERE reduced_breaks_acknowledged_at IS NOT NULL`); n != 1 {
		t.Errorf("the yes was not kept")
	}
}

func TestCpsatProblemIsTheFileToRunOnALaptopWithTheBuiltInScheduleAsTheHint(t *testing.T) {
	t.Parallel()
	r := backupRig(t)

	problem := mustCall(t, r.as(r.admin).CpsatProblem, &queryv1.JudgingScheduleServiceCpsatProblemRequest{HackathonId: r.hack, Timing: r.window()})

	if problem.FileName != "problem.json" || problem.Command != "uv run sites/cpsat/cpsat.py problem.json -o solution.json" ||
		problem.Presentations != 4 || !problem.Hinted || problem.Judges != 3 {
		t.Errorf("problem = %v", problem)
	}
	var file struct {
		Hint []any `json:"hint"`
	}
	if err := json.Unmarshal([]byte(problem.Contents), &file); err != nil || len(file.Hint) != 4 {
		t.Errorf("hint = %v, %v", file.Hint, err)
	}
	if !strings.HasPrefix(problem.Contents, "{\n  \"format\"") {
		t.Errorf("the file is not indented: %.40q", problem.Contents)
	}
}

func TestCpsatAvailabilityIsWhetherThisServerCanRunCPSAT(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		opts []option
		want bool
	}{{"without", nil, false}, {"with", []option{withCPSAT}, true}} {
		r := newRig(t, tc.opts...)
		got := mustCall(t, r.as(r.admin).CpsatAvailability, &queryv1.JudgingScheduleServiceCpsatAvailabilityRequest{HackathonId: r.hack})
		if got.Available != tc.want {
			t.Errorf("%s: available = %v", tc.name, got.Available)
		}
	}
}

func TestPreviewCpsatAndSaveCpsatRefuseAFileThatIsNotTheCurrentProblemsAnswer(t *testing.T) {
	t.Parallel()
	r := backupRig(t)
	admin := r.as(r.admin)
	check := func(text string) error {
		_, err := call(t, admin.PreviewCpsat, &queryv1.JudgingScheduleServicePreviewCpsatRequest{HackathonId: r.hack, Timing: r.window(), Solution: text})
		return err
	}
	refused(t, check("not json"), connect.CodeInvalidArgument, "That file is not JSON. Upload the solution.json the script wrote.")
	refused(t, check(`{"format":"query-judging-schedule-solution","version":1,"fingerprint":"stale","status":"optimal","relaxed":false,"placements":[]}`),
		connect.CodeInvalidArgument, "Projects, rooms, tables or timing changed since that problem was downloaded. Download it again and re-run the script.")

	// A real answer, saved under another key than the one it was checked as.
	var file problemFile
	problem := mustCall(t, admin.CpsatProblem, &queryv1.JudgingScheduleServiceCpsatProblemRequest{HackathonId: r.hack, Timing: r.window()})
	if err := json.Unmarshal([]byte(problem.Contents), &file); err != nil {
		t.Fatal(err)
	}
	text := solution(map[string]any{"fingerprint": file.Fingerprint}, "feasible", r.builtInSchedule(t), nil)
	_, err := call(t, admin.SaveCpsat, &queryv1.JudgingScheduleServiceSaveCpsatRequest{HackathonId: r.hack, Timing: r.window(), Solution: text, CandidateKey: strings.Repeat("0", 64)})
	refused(t, err, connect.CodeAlreadyExists, "This is not the schedule that was previewed. Upload the solution again and check it before saving.")
}

func TestGetListsTheRoomsThatAreNotArchivedWithWhoIsInThemAndThePresentationsWithNoAppointment(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.exec(`UPDATE judging_room SET archived_at = $2 WHERE id = $1`, r.a2, r.now)
	r.sit(r.ada, r.g1, 30*time.Second, nil)
	late := r.id(`INSERT INTO judging_entry (hackathon_id, source, title, demo_links, technologies, universities, prize_categories)
		VALUES ($1, 'devpost', 'Late project', '{}', '{}', '{}', '{}') RETURNING id`, r.hack)
	r.exec(`INSERT INTO judging_entry_challenge (entry_id, challenge_id, hackathon_id) VALUES ($1, $2, $3)`, late, r.general, r.hack)

	board := r.get(t)

	staffed := map[string]bool{}
	for _, room := range board.Rooms {
		staffed[room.Name] = room.Staffed
		if !room.Scheduled {
			t.Errorf("%s is not scheduled", room.Name)
		}
	}
	if len(board.Rooms) != 3 || !staffed["Table G1"] || staffed["Table G2"] {
		t.Errorf("rooms = %v", board.Rooms)
	}
	if len(board.Unscheduled) != 1 || board.Unscheduled[0].EntryId != late || board.Unscheduled[0].EntryTitle != "Late project" || board.Unscheduled[0].ChallengeLabel != "General" {
		t.Errorf("unscheduled = %v", board.Unscheduled)
	}
	if s := board.Schedule; s.Id != r.schedule || s.SlotMinutes != 10 || !s.CanDrop {
		t.Errorf("schedule = %v", s)
	}
}

func (r *rig) moveChoices(t *testing.T, appointment string) (*queryv1.JudgingScheduleServiceMoveChoicesResponse, error) {
	t.Helper()
	return call(t, r.as(r.admin).MoveChoices, &queryv1.JudgingScheduleServiceMoveChoicesRequest{HackathonId: r.hack, AppointmentId: appointment})
}

func TestMoveChoicesAreTheFreeFutureSlotsOfStaffedRoomsBestFirst(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.staffed()

	res, err := r.moveChoices(t, r.p2)
	if err != nil {
		t.Fatal(err)
	}

	if res.Appointment.Id != r.p2 || res.Appointment.RoomName != "Table G1" || res.Appointment.Status != "future" || len(res.Choices) == 0 {
		t.Fatalf("answer = %v", res)
	}
	if res.SmartChoice == nil || res.SmartChoice.RoomId != res.Choices[0].RoomId || !res.SmartChoice.StartsAt.AsTime().Equal(res.Choices[0].StartsAt.AsTime()) {
		t.Errorf("smart choice = %v, first = %v", res.SmartChoice, res.Choices[0])
	}
	for _, c := range res.Choices {
		if c.RoomId != r.g1 && c.RoomId != r.g2 {
			t.Errorf("a choice in %s, which is no room of General", c.RoomName)
		}
		if c.StartsAt.AsTime().Before(at("15:00")) || (c.RoomId == r.g1 && c.StartsAt.AsTime().Equal(at("15:30"))) {
			t.Errorf("a choice at %v in %s", c.StartsAt.AsTime(), c.RoomName)
		}
	}
	// Nobody is in the sponsor's rooms: the sponsor's presentation has nowhere to go.
	r.exec(`DELETE FROM judging_presence WHERE room_id = ANY($1)`, []string{r.a1, r.a2})
	if none, err := r.moveChoices(t, r.p4); err != nil || len(none.Choices) != 0 || none.SmartChoice != nil {
		t.Errorf("unstaffed: %v, %v", none, err)
	}
}

func TestMoveChoicesRefusesAPresentationUnderWayOrAlreadyEvaluated(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.startAt(r.p2, r.now.Add(-time.Second))
	_, err := r.moveChoices(t, r.p2)
	refused(t, err, connect.CodeFailedPrecondition, "This presentation is happening now, so it stays where it is. Move it once its slot has passed if nobody judged it.")

	r.evaluate(r.ada, r.e1, r.general, &r.p1, true)
	_, err = r.moveChoices(t, r.p1)
	refused(t, err, connect.CodeFailedPrecondition, "Judges have already evaluated this presentation, so it stays where it is.")

	_, err = r.moveChoices(t, r.missing())
	refused(t, err, connect.CodeNotFound, "That appointment no longer exists. Reload the board.")
}

func TestMoveRefusesAStaleRevisionAndASlotThatIsNoLongerOpen(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.staffed()
	move := func(revision int32, room string, start time.Time, ack bool) (*queryv1.JudgingScheduleServiceMoveResponse, error) {
		return call(t, r.as(r.admin).Move, &queryv1.JudgingScheduleServiceMoveRequest{
			HackathonId: r.hack, AppointmentId: r.p2, Revision: revision, RoomId: room, StartsAt: tsOf(start), AcknowledgeReducedBreaks: ack,
		})
	}

	_, err := move(3, r.g2, at("15:40"), false)
	refused(t, err, connect.CodeAlreadyExists, "Someone else moved this appointment since you opened it. Reload the board to see where it is now, then choose again.")
	// G2 at 15:30 is P3's.
	_, err = move(0, r.g2, at("15:30"), false)
	refused(t, err, connect.CodeAlreadyExists, "That time at that room or table is no longer open for this project. Reload the choices and pick another.")

	res, err := move(0, r.g2, at("15:40"), false)
	if err != nil || res.Revision != 1 || res.FromRoomId != r.g1 || res.ToRoomId != r.g2 || !res.ToStartsAt.AsTime().Equal(at("15:40")) {
		t.Fatalf("move = %v, %v", res, err)
	}
	// The revision moved on, so the same call is stale now.
	_, err = move(0, r.g1, at("15:50"), false)
	refused(t, err, connect.CodeAlreadyExists, "Someone else moved this appointment since you opened it. Reload the board to see where it is now, then choose again.")
	rows := r.audits("judging.schedule.move")
	if len(rows) != 1 || *rows[0]["resourceId"].(*string) != r.p2 || rows[0]["metadata"].(map[string]any)["toStartsAt"] != "2027-02-06T15:40:00.000Z" {
		t.Errorf("audit = %v", rows)
	}
}

func TestMoveNeedsAYesToAShorterWalkBetweenBuildings(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.staffed()
	// Project 1 presents in ENG at 14:50, and would present in HEC 20 minutes later: the
	// walk wants two empty slots and has one.
	r.startAt(r.p1, at("14:50"))
	move := func(ack bool) (*queryv1.JudgingScheduleServiceMoveResponse, error) {
		return call(t, r.as(r.admin).Move, &queryv1.JudgingScheduleServiceMoveRequest{
			HackathonId: r.hack, AppointmentId: r.p4, RoomId: r.a1, StartsAt: tsOf(at("15:10")), AcknowledgeReducedBreaks: ack,
		})
	}

	_, err := move(false)
	refused(t, err, connect.CodeFailedPrecondition, "That time leaves the team less than 20 minutes to change buildings. Confirm the shorter break to book it.")
	res, err := move(true)
	if err != nil || res.ReducedBreaks != 1 {
		t.Errorf("with a yes: %v, %v", res, err)
	}
}

// project is a project that is entered in General and has no appointment.
func (r *rig) project(t *testing.T, title string) string {
	t.Helper()
	id := r.id(`INSERT INTO judging_entry (hackathon_id, source, title, demo_links, technologies, universities, prize_categories)
		VALUES ($1, 'devpost', $2, '{}', '{}', '{}', '{}') RETURNING id`, r.hack, title)
	r.exec(`INSERT INTO judging_entry_challenge (entry_id, challenge_id, hackathon_id) VALUES ($1, $2, $3)`, id, r.general, r.hack)
	return id
}

func TestAssignBooksAPresentationWithNoAppointmentIntoOneOfItsChoices(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.staffed()
	late := r.project(t, "Late project")
	admin := r.as(r.admin)

	choices := mustCall(t, admin.AssignChoices, &queryv1.JudgingScheduleServiceAssignChoicesRequest{HackathonId: r.hack, EntryId: late, ChallengeId: r.general})
	if choices.Task.EntryTitle != "Late project" || choices.Task.ChallengeLabel != "General" || len(choices.Choices) == 0 || choices.SmartChoice == nil {
		t.Fatalf("choices = %v", choices)
	}
	pick := choices.SmartChoice

	booked, err := call(t, admin.Assign, &queryv1.JudgingScheduleServiceAssignRequest{HackathonId: r.hack, EntryId: late, ChallengeId: r.general, RoomId: pick.RoomId, StartsAt: pick.StartsAt})
	if err != nil {
		t.Fatal(err)
	}

	if booked.RoomId != pick.RoomId || !booked.StartsAt.AsTime().Equal(pick.StartsAt.AsTime()) {
		t.Errorf("booked = %v", booked)
	}
	var starts, deadline, ends time.Time
	if err := r.pool.QueryRow(t.Context(), `SELECT starts_at, deadline_at, ends_at FROM judging_appointment WHERE id = $1`, booked.AppointmentId).Scan(&starts, &deadline, &ends); err != nil {
		t.Fatal(err)
	}
	if !starts.Equal(pick.StartsAt.AsTime()) || !deadline.Equal(pick.DeadlineAt.AsTime()) || !ends.Equal(pick.EndsAt.AsTime()) {
		t.Errorf("times = %v %v %v", starts, deadline, ends)
	}
	if len(r.audits("judging.schedule.assign")) != 1 {
		t.Errorf("audit = %v", r.audits("judging.schedule.assign"))
	}
	if board := r.get(t); len(board.Unscheduled) != 0 {
		t.Errorf("unscheduled = %v", board.Unscheduled)
	}

	// It has one now.
	_, err = call(t, admin.Assign, &queryv1.JudgingScheduleServiceAssignRequest{HackathonId: r.hack, EntryId: late, ChallengeId: r.general, RoomId: pick.RoomId, StartsAt: pick.StartsAt})
	refused(t, err, connect.CodeAlreadyExists, "That presentation already has an appointment. Move it instead.")
}

func TestAssignRefusesAProjectThatIsNotEnteredAndATimeThatIsNotOffered(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.staffed()
	late := r.project(t, "Late project")
	admin := r.as(r.admin)

	_, err := call(t, admin.AssignChoices, &queryv1.JudgingScheduleServiceAssignChoicesRequest{HackathonId: r.hack, EntryId: r.missing(), ChallengeId: r.general})
	refused(t, err, connect.CodeNotFound, "That project is not entered in a scheduled challenge, so it has nothing to book.")
	// 15:30 in G1 is P2's.
	_, err = call(t, admin.Assign, &queryv1.JudgingScheduleServiceAssignRequest{HackathonId: r.hack, EntryId: late, ChallengeId: r.general, RoomId: r.g1, StartsAt: tsOf(at("15:30"))})
	refused(t, err, connect.CodeAlreadyExists, "That time at that room or table is no longer open for this project. Reload the choices and pick another.")

	r.unsaved()
	_, err = call(t, admin.AssignChoices, &queryv1.JudgingScheduleServiceAssignChoicesRequest{HackathonId: r.hack, EntryId: late, ChallengeId: r.general})
	refused(t, err, connect.CodeNotFound, "No schedule is saved for this hackathon. Preview one and save it first.")
}
