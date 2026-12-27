package judgingschedule

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/apps/api/internal/audit"
	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/jstext"
	"github.com/DataScience-GT/query/apps/api/internal/judging"
	"github.com/DataScience-GT/query/apps/api/internal/judging/schedule"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
)

// applyJudgeChanges writes the new judges: one update per judge, however many
// appointments they gain.
func applyJudgeChanges(ctx context.Context, tx pgx.Tx, changes []schedule.JudgeChange) error {
	byJudge := map[string][]string{}
	var cleared []string
	for _, c := range changes {
		if c.AssignedJudgeID == nil {
			cleared = append(cleared, c.ID)
		} else {
			byJudge[*c.AssignedJudgeID] = append(byJudge[*c.AssignedJudgeID], c.ID)
		}
	}
	q := dbq.New(tx)
	if len(cleared) > 0 {
		if err := q.ScheduleAppointmentsJudge(ctx, dbq.ScheduleAppointmentsJudgeParams{Ids: cleared}); err != nil {
			return err
		}
	}
	for _, judgeID := range slices.Sorted(maps.Keys(byJudge)) {
		if err := q.ScheduleAppointmentsJudge(ctx, dbq.ScheduleAppointmentsJudgeParams{JudgeID: &judgeID, Ids: byJudge[judgeID]}); err != nil {
			return err
		}
	}
	return nil
}

// rebalanceOf is who should grade what once the judges who left or went quiet are
// set aside: only what they held, and what has no judge, is given again, to the
// judges who are here. Nil when there is nothing to give.
func (j *judgingState) rebalanceOf(b *board, h attendance) (assignments []schedule.JudgeAssignment, kept int, ok bool) {
	roster := givable(j.roster, h.absent, h.receivers)
	ids := make(map[string]bool, len(roster.Judges))
	teamOf := make(map[string][]string, len(roster.Judges))
	for _, judge := range roster.Judges {
		ids[judge.ID] = true
		teamOf[judge.ID] = judge.TeamEntryIDs
	}
	// One held by a judge on the project's own team is free: they cannot grade it.
	saved := slices.Clone(j.saved)
	for i, a := range saved {
		if a.AssignedJudgeID != nil && slices.Contains(teamOf[*a.AssignedJudgeID], a.EntryID) {
			saved[i].AssignedJudgeID = nil
		}
	}
	plan := schedule.RebalancePlan(saved, ids)
	if len(plan.Free) == 0 {
		return nil, 0, false
	}
	given := *j
	given.roster = roster
	judgePlan := b.judgePlan(&given)
	made := schedule.AssignJudges(judgePlan.Inputs, judgePlan.Placements, roster.Judges, append(slices.Clone(judgePlan.Keep), plan.Keep...))
	return made.Assignment, len(judgePlan.Keep) + len(plan.Keep), true
}

// rebalance re-balances the edition's judges on their own, when the organiser has not
// turned that off. Never CP-SAT: this runs on reads and has to be quick. It gives up
// quietly when appointments or judges change underneath it; the next read tries again.
func (s *Service) rebalance(ctx context.Context, hackathonID string, now time.Time) error {
	on, err := dbq.New(s.db).ScheduleAutoRebalance(ctx, hackathonID)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !on) {
		return nil
	}
	if err != nil {
		return err
	}

	first, err := loadBoard(ctx, s.db, hackathonID, now, false)
	if err != nil || first.schedule == nil {
		return err
	}
	before, err := loadJudging(ctx, s.db, first, now)
	if err != nil {
		return err
	}
	attendedBefore := before.attendanceAt(first, now)
	assignments, kept, ok := before.rebalanceOf(first, attendedBefore)
	if !ok {
		return nil
	}

	changed := 0
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		changed = 0
		b, err := loadBoard(ctx, tx, hackathonID, now, true)
		if err != nil || b.schedule == nil {
			return err
		}
		j, err := loadJudging(ctx, tx, b, now)
		if err != nil {
			return err
		}
		if j.stale(before) || j.attendanceAt(b, now).movedPresence(attendedBefore) {
			return nil
		}
		changes := schedule.JudgeChanges(j.saved, assignments)
		if len(changes) == 0 {
			return nil
		}
		if err := applyJudgeChanges(ctx, tx, changes); err != nil {
			return err
		}
		changed = len(changes)
		return dbq.New(tx).ScheduleRebalanced(ctx, dbq.ScheduleRebalancedParams{At: &now, Changed: rpc.N32(changed), ID: b.schedule.ID})
	})
	if err != nil || changed == 0 {
		return err
	}
	s.record(ctx, audit.Entry{Action: "judging.schedule.rebalance", ResourceID: hackathonID, Metadata: map[string]any{"changed": changed, "kept": kept}})
	return nil
}

