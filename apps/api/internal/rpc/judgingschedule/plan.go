package judgingschedule

import (
	"context"
	"math"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/DataScience-GT/query/apps/api/internal/audit"
	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/jstext"
	"github.com/DataScience-GT/query/apps/api/internal/judging"
	"github.com/DataScience-GT/query/apps/api/internal/judging/schedule"
	"github.com/DataScience-GT/query/apps/api/internal/ratelimit"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
)

// backupLimit is what a CP-SAT run costs a person. Each run holds a process for up
// to two minutes, here or on the service; a burst covers trying a few timings, and
// after that one every half minute.
var backupLimit = ratelimit.Limit{Max: 5, Refill: 1.0 / 30}

// quarterHour is the step a suggested window starts on.
const quarterHour = 15 * time.Minute

// hackathonExists refuses an edition that is not there, in words an organiser can act on.
func (s *Service) hackathonExists(ctx context.Context, hackathonID string) error {
	_, err := judging.AssertHackathonExists(ctx, s.db, hackathonID)
	return err
}

func (s *Service) assertNoSchedule(ctx context.Context, hackathonID string) error {
	saved, err := savedSchedule(ctx, s.db, hackathonID, false)
	if err != nil {
		return err
	}
	if saved != nil {
		return scheduleExists()
	}
	return nil
}

// Preview solves the edition for a timing, without saving anything.
func (s *Service) Preview(ctx context.Context, req *connect.Request[queryv1.JudgingScheduleServicePreviewRequest]) (*connect.Response[queryv1.JudgingScheduleServicePreviewResponse], error) {
	m := req.Msg
	timing, err := requestTiming(m.Timing)
	if err != nil {
		return nil, err
	}
	if err := s.hackathonExists(ctx, m.HackathonId); err != nil {
		return nil, err
	}
	if err := assertWindowAhead(timing, s.now()); err != nil {
		return nil, err
	}
	if err := s.assertNoSchedule(ctx, m.HackathonId); err != nil {
		return nil, err
	}

	inv, err := readInventory(ctx, s.db, m.HackathonId)
	if err != nil {
		return nil, err
	}
	roster, err := readRoster(ctx, s.db, m.HackathonId, inv, s.now())
	if err != nil {
		return nil, err
	}
	made, err := s.solveOrNull(inv, timing, roster.Judges)
	if err != nil {
		return nil, err
	}
	backupPossible := (made == nil || mayHaveMissed(made.result)) && s.cpsat.Available()
	if made == nil && !backupPossible {
		return nil, rpc.PreconditionFailed("The built-in solver stopped on an internal error and this server cannot run the backup solver, CP-SAT.")
	}

	// Nothing was solved when the solver failed: the plan is all there is to describe.
	diagnostics := []string{"The built-in solver stopped on an internal error."}
	if made == nil {
		inputs, _, err := inv.planOf(timing)
		if err != nil {
			return nil, err
		}
		made = &solved{inputs: inputs}
	} else {
		diagnostics = inv.names.explain(made.result.Diagnostics)
	}
	advice := inv.advice(roster, made.inputs, made.result.PlanResult, timing)

	if !made.result.OK {
		return connect.NewResponse(&queryv1.JudgingScheduleServicePreviewResponse{
			Slots: rpc.N32(made.inputs.Slots), SlotMinutes: rpc.N32(timing.SlotMinutes()), Presentations: rpc.N32(len(made.inputs.Tasks)),
			Projects: rpc.N32(projectsOf(made.inputs)), Rooms: rpc.N32(len(made.inputs.Rooms)), Tables: rpc.N32(inv.names.tables(made.inputs.Rooms)),
			Diagnostics: diagnostics, BackupPossible: backupPossible, Advice: advice,
		}), nil
	}

	plan := describePlan(outcome{made.result.Relaxed, made.result.Score, made.result.Placements, made.result.ReducedBreaks}, made.inputs, inv.names, timing, made.roomsLeftOut)
	stats := made.result.Stats.Proven
	plan.CandidateKey = &made.key
	plan.Proven = &queryv1.JudgingScheduleServiceProven{SponsorsDone: stats[0], SponsorRoomIdle: stats[1], AllDone: stats[2], BuildingChanges: stats[3]}
	plan.Advice = advice
	plan.Solver = "ts"
	return connect.NewResponse(plan), nil
}