// RebalanceIfDue re-balances the edition's judges unless that was done less than 30
// seconds ago in this process. There is no worker, so the board and the judges'
// itineraries call it. It never fails: a read must not fail because of it.
func (s *Service) RebalanceIfDue(ctx context.Context, hackathonID string, now time.Time) {
	if !s.rebalanced.due(hackathonID, now) {
		return
	}
	if err := s.rebalance(ctx, hackathonID, now); err != nil {
		// The read goes on and the next one tries again, so this is the only record
		// that it failed.
		slog.Error("judging: re-balance failed", "hackathonId", hackathonID, "err", err)
	}
}

// makeAssignments is who should grade the open presentations: CP-SAT when this
// server runs it and its answer passes the checks, the in-app assigner otherwise.
func (s *Service) makeAssignments(ctx context.Context, hackathonID string, j *judgingState, seconds int) ([]schedule.JudgeAssignment, string) {
	plan := j.plan
	// With a run already going for the edition, the in-app assigner answers instead
	// of a second CP-SAT process.
	if s.cpsat.Available() && s.going.start(hackathonID) {
		// Released by defer: a panic in the run must not leave the edition marked as
		// running, with no way to start another.
		run := func() schedule.Run {
			defer s.going.end(hackathonID)
			return s.cpsat.Run(ctx, schedule.CPSATAssignmentProblem(plan.Inputs, plan.Placements, j.roster.Judges, plan.Keep), seconds)
		}()
		if run.Status == schedule.RunSolved {
			read, err := schedule.ReadCPSATAssignments(plan.Inputs, plan.Placements, j.roster.Judges, plan.Keep, run.Solution)
			if err == nil {
				return read.Assignments, schedule.SourceCPSAT
			}
		}
	}
	made := schedule.AssignJudges(plan.Inputs, plan.Placements, j.roster.Judges, plan.Keep)
	return made.Assignment, schedule.SourceInApp
}

// AssignJudges gives every appointment that has not started, and that no judge has
// begun on, a judge again. The others keep theirs.
func (s *Service) AssignJudges(ctx context.Context, req *connect.Request[queryv1.JudgingScheduleServiceAssignJudgesRequest]) (*connect.Response[queryv1.JudgingScheduleServiceAssignJudgesResponse], error) {
	m := req.Msg
	if err := s.hackathonExists(ctx, m.HackathonId); err != nil {
		return nil, err
	}

	// Worked out before the transaction, so no lock is held while CP-SAT runs, and
	// checked against the board again inside it.
	firstNow := s.now()
	first, err := loadBoard(ctx, s.db, m.HackathonId, firstNow, false)
	if err != nil {
		return nil, err
	}
	if first.schedule == nil {
		return nil, noSchedule()
	}
	before, err := loadJudging(ctx, s.db, first, firstNow)
	if err != nil {
		return nil, err
	}
	if len(before.roster.Judges) == 0 {
		return nil, rpc.PreconditionFailed("No judge can be assigned yet. Judges appear here once they have joined a room or table.")
	}
	attendedBefore := before.attendanceAt(first, firstNow)
	assignments, solver := s.makeAssignments(ctx, m.HackathonId, before.withoutAbsent(first, attendedBefore), int(orDefault(m.Seconds, schedule.CPSATSecondsDefault)))

	var out *queryv1.JudgingScheduleServiceAssignJudgesResponse
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		now := s.now()
		b, err := loadBoard(ctx, tx, m.HackathonId, now, true)
		if err != nil {
			return err
		}
		if b.schedule == nil {
			return noSchedule()
		}
		j, err := loadJudging(ctx, tx, b, now)
		if err != nil {
			return err
		}
		if j.stale(before) || j.attendanceAt(b, now).movedPresence(attendedBefore) {
			return rpc.Conflict("Appointments or judges changed while judges were being assigned. Assign judges again.")
		}

		changes := schedule.JudgeChanges(j.saved, assignments)
		if err := applyJudgeChanges(ctx, tx, changes); err != nil {
			return err
		}
		chosen := make(map[string]*string, len(changes))
		for _, c := range changes {
			chosen[c.ID] = c.AssignedJudgeID
		}
		after := *j
		after.saved = slices.Clone(j.saved)
		for i, a := range after.saved {
			if judgeID, ok := chosen[a.ID]; ok {
				after.saved[i].AssignedJudgeID = judgeID
			}
		}
		present := after.withoutAbsent(b, j.attendanceAt(b, now))
		present.plan = b.judgePlan(present)
		summary := present.boardJudging(b, now)
		out = &queryv1.JudgingScheduleServiceAssignJudgesResponse{
			Solver: solver, Changed: rpc.N32(len(changes)), Kept: rpc.N32(len(j.plan.Keep)),
			Assigned: summary.Assigned, Unassigned: summary.Unassigned, Warnings: summary.Warnings,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Entry{
		UserID: rpc.CallerFrom(ctx).ID, Action: "judging.schedule.assignJudges", ResourceID: m.HackathonId,
		Metadata: map[string]any{
			"solver": out.Solver, "changed": out.Changed, "kept": out.Kept,
			"assigned": out.Assigned, "unassigned": out.Unassigned, "warnings": len(out.Warnings),
		},
	})
	return connect.NewResponse(out), nil
}