// SuggestTiming is a window to start the planner with: from the next quarter hour at
// least 15 minutes away, as long as the fewest slots the entries need plus a fifth,
// then longer until a schedule fits.
func (s *Service) SuggestTiming(ctx context.Context, req *connect.Request[queryv1.JudgingScheduleServiceSuggestTimingRequest]) (*connect.Response[queryv1.JudgingScheduleServiceSuggestTimingResponse], error) {
	id := req.Msg.HackathonId
	if err := s.hackathonExists(ctx, id); err != nil {
		return nil, err
	}
	none := connect.NewResponse(&queryv1.JudgingScheduleServiceSuggestTimingResponse{})
	saved, err := savedSchedule(ctx, s.db, id, false)
	if err != nil {
		return nil, err
	}
	if saved != nil {
		return none, nil
	}
	inv, err := readInventory(ctx, s.db, id)
	if err != nil {
		return nil, err
	}
	if len(inv.plan.Tasks) == 0 {
		return none, nil
	}
	now := s.now()
	roster, err := readRoster(ctx, s.db, id, inv, now)
	if err != nil {
		return nil, err
	}

	start := time.UnixMilli((now.Add(quarterHour).UnixMilli() + quarterHour.Milliseconds() - 1) / quarterHour.Milliseconds() * quarterHour.Milliseconds()).UTC()
	windowOf := func(slots int) schedule.Timing {
		base := schedule.Timing{
			WindowStart: start, WindowEnd: start, SetupMinutes: defaultSetup, JudgingMinutes: defaultJudging, TeardownMinutes: defaultTeardown,
			SameBuildingBreakMinutes: defaultSameBuilding, CrossBuildingBreakMinutes: defaultCrossBuilding,
		}
		base.WindowEnd = start.Add(time.Duration(slots*base.SlotMinutes()) * time.Minute)
		return base
	}

	lowest := schedule.SlotsNeeded(inv.plan.Inputs(windowOf(1)))
	slots := min(schedule.MaxSlots, int(math.Ceil(float64(lowest)*1.2)))
	made, err := s.solve(inv, windowOf(slots), roster.Judges)
	for tries := 1; err == nil && tries < 5 && !made.result.OK && slots < schedule.MaxSlots; tries++ {
		slots = min(schedule.MaxSlots, int(math.Ceil(float64(slots)*1.25)))
		made, err = s.solve(inv, windowOf(slots), roster.Judges)
	}
	if err != nil {
		return nil, err
	}

	timing := windowOf(slots)
	members := 0
	for _, j := range roster.Judges {
		if j.Kind == judging.KindMember {
			members++
		}
	}
	spare := 0
	if made.result.OK {
		spare = (slots - made.result.Score[2]) * timing.SlotMinutes()
	}
	return connect.NewResponse(&queryv1.JudgingScheduleServiceSuggestTimingResponse{Value: &queryv1.JudgingScheduleServiceSuggestion{
		Timing: &queryv1.JudgingScheduleServiceSuggestedTiming{
			WindowStart: rpc.TS(timing.WindowStart), WindowEnd: rpc.TS(timing.WindowEnd), SetupMinutes: timing.SetupMinutes, JudgingMinutes: timing.JudgingMinutes,
			TeardownMinutes: timing.TeardownMinutes, SameBuildingBreakMinutes: timing.SameBuildingBreakMinutes, CrossBuildingBreakMinutes: timing.CrossBuildingBreakMinutes,
		},
		Basis:        &queryv1.JudgingScheduleServiceSuggestionBasis{Projects: rpc.N32(projectsOf(made.inputs)), Presentations: rpc.N32(len(made.inputs.Tasks)), Rooms: rpc.N32(len(made.inputs.Rooms)), MemberJudges: rpc.N32(members)},
		SpareMinutes: rpc.N32(spare),
	}}), nil
}

// toSave is a schedule the server has checked.
type toSave struct {
	placements  []schedule.Placement
	relaxed     bool
	fingerprint string
	// assignments is the judge of each presentation, as far as there are judges.
	assignments []schedule.JudgeAssignment
}

// written is what saving a schedule did.
type written struct {
	scheduleID           string
	appointments, judged int
	relaxed              bool
	reducedBreaks        int
	solver, judges       string
}

// writeSchedule writes a schedule in one transaction that holds the edition's config
// lock, refusing if one is already saved or the projects and rooms moved since the
// fingerprint was taken.
func (s *Service) writeSchedule(ctx context.Context, userID, hackathonID string, timing schedule.Timing, save toSave) (written, error) {
	var out written
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := judging.EnsureConfig(ctx, tx, hackathonID); err != nil {
			return err
		}
		// One save at a time per edition, and none while an import or room change
		// that locks the same row is mid-flight.
		q := dbq.New(tx)
		if _, err := q.JudgingConfigForUpdate(ctx, hackathonID); err != nil {
			return err
		}
		if saved, err := savedSchedule(ctx, tx, hackathonID, false); err != nil || saved != nil {
			if err == nil {
				err = scheduleExists()
			}
			return err
		}
		inv, err := readInventory(ctx, tx, hackathonID)
		if err != nil {
			return err
		}
		if inv.plan.Fingerprint(timing) != save.fingerprint {
			return rpc.Conflict("Projects, rooms or tables changed while the schedule was being saved. Preview again and check it before saving.")
		}

		now := s.now()
		insert := dbq.ScheduleInsertParams{
			HackathonID: hackathonID, WindowStart: timing.WindowStart, WindowEnd: timing.WindowEnd,
			SetupMinutes: timing.SetupMinutes, JudgingMinutes: timing.JudgingMinutes, TeardownMinutes: timing.TeardownMinutes,
			SameBuildingBreakMinutes: timing.SameBuildingBreakMinutes, CrossBuildingBreakMinutes: timing.CrossBuildingBreakMinutes,
			CreatedByID: &userID,
		}
		if save.relaxed {
			insert.ReducedBreaksAcknowledgedAt = &now
		}
		scheduleID, err := q.ScheduleInsert(ctx, insert)
		if err != nil {
			return err
		}

		// A judge removed since the assignment was made has no appointments left.
		judges, err := q.ScheduleJudges(ctx, hackathonID)
		if err != nil {
			return err
		}
		here := make(map[string]bool, len(judges))
		for _, j := range judges {
			here[j.ID] = true
		}
		judgeOf := map[string]string{}
		for _, a := range save.assignments {
			if here[a.JudgeID] {
				judgeOf[schedule.TaskKey(a.EntryID, a.ChallengeID)] = a.JudgeID
			}
		}

		rows := dbq.ScheduleAppointmentsInsertParams{ScheduleID: scheduleID, HackathonID: hackathonID}
		for _, p := range save.placements {
			times := timing.AppointmentTimes(p.Slot)
			judgeID := judgeOf[schedule.TaskKey(p.EntryID, p.ChallengeID)]
			rows.EntryIds = append(rows.EntryIds, p.EntryID)
			rows.ChallengeIds = append(rows.ChallengeIds, p.ChallengeID)
			rows.RoomIds = append(rows.RoomIds, p.RoomID)
			rows.JudgeIds = append(rows.JudgeIds, judgeID)
			rows.StartsAt = append(rows.StartsAt, pgtype.Timestamptz{Time: times.StartsAt, Valid: true})
			rows.DeadlineAt = append(rows.DeadlineAt, pgtype.Timestamptz{Time: times.DeadlineAt, Valid: true})
			rows.EndsAt = append(rows.EndsAt, pgtype.Timestamptz{Time: times.EndsAt, Valid: true})
			if judgeID != "" {
				out.judged++
			}
		}
		out.scheduleID, out.appointments = scheduleID, len(save.placements)
		return q.ScheduleAppointmentsInsert(ctx, rows)
	})
	return out, err
}