// JudgeChoices is who could grade an appointment instead: the judges who may grade
// its challenge in its room, least loaded first, with those already grading something
// else at that time marked.
func (s *Service) JudgeChoices(ctx context.Context, req *connect.Request[queryv1.JudgingScheduleServiceJudgeChoicesRequest]) (*connect.Response[queryv1.JudgingScheduleServiceJudgeChoicesResponse], error) {
	m := req.Msg
	now := s.now()
	b, err := loadBoard(ctx, s.db, m.HackathonId, now, false)
	if err != nil {
		return nil, err
	}
	a := b.find(m.AppointmentId)
	if b.schedule == nil || a == nil {
		return nil, noAppointment()
	}
	j, err := loadJudging(ctx, s.db, b, now)
	if err != nil {
		return nil, err
	}
	saved := j.savedBy(a.ID)
	if saved == nil || saved.Removed {
		return nil, noJudgeNeeded()
	}

	titles := make(map[string]string, len(b.appointments))
	for _, other := range b.appointments {
		titles[other.ID] = other.EntryTitle
	}
	loads := map[string]int{}
	for _, other := range j.saved {
		if other.AssignedJudgeID != nil && !other.Removed {
			loads[*other.AssignedJudgeID]++
		}
	}
	kinds := make(map[string]string, len(j.roster.Judges))
	for _, judge := range j.roster.Judges {
		kinds[judge.ID] = judge.Kind
	}

	roomName, building := b.inv.names.room(a.RoomID)
	out := &queryv1.JudgingScheduleServiceJudgeChoicesResponse{Appointment: &queryv1.JudgingScheduleServiceJudgedAppointment{
		Id: a.ID, EntryTitle: a.EntryTitle, ChallengeLabel: b.inv.names.label(a.ChallengeID), RoomName: roomName, BuildingName: building,
		StartsAt: rpc.TS(a.StartsAt), AssignedJudgeId: a.AssignedJudgeID, CanAssignJudge: saved.Open,
	}}
	for _, c := range schedule.JudgeChoices(j.roster, *saved, j.saved) {
		choice := &queryv1.JudgingScheduleServiceJudgeChoice{
			JudgeId: c.JudgeID, Name: nameOf(j.roster, c.JudgeID), Kind: kinds[c.JudgeID], Load: rpc.N32(loads[c.JudgeID]), Booked: c.BookedWith != nil,
		}
		if c.BookedWith != nil {
			if title, ok := titles[*c.BookedWith]; ok {
				choice.BookedWith = &title
			}
		}
		out.Choices = append(out.Choices, choice)
	}
	slices.SortStableFunc(out.Choices, func(a, b *queryv1.JudgingScheduleServiceJudgeChoice) int {
		return cmp.Or(rpc.BoolRank(a.Booked)-rpc.BoolRank(b.Booked), int(a.Load-b.Load), jstext.LocaleCompare(a.Name, b.Name))
	})
	return connect.NewResponse(out), nil
}

func (j *judgingState) savedBy(id string) *schedule.SavedAppointment {
	for i := range j.saved {
		if j.saved[i].ID == id {
			return &j.saved[i]
		}
	}
	return nil
}

// SetAssignedJudge sets, or with no judge clears, the judge of one appointment, until
// it starts. The judge has to be one who may grade it there and is not already
// grading something else at that time.
func (s *Service) SetAssignedJudge(ctx context.Context, req *connect.Request[queryv1.JudgingScheduleServiceSetAssignedJudgeRequest]) (*connect.Response[queryv1.JudgingScheduleServiceSetAssignedJudgeResponse], error) {
	m := req.Msg
	var out *queryv1.JudgingScheduleServiceSetAssignedJudgeResponse
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		now := s.now()
		b, err := loadBoard(ctx, tx, m.HackathonId, now, true)
		if err != nil {
			return err
		}
		a := b.find(m.AppointmentId)
		if b.schedule == nil || a == nil {
			return noAppointment()
		}
		j, err := loadJudging(ctx, tx, b, now)
		if err != nil {
			return err
		}
		saved := j.savedBy(a.ID)
		if saved == nil || saved.Removed {
			return noJudgeNeeded()
		}
		if !saved.Open {
			return rpc.PreconditionFailed("This presentation has started, or a judge has begun on it, so its judge stays.")
		}

		if m.JudgeId != nil {
			i := slices.IndexFunc(j.roster.Judges, func(judge schedule.JudgeInput) bool { return judge.ID == *m.JudgeId })
			if i < 0 {
				return rpc.NotFound("That judge cannot be assigned. A guest judge needs a room or table of their own.")
			}
			judge := j.roster.Judges[i]
			name, ok := j.roster.Names[judge.ID]
			if !ok {
				name = "That judge"
			}
			if slices.Contains(judge.TeamEntryIDs, saved.EntryID) {
				return rpc.BadRequest(name + " is on this project's team, so they can't grade it.")
			}
			if !judge.MayGrade(saved.EntryID, saved.ChallengeID, saved.RoomID) {
				room, _ := b.inv.names.room(saved.RoomID)
				return rpc.BadRequest(name + " cannot grade " + b.inv.names.label(saved.ChallengeID) + " at " + room + ".")
			}
			for _, c := range schedule.JudgeChoices(j.roster, *saved, j.saved) {
				if c.JudgeID == judge.ID && c.BookedWith != nil {
					with := "another project"
					if other := b.find(*c.BookedWith); other != nil {
						with = other.EntryTitle
					}
					return rpc.Conflict(name + " is already grading " + with + " at that time.")
				}
			}
		}

		if err := dbq.New(tx).ScheduleAppointmentJudge(ctx, dbq.ScheduleAppointmentJudgeParams{ID: a.ID, AssignedJudgeID: m.JudgeId}); err != nil {
			return err
		}
		out = &queryv1.JudgingScheduleServiceSetAssignedJudgeResponse{AppointmentId: a.ID, FromJudgeId: a.AssignedJudgeID, ToJudgeId: m.JudgeId}
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Entry{
		UserID: rpc.CallerFrom(ctx).ID, Action: "judging.schedule.setJudge", ResourceID: out.AppointmentId,
		Metadata: map[string]any{"hackathonId": m.HackathonId, "appointmentId": out.AppointmentId, "fromJudgeId": ptrValue(out.FromJudgeId), "toJudgeId": ptrValue(out.ToJudgeId)},
	})
	return connect.NewResponse(out), nil
}

// ptrValue is the string a pointer holds, or nil, as JSON has it.
func ptrValue(p *string) any {
	if p == nil {
		return nil
	}
	return *p
}

// SetAutoRebalance turns on or off moving presentations off judges who left or went
// quiet.
func (s *Service) SetAutoRebalance(ctx context.Context, req *connect.Request[queryv1.JudgingScheduleServiceSetAutoRebalanceRequest]) (*connect.Response[queryv1.JudgingScheduleServiceSetAutoRebalanceResponse], error) {
	m := req.Msg
	if err := s.hackathonExists(ctx, m.HackathonId); err != nil {
		return nil, err
	}
	if _, err := judging.EnsureConfig(ctx, s.db, m.HackathonId); err != nil {
		return nil, err
	}
	if err := dbq.New(s.db).ScheduleAutoRebalanceSet(ctx, dbq.ScheduleAutoRebalanceSetParams{HackathonID: m.HackathonId, AutoRebalance: m.Enabled}); err != nil {
		return nil, err
	}
	s.record(ctx, audit.Entry{
		UserID: rpc.CallerFrom(ctx).ID, Action: "judging.schedule.setAutoRebalance", ResourceID: m.HackathonId,
		Metadata: map[string]any{"enabled": m.Enabled},
	})
	return connect.NewResponse(&queryv1.JudgingScheduleServiceSetAutoRebalanceResponse{Enabled: m.Enabled}), nil
}