// recordSave writes the audit row of a save, with what the caller is told.
func (s *Service) recordSave(ctx context.Context, hackathonID string, w written) {
	metadata := map[string]any{
		"scheduleId": w.scheduleID, "appointments": w.appointments, "judged": w.judged,
		"relaxed": w.relaxed, "reducedBreaks": w.reducedBreaks, "solver": w.solver,
	}
	if w.judges != "" {
		metadata["judges"] = w.judges
	}
	s.record(ctx, audit.Entry{
		UserID: rpc.CallerFrom(ctx).ID, Action: "judging.schedule.save", ResourceID: hackathonID,
		Severity: dbq.SecuritySeverityWarn, Metadata: metadata,
	})
}

func reducedBreaksNeedYes(timing schedule.Timing, n int) error {
	return rpc.PreconditionFailed("This schedule gives " + jstext.Plural(n, "change", "changes") + " of building only the " +
		strconv.Itoa(int(timing.SameBuildingBreakMinutes)) + "-minute break. Confirm the shorter breaks to save it.")
}

// Save saves the schedule the organiser previewed. It solves again here rather than
// trusting the client.
func (s *Service) Save(ctx context.Context, req *connect.Request[queryv1.JudgingScheduleServiceSaveRequest]) (*connect.Response[queryv1.JudgingScheduleServiceSaveResponse], error) {
	m := req.Msg
	timing, err := requestTiming(m.Timing)
	if err != nil {
		return nil, err
	}
	if err := s.hackathonExists(ctx, m.HackathonId); err != nil {
		return nil, err
	}
	if err := assertWindowAhead(timing, s.now()); err != nil {
		return nil, err
	}

	// Solved before the transaction so no lock is held while it computes. Judges
	// first come with the schedule, as far as there are any yet; AssignJudges picks up
	// the rest once more have joined.
	inv, err := readInventory(ctx, s.db, m.HackathonId)
	if err != nil {
		return nil, err
	}
	roster, err := readRoster(ctx, s.db, m.HackathonId, inv, s.now())
	if err != nil {
		return nil, err
	}
	made, err := s.solve(inv, timing, roster.Judges)
	if err != nil {
		return nil, err
	}
	if !made.result.OK {
		return nil, rpc.PreconditionFailed(strings.Join(inv.names.explain(made.result.Diagnostics), " "))
	}
	if made.key != m.CandidateKey {
		return nil, rpc.Conflict("Projects, rooms, tables, judges or timing changed since this preview, so it is not the schedule that would be saved. Preview again and check it before saving.")
	}
	if made.result.Relaxed && !m.AcknowledgeReducedBreaks {
		return nil, reducedBreaksNeedYes(timing, len(made.result.ReducedBreaks))
	}

	w, err := s.writeSchedule(ctx, rpc.CallerFrom(ctx).ID, m.HackathonId, timing, toSave{
		placements: made.result.Placements, relaxed: made.result.Relaxed, fingerprint: made.fingerprint,
		assignments: schedule.AssignJudges(made.inputs, made.result.Placements, roster.Judges, nil).Assignment,
	})
	if err != nil {
		return nil, err
	}
	w.relaxed, w.reducedBreaks, w.solver = made.result.Relaxed, len(made.result.ReducedBreaks), "ts"
	s.recordSave(ctx, m.HackathonId, w)
	return connect.NewResponse(&queryv1.JudgingScheduleServiceSaveResponse{
		ScheduleId: w.scheduleID, Appointments: rpc.N32(w.appointments), Judged: rpc.N32(w.judged),
		Relaxed: w.relaxed, ReducedBreaks: rpc.N32(w.reducedBreaks), Solver: w.solver,
	}), nil
}

// Drop deletes the saved schedule and its appointments, until the first result is in.
func (s *Service) Drop(ctx context.Context, req *connect.Request[queryv1.JudgingScheduleServiceDropRequest]) (*connect.Response[queryv1.JudgingScheduleServiceDropResponse], error) {
	id := req.Msg.HackathonId
	var scheduleID string
	var removed int64
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		saved, err := savedSchedule(ctx, tx, id, true)
		if err != nil {
			return err
		}
		if saved == nil {
			return noSchedule()
		}
		if saved.FirstResultAt != nil {
			return rpc.Conflict("Judges have submitted results against this schedule, so it can no longer be dropped. Move appointments one at a time instead.")
		}
		q := dbq.New(tx)
		if removed, err = q.ScheduleAppointmentsDelete(ctx, saved.ID); err != nil {
			return err
		}
		scheduleID = saved.ID
		return q.ScheduleDelete(ctx, saved.ID)
	})
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Entry{
		UserID: rpc.CallerFrom(ctx).ID, Action: "judging.schedule.drop", ResourceID: id, Severity: dbq.SecuritySeverityWarn,
		Metadata: map[string]any{"scheduleId": scheduleID, "appointments": removed},
	})
	return connect.NewResponse(&queryv1.JudgingScheduleServiceDropResponse{ScheduleId: scheduleID, Appointments: rpc.N32(int(removed))}), nil
}

// CpsatProblem is the problem for the CP-SAT fallback. When the built-in solver did
// find a schedule, it goes along as the hint, so CP-SAT starts from it rather than
// from nothing.
func (s *Service) CpsatProblem(ctx context.Context, req *connect.Request[queryv1.JudgingScheduleServiceCpsatProblemRequest]) (*connect.Response[queryv1.JudgingScheduleServiceCpsatProblemResponse], error) {
	m := req.Msg
	timing, err := requestTiming(m.Timing)
	if err != nil {
		return nil, err
	}
	if err := s.hackathonExists(ctx, m.HackathonId); err != nil {
		return nil, err
	}
	if err := s.assertNoSchedule(ctx, m.HackathonId); err != nil {
		return nil, err
	}
	inv, err := readInventory(ctx, s.db, m.HackathonId)
	if err != nil {
		return nil, err
	}
	made, err := s.solve(inv, timing, nil)
	if err != nil {
		return nil, err
	}
	roster, err := readRoster(ctx, s.db, m.HackathonId, inv, s.now())
	if err != nil {
		return nil, err
	}
	var hint []schedule.Placement
	if made.result.OK {
		hint = made.result.Placements
	}
	contents, err := schedule.ProblemJSON(schedule.CPSATProblem(made.inputs, made.fingerprint, hint, roster.Judges), true)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.JudgingScheduleServiceCpsatProblemResponse{
		FileName: "problem.json", Contents: string(contents), Command: schedule.CPSATCommand,
		Presentations: rpc.N32(len(made.inputs.Tasks)), Hinted: made.result.OK, Judges: rpc.N32(len(roster.Judges)),
	}), nil
}

// PreviewCpsat checks an uploaded CP-SAT solution and shows it the way Preview does.
func (s *Service) PreviewCpsat(ctx context.Context, req *connect.Request[queryv1.JudgingScheduleServicePreviewCpsatRequest]) (*connect.Response[queryv1.JudgingScheduleServicePreviewCpsatResponse], error) {
	m := req.Msg
	timing, err := requestTiming(m.Timing)
	if err != nil {
		return nil, err
	}
	if err := s.hackathonExists(ctx, m.HackathonId); err != nil {
		return nil, err
	}
	if err := assertWindowAhead(timing, s.now()); err != nil {
		return nil, err
	}
	if err := s.assertNoSchedule(ctx, m.HackathonId); err != nil {
		return nil, err
	}
	inv, err := readInventory(ctx, s.db, m.HackathonId)
	if err != nil {
		return nil, err
	}
	roster, err := readRoster(ctx, s.db, m.HackathonId, inv, s.now())
	if err != nil {
		return nil, err
	}
	up, err := inv.readUpload(timing, m.Solution, roster.Judges)
	if err != nil {
		return nil, err
	}
	out := &queryv1.JudgingScheduleServicePreviewCpsatResponse{
		CandidateKey: up.key, SolverStatus: up.solution.Status, Judging: up.describeJudging(roster.Judges),
	}
	share(out, describePlan(up.outcome(), up.inputs, inv.names, timing, 0))
	return connect.NewResponse(out), nil
}

// SaveCpsat saves a checked CP-SAT solution, the one PreviewCpsat showed.
func (s *Service) SaveCpsat(ctx context.Context, req *connect.Request[queryv1.JudgingScheduleServiceSaveCpsatRequest]) (*connect.Response[queryv1.JudgingScheduleServiceSaveCpsatResponse], error) {
	m := req.Msg
	timing, err := requestTiming(m.Timing)
	if err != nil {
		return nil, err
	}
	if err := s.hackathonExists(ctx, m.HackathonId); err != nil {
		return nil, err
	}
	if err := assertWindowAhead(timing, s.now()); err != nil {
		return nil, err
	}
	inv, err := readInventory(ctx, s.db, m.HackathonId)
	if err != nil {
		return nil, err
	}
	roster, err := readRoster(ctx, s.db, m.HackathonId, inv, s.now())
	if err != nil {
		return nil, err
	}
	up, err := inv.readUpload(timing, m.Solution, roster.Judges)
	if err != nil {
		return nil, err
	}
	if up.key != m.CandidateKey {
		return nil, rpc.Conflict("This is not the schedule that was previewed. Upload the solution again and check it before saving.")
	}
	if up.solution.Relaxed && !m.AcknowledgeReducedBreaks {
		return nil, reducedBreaksNeedYes(timing, len(up.solution.ReducedBreaks))
	}

	w, err := s.writeSchedule(ctx, rpc.CallerFrom(ctx).ID, m.HackathonId, timing, toSave{
		placements: up.solution.Placements, relaxed: up.solution.Relaxed, fingerprint: up.fingerprint, assignments: up.solution.Judging.Assignments,
	})
	if err != nil {
		return nil, err
	}
	w.relaxed, w.reducedBreaks, w.solver, w.judges = up.solution.Relaxed, len(up.solution.ReducedBreaks), "cp-sat", up.solution.Judging.Source
	s.recordSave(ctx, m.HackathonId, w)
	return connect.NewResponse(&queryv1.JudgingScheduleServiceSaveCpsatResponse{
		ScheduleId: w.scheduleID, Appointments: rpc.N32(w.appointments), Judged: rpc.N32(w.judged),
		Relaxed: w.relaxed, ReducedBreaks: rpc.N32(w.reducedBreaks), Solver: w.solver, Judges: w.judges,
	}), nil
}

// CpsatAvailability is whether this server can run CP-SAT itself.
func (s *Service) CpsatAvailability(_ context.Context, _ *connect.Request[queryv1.JudgingScheduleServiceCpsatAvailabilityRequest]) (*connect.Response[queryv1.JudgingScheduleServiceCpsatAvailabilityResponse], error) {
	return connect.NewResponse(&queryv1.JudgingScheduleServiceCpsatAvailabilityResponse{Available: s.cpsat.Available()}), nil
}

// backup is a schedule CP-SAT built, read the way an upload is read.
type backup struct {
	*upload
	// solution is what the script printed: SaveCpsat reads it again before it writes.
	text string
}

// runBackup runs CP-SAT here on the edition's problem, starting from the built-in
// solver's schedule when it has one, and reads what it printed the way an upload is
// read, so nothing the script says is taken on trust. The error is what the organiser
// is told when there is no schedule to show. A run takes a process for up to two
// minutes, so one edition has one run at a time: a second is refused while the first
// is going.
func (s *Service) runBackup(ctx context.Context, hackathonID string, inv *inventory, timing schedule.Timing, judges []schedule.JudgeInput, seconds int) (*backup, error) {
	if !s.going.start(hackathonID) {
		return nil, rpc.Refuse(connect.CodeResourceExhausted, "A backup run is already going for this event. Wait for it to finish, then try again.")
	}
	defer s.going.end(hackathonID)

	var hint []schedule.Placement
	built, err := s.solveOrNull(inv, timing, nil)
	if err != nil {
		return nil, err
	}
	if built != nil && built.result.OK {
		hint = built.result.Placements
	}
	inputs, fingerprint, err := inv.planOf(timing)
	if err != nil {
		return nil, err
	}
	run := s.cpsat.Run(ctx, schedule.CPSATProblem(inputs, fingerprint, hint, judges), seconds)
	switch run.Status {
	case schedule.RunFailed:
		return nil, rpc.BadRequest(run.Reason)
	case schedule.RunTimedOut:
		return nil, rpc.BadRequest("CP-SAT ran out of time before finding a schedule. Give it more seconds, or download the problem and run the script with a larger --time-limit.")
	}
	// A proof of infeasibility is refused here with its reasons; a schedule has to
	// pass the same checks as an upload.
	up, err := inv.readUpload(timing, run.Solution, judges)
	if err != nil {
		return nil, err
	}
	return &backup{up, run.Solution}, nil
}

// SolveCpsat runs CP-SAT on the edition and shows the result the way PreviewCpsat does.
func (s *Service) SolveCpsat(ctx context.Context, req *connect.Request[queryv1.JudgingScheduleServiceSolveCpsatRequest]) (*connect.Response[queryv1.JudgingScheduleServiceSolveCpsatResponse], error) {
	m := req.Msg
	timing, err := requestTiming(m.Timing)
	if err != nil {
		return nil, err
	}
	if err := s.hackathonExists(ctx, m.HackathonId); err != nil {
		return nil, err
	}
	if err := assertWindowAhead(timing, s.now()); err != nil {
		return nil, err
	}
	if err := s.assertNoSchedule(ctx, m.HackathonId); err != nil {
		return nil, err
	}
	if !s.cpsat.Available() {
		return nil, rpc.PreconditionFailed(schedule.CPSATUnavailable)
	}
	if shared := rpc.SharedFrom(ctx); shared != nil && !shared.Consume(ctx, "judging-backup:"+rpc.CallerFrom(ctx).ID, backupLimit, 1).Allowed {
		return nil, rpc.Refuse(connect.CodeResourceExhausted, "Too many backup runs in a row. Wait a minute, then try again.")
	}

	inv, err := readInventory(ctx, s.db, m.HackathonId)
	if err != nil {
		return nil, err
	}
	roster, err := readRoster(ctx, s.db, m.HackathonId, inv, s.now())
	if err != nil {
		return nil, err
	}
	run, err := s.runBackup(ctx, m.HackathonId, inv, timing, roster.Judges, int(orDefault(m.Seconds, schedule.CPSATSecondsDefault)))
	if err != nil {
		return nil, err
	}
	out := &queryv1.JudgingScheduleServiceSolveCpsatResponse{
		CandidateKey: run.key, Advice: inv.advice(roster, run.inputs, schedule.PlanResult{OK: true, Relaxed: run.solution.Relaxed, Placements: run.solution.Placements, Score: run.solution.Score, ReducedBreaks: run.solution.ReducedBreaks}, timing),
		Solver: "cp-sat", SolverStatus: run.solution.Status, Judging: run.describeJudging(roster.Judges), Solution: run.text,
	}
	share(out, describePlan(run.outcome(), run.inputs, inv.names, timing, 0))
	return connect.NewResponse(out), nil
}
