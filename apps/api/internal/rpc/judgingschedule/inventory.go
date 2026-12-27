package judgingschedule

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"golang.org/x/sync/errgroup"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/jstext"
	"github.com/DataScience-GT/query/apps/api/internal/jstime"
	"github.com/DataScience-GT/query/apps/api/internal/judging"
	"github.com/DataScience-GT/query/apps/api/internal/judging/schedule"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
)

// The minutes the timing form starts with, for a request that leaves them out.
const (
	defaultSetup, defaultJudging, defaultTeardown = 2, 6, 2
	defaultSameBuilding, defaultCrossBuilding     = 10, 20
)

// maxExtraDropped is how many more tables than the judges can staff solve leaves
// out, to give every presentation a judge.
const maxExtraDropped = 3

func orDefault(p *int32, fallback int32) int32 {
	if p == nil {
		return fallback
	}
	return *p
}

// requestTiming is the timing a request names, with the minutes it left out filled
// in. A timing the window or the breaks make impossible is refused with every
// problem it has.
func requestTiming(m *queryv1.JudgingScheduleServiceTiming) (schedule.Timing, error) {
	timing := schedule.Timing{
		WindowStart:               jstime.Millis(m.WindowStart.AsTime()),
		WindowEnd:                 jstime.Millis(m.WindowEnd.AsTime()),
		SetupMinutes:              orDefault(m.SetupMinutes, defaultSetup),
		JudgingMinutes:            orDefault(m.JudgingMinutes, defaultJudging),
		TeardownMinutes:           orDefault(m.TeardownMinutes, defaultTeardown),
		SameBuildingBreakMinutes:  orDefault(m.SameBuildingBreakMinutes, defaultSameBuilding),
		CrossBuildingBreakMinutes: orDefault(m.CrossBuildingBreakMinutes, defaultCrossBuilding),
	}
	var violations []rpc.Violation
	for _, problem := range timing.Problems() {
		violations = append(violations, rpc.Violation{Field: "window_end", Message: problem})
	}
	if len(violations) > 0 {
		return timing, rpc.Invalid(violations...)
	}
	return timing, nil
}

// savedTiming is the timing a schedule was saved with.
func savedTiming(row dbq.JudgingSchedule) schedule.Timing {
	return schedule.Timing{
		WindowStart: row.WindowStart, WindowEnd: row.WindowEnd,
		SetupMinutes: row.SetupMinutes, JudgingMinutes: row.JudgingMinutes, TeardownMinutes: row.TeardownMinutes,
		SameBuildingBreakMinutes: row.SameBuildingBreakMinutes, CrossBuildingBreakMinutes: row.CrossBuildingBreakMinutes,
	}
}

func assertWindowAhead(timing schedule.Timing, now time.Time) error {
	if !timing.WindowStart.After(now) {
		return rpc.BadRequest("The judging window has already started. Pick a start time in the future.")
	}
	return nil
}

// savedSchedule is the edition's schedule, or nil when none is saved.
func savedSchedule(ctx context.Context, db dbq.DBTX, hackathonID string, lock bool) (*dbq.JudgingSchedule, error) {
	q := dbq.New(db)
	get := q.ScheduleByHackathon
	if lock {
		get = q.ScheduleByHackathonForUpdate
	}
	row, err := get(ctx, hackathonID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &row, err
}

// inventory is what a schedule is built from: the edition's challenges, every room
// (archived too, for the buildings of old bookings) and its projects.
type inventory struct {
	challenges []dbq.JudgingChallenge
	rooms      []dbq.ScheduleRoomsRow
	plan       schedule.Plan
	names      names
	// moveRooms and sponsors are the rooms and sponsor challenges as the move
	// finder and the judge plan take them.
	moveRooms []schedule.MoveRoom
	sponsors  map[string]bool
}

func readInventory(ctx context.Context, db dbq.DBTX, hackathonID string) (*inventory, error) {
	q := dbq.New(db)
	var (
		challenges []dbq.JudgingChallenge
		rooms      []dbq.ScheduleRoomsRow
		rows       []dbq.ScheduleMembershipsRow
	)
	err := reads(ctx, db,
		func(ctx context.Context) (err error) { challenges, err = q.GradeChallenges(ctx, hackathonID); return },
		func(ctx context.Context) (err error) { rooms, err = q.ScheduleRooms(ctx, hackathonID); return },
		func(ctx context.Context) (err error) { rows, err = q.ScheduleMemberships(ctx, hackathonID); return },
	)
	if err != nil {
		return nil, err
	}

	inv := &inventory{challenges: challenges, rooms: rooms, sponsors: map[string]bool{}}
	n := names{labels: map[string]string{}, titles: map[string]string{}, rooms: map[string]dbq.ScheduleRoomsRow{}}
	for _, c := range challenges {
		n.labels[c.ID] = c.Label
		if judging.IsSponsorChallenge(c) {
			inv.sponsors[c.ID] = true
		}
	}
	plain := make([]dbq.JudgingRoom, len(rooms))
	for i, r := range rooms {
		plain[i] = r.JudgingRoom
		n.rooms[r.JudgingRoom.ID] = r
		inv.moveRooms = append(inv.moveRooms, schedule.MoveRoom{ID: r.JudgingRoom.ID, ChallengeID: r.JudgingRoom.ChallengeID, BuildingID: r.JudgingRoom.BuildingID})
	}
	memberships := make([]schedule.Membership, len(rows))
	for i, m := range rows {
		memberships[i] = schedule.Membership{EntryID: m.EntryID, ChallengeID: m.ChallengeID}
		n.titles[m.EntryID] = m.Title
	}
	inv.names = n
	inv.plan = schedule.SelectPlan(challenges, plain, memberships)
	return inv, nil
}

// reads runs independent reads together on the pool, as the TypeScript did, and one
// after another in a transaction, where a connection takes one query at a time.
func reads(ctx context.Context, db dbq.DBTX, fns ...func(context.Context) error) error {
	if _, inTx := db.(pgx.Tx); inTx {
		for _, fn := range fns {
			if err := fn(ctx); err != nil {
				return err
			}
		}
		return nil
	}
	g, ctx := errgroup.WithContext(ctx)
	for _, fn := range fns {
		g.Go(func() error { return fn(ctx) })
	}
	return g.Wait()
}

// names puts the ids of an edition into words, with a stand-in for what is gone.
type names struct {
	labels, titles map[string]string
	rooms          map[string]dbq.ScheduleRoomsRow
}

func (n names) label(id string) string {
	if label, ok := n.labels[id]; ok {
		return label
	}
	return "Removed challenge"
}

func (n names) title(id string) string {
	if title, ok := n.titles[id]; ok {
		return title
	}
	return "Removed project"
}

// room is a room's name and building, which are stand-ins for one that is gone.
func (n names) room(id string) (string, *string) {
	if r, ok := n.rooms[id]; ok {
		return r.JudgingRoom.Name, r.BuildingName
	}
	return "Removed room or table", nil
}

// tables is how many of these rooms are tables.
func (n names) tables(rooms []schedule.PlanRoom) int {
	count := 0
	for _, r := range rooms {
		if n.rooms[r.ID].JudgingRoom.Kind == "table" {
			count++
		}
	}
	return count
}

// teamsOfJudges is the judge desk's own-team rule (grade.isOnEntryTeam) for every
// judge at once: a member by their account, a guest by the accounts of their live
// sessions; on a project by a linked member, by an address listed on it, or by the
// portal team that submitted it.
const teamsOfJudges = `
WITH account AS (
  SELECT id AS judge_id, user_id FROM judging_judge WHERE hackathon_id = $1 AND kind = 'member' AND user_id IS NOT NULL
  UNION
  SELECT judge_id, user_id FROM judging_guest_session
  WHERE hackathon_id = $1 AND judge_id IS NOT NULL AND user_id IS NOT NULL
    AND revoked_at IS NULL AND admitted_at IS NOT NULL AND expires_at > $2
), address AS (
  SELECT a.judge_id, lower(u.email) AS email FROM account a JOIN "user" u ON u.id = a.user_id
  UNION
  SELECT a.judge_id, lower(j.email) FROM account a JOIN judge j ON j.user_id = a.user_id AND j.hackathon_id = $1
), member AS (
  SELECT m.entry_id, m.user_id, lower(m.email) AS email
  FROM judging_entry_member m JOIN judging_entry e ON e.id = m.entry_id
  WHERE e.hackathon_id = $1
)
SELECT a.judge_id::text, m.entry_id::text FROM account a JOIN member m ON m.user_id = a.user_id
UNION
SELECT d.judge_id::text, m.entry_id::text FROM address d JOIN member m ON m.email = d.email
UNION
SELECT a.judge_id::text, e.id::text
FROM account a
JOIN hackathon_participant pa ON pa.user_id = a.user_id
JOIN hackathon_project hp ON hp.team_id = pa.team_id OR hp.submitted_by_id = pa.id
JOIN judging_entry e ON e.source_project_id = hp.id AND e.hackathon_id = $1
ORDER BY 1, 2`

// readRoster is the judges an edition can give presentations to, with every judge's
// name. A guest whose session has run out, or whom no organizer has let in, is not
// on it: nothing is handed to them, and what they hold is given again.
func readRoster(ctx context.Context, db dbq.DBTX, hackathonID string, inv *inventory, now time.Time) (schedule.Roster, error) {
	q := dbq.New(db)
	var (
		judges []dbq.JudgingJudge
		seats  []dbq.ScheduleSeatsRow
		teams  []schedule.TeamMember
	)
	err := reads(ctx, db,
		func(ctx context.Context) (err error) { judges, err = q.ScheduleJudges(ctx, hackathonID); return },
		func(ctx context.Context) (err error) {
			seats, err = q.ScheduleSeats(ctx, dbq.ScheduleSeatsParams{HackathonID: hackathonID, Now: now})
			return
		},
		func(ctx context.Context) error {
			rows, err := db.Query(ctx, teamsOfJudges, hackathonID, now)
			if err != nil {
				return err
			}
			teams, err = pgx.CollectRows(rows, pgx.RowToStructByPos[schedule.TeamMember])
			return err
		},
	)
	if err != nil {
		return schedule.Roster{}, err
	}
	source := schedule.RosterSource{Challenges: inv.challenges, Rooms: inv.plan.Rooms, Teams: teams}
	for _, j := range judges {
		source.Judges = append(source.Judges, schedule.JudgeRow{ID: j.ID, Kind: j.Kind, UserID: j.UserID, DisplayName: j.DisplayName})
	}
	for _, seat := range seats {
		source.Seats = append(source.Seats, schedule.GuestSeat{JudgeID: *seat.JudgeID, RoomID: seat.RoomID, CreatedAt: seat.CreatedAt})
	}
	return schedule.RosterOf(source), nil
}

// planOf is the solver's inputs and fingerprint for the edition as it stands.
func (inv *inventory) planOf(timing schedule.Timing) (schedule.PlanInputs, string, error) {
	if len(inv.plan.Tasks) == 0 {
		return schedule.PlanInputs{}, "", rpc.PreconditionFailed("No project is entered in a scheduled challenge yet. Import or promote projects, then build the schedule.")
	}
	return inv.plan.Inputs(timing), inv.plan.Fingerprint(timing), nil
}

// solved is the edition solved for one timing.
type solved struct {
	inputs      schedule.PlanInputs
	result      schedule.SolverResult
	fingerprint string
	// roomsLeftOut is the tables left out because the judges cannot staff them all
	// at once.
	roomsLeftOut int
	// key names the schedule for Save; empty when there is none.
	key string
}

// solve solves the edition for a timing with the built-in solver. Given member
// judges, it schedules only the tables they can staff at once, so presentations
// spread over the day instead of waiting for a judge, and falls back to every table
// when that cannot fit them all.
func (s *Service) solve(inv *inventory, timing schedule.Timing, judges []schedule.JudgeInput) (*solved, error) {
	every, fingerprint, err := inv.planOf(timing)
	if err != nil {
		return nil, err
	}
	made := solved{inputs: every, fingerprint: fingerprint}
	byName := func(a, b schedule.PlanRoom) int {
		nameA, _ := inv.names.room(a.ID)
		nameB, _ := inv.names.room(b.ID)
		return numericCompare(nameA, nameB)
	}

	var best *solved
	if slices.ContainsFunc(judges, func(j schedule.JudgeInput) bool { return j.Kind == judging.KindMember }) {
		// Filling every seat exactly can still leave a few presentations without a
		// judge, so leave out up to maxExtraDropped more tables for full coverage, or
		// the fewest unjudged.
		last, fewest := len(every.Rooms), 0
		for extra := 0; extra <= maxExtraDropped; extra++ {
			rooms := schedule.RoomsJudgesCanStaff(every, judges, byName, extra)
			if extra > 0 && len(rooms) == last {
				break
			}
			last = len(rooms)
			tried := every
			if len(rooms) < len(every.Rooms) {
				tried.Rooms = rooms
			}
			result, err := s.solver(tried)
			if err != nil {
				return nil, err
			}
			if !result.OK {
				if len(rooms) == len(every.Rooms) {
					made.result = result
					return &made, nil
				}
				break
			}
			unjudged := len(tried.Tasks) - len(schedule.AssignJudges(tried, result.Placements, judges, nil).Assignment)
			if best == nil || unjudged < fewest {
				best, fewest = &solved{inputs: tried, result: result, fingerprint: fingerprint}, unjudged
			}
			if unjudged == 0 {
				break
			}
		}
	}
	if best == nil {
		result, err := s.solver(every)
		if err != nil {
			return nil, err
		}
		best = &solved{inputs: every, result: result, fingerprint: fingerprint}
	}
	best.roomsLeftOut = len(every.Rooms) - len(best.inputs.Rooms)
	if best.result.OK {
		best.key = schedule.CandidateKey(fingerprint, best.result.Relaxed, best.result.Placements)
	}
	return best, nil
}

// solveOrNull is solve, or nil when the solver failed: it fails when a check of its
// own answer does, and the backup covers for that. Nothing to schedule is for the
// organiser to hear, so that stays an error.
func (s *Service) solveOrNull(inv *inventory, timing schedule.Timing, judges []schedule.JudgeInput) (*solved, error) {
	made, err := s.solve(inv, timing, judges)
	if _, ok := errors.AsType[*connect.Error](err); ok {
		return nil, err
	}
	if err != nil {
		slog.Error("judging: the built-in solver failed", "err", err)
		return nil, nil
	}
	return made, nil
}

// mayHaveMissed says whether the built-in solver's miss may be its own. A capacity
// or overload diagnostic is a proof that no schedule fits, which no solver can beat;
// a presentation left unplaced is only where its search gave up.
func mayHaveMissed(result schedule.SolverResult) bool {
	return !result.OK && !slices.ContainsFunc(result.Diagnostics, func(d schedule.PlanDiagnostic) bool {
		return d.Kind != schedule.DiagnosticUnplaced
	})
}

// explain is the solver's diagnostics as sentences an organiser can act on.
func (n names) explain(diagnostics []schedule.PlanDiagnostic) []string {
	var sentences, leftOver []string
	for _, d := range diagnostics {
		switch {
		case d.Kind == schedule.DiagnosticCapacity && d.Rooms == 0:
			sentences = append(sentences, fmt.Sprintf(`"%s" has %s but no room or table in a building. Add one for it, or judge it unscheduled.`,
				n.label(d.ChallengeID), jstext.Plural(d.Presentations, "presentation", "presentations")))
		case d.Kind == schedule.DiagnosticCapacity:
			sentences = append(sentences, fmt.Sprintf(`"%s" has %s but its %s hold %d in this window. Add a room or table, lengthen the window or shorten the presentations.`,
				n.label(d.ChallengeID), jstext.Plural(d.Presentations, "presentation", "presentations"), jstext.Plural(d.Rooms, "room or table", "rooms or tables"), d.Capacity))
		case d.Kind == schedule.DiagnosticOverload:
			sentences = append(sentences, fmt.Sprintf(`"%s" presents %s, which takes %d slots with breaks; the window has %d. Lengthen the window or shorten the breaks.`,
				n.title(d.EntryID), jstext.Plural(d.Presentations, "time", "times"), d.SlotsNeeded, d.Slots))
		default:
			leftOver = append(leftOver, fmt.Sprintf(`"%s" for %s`, n.title(d.EntryID), n.label(d.ChallengeID)))
		}
	}
	if len(leftOver) > 0 {
		shown := strings.Join(leftOver[:min(5, len(leftOver))], ", ")
		more := ""
		if len(leftOver) > 5 {
			more = fmt.Sprintf(" and %d more", len(leftOver)-5)
		}
		sentences = append(sentences, fmt.Sprintf("No schedule fits every presentation, even with shorter breaks between buildings. Left over: %s%s. Lengthen the window, add rooms or tables, or shorten the breaks.", shown, more))
	}
	return sentences
}

// advice is what the organiser could change to improve this solve, in words.
func (inv *inventory) advice(roster schedule.Roster, inputs schedule.PlanInputs, result schedule.PlanResult, timing schedule.Timing) []*queryv1.JudgingScheduleServiceAdvice {
	rooms := make([]schedule.AdviceRoom, len(inv.plan.Rooms))
	for i, room := range inv.plan.Rooms {
		row := inv.names.rooms[room.ID].JudgingRoom
		rooms[i] = schedule.AdviceRoom{PlanRoom: room, Name: row.Name, Table: row.Kind == "table"}
	}
	found := schedule.AdviceFor(schedule.AdviceSource{
		Inputs: inputs, Result: result, Rooms: rooms, Judges: roster.Judges,
		LabelOf: inv.names.label, SlotMinutes: timing.SlotMinutes(),
	})
	out := make([]*queryv1.JudgingScheduleServiceAdvice, len(found))
	for i, a := range found {
		out[i] = &queryv1.JudgingScheduleServiceAdvice{Kind: a.Kind, Message: a.Message}
		if a.Action != nil {
			action := &queryv1.JudgingScheduleServiceAdviceAction{
				Type: a.Action.Type, RoomIds: a.Action.RoomIDs, ChallengeId: a.Action.ChallengeID,
				BuildingId: a.Action.BuildingID, Count: rpc.N32(a.Action.Count),
			}
			for _, r := range a.Action.Rooms {
				action.Rooms = append(action.Rooms, &queryv1.JudgingScheduleServiceAdviceRoom{ChallengeId: r.ChallengeID, BuildingId: r.BuildingID, Name: r.Name})
			}
			out[i].Action = action
		}
	}
	return out
}

// projectsOf is how many projects present: each has a presentation in each challenge
// it entered.
func projectsOf(inputs schedule.PlanInputs) int {
	projects := map[string]bool{}
	for _, t := range inputs.Tasks {
		projects[t.EntryID] = true
	}
	return len(projects)
}

// outcome is a schedule that passed the checks, from the solver or from CP-SAT.
type outcome struct {
	relaxed       bool
	score         schedule.PlanScore
	placements    []schedule.Placement
	reducedBreaks []schedule.ReducedBreak
}

// describePlan is a schedule as the preview shows it.
func describePlan(o outcome, inputs schedule.PlanInputs, n names, timing schedule.Timing, roomsLeftOut int) *queryv1.JudgingScheduleServicePreviewResponse {
	minutes := timing.SlotMinutes()
	sponsorEnd, sponsorIdle, allEnd, changes, lessBreaks := o.score[0], o.score[1], o.score[2], o.score[3], o.score[4]
	summary := &queryv1.JudgingScheduleServiceSummary{
		SponsorRoomIdleMinutes: rpc.N32(sponsorIdle * minutes),
		BuildingChanges:        rpc.N32(changes),
		BreakMinutes:           rpc.N32(abs(lessBreaks) * minutes),
	}
	if sponsorEnd > 0 {
		summary.SponsorsDoneAt = rpc.TS(timing.SlotStartsAt(sponsorEnd))
	}
	if allEnd > 0 {
		summary.AllDoneAt = rpc.TS(timing.SlotStartsAt(allEnd))
	}

	plan := &queryv1.JudgingScheduleServicePreviewResponse{
		Slots: rpc.N32(inputs.Slots), SlotMinutes: rpc.N32(minutes), Presentations: rpc.N32(len(inputs.Tasks)),
		Projects: rpc.N32(projectsOf(inputs)), Rooms: rpc.N32(len(inputs.Rooms)), Tables: rpc.N32(n.tables(inputs.Rooms)),
		RoomsLeftOut: rpc.N32(roomsLeftOut), Ok: true, Relaxed: o.relaxed, Summary: summary,
	}
	for _, p := range o.placements {
		room, building := n.room(p.RoomID)
		times := timing.AppointmentTimes(p.Slot)
		plan.Appointments = append(plan.Appointments, &queryv1.JudgingScheduleServicePlannedAppointment{
			EntryId: p.EntryID, EntryTitle: n.title(p.EntryID), ChallengeId: p.ChallengeID, ChallengeLabel: n.label(p.ChallengeID),
			RoomId: p.RoomID, RoomName: room, BuildingName: building, Slot: rpc.N32(p.Slot),
			StartsAt: rpc.TS(times.StartsAt), DeadlineAt: rpc.TS(times.DeadlineAt), EndsAt: rpc.TS(times.EndsAt),
		})
	}
	slices.SortStableFunc(plan.Appointments, func(a, b *queryv1.JudgingScheduleServicePlannedAppointment) int {
		if a.Slot != b.Slot {
			return int(a.Slot - b.Slot)
		}
		return jstext.LocaleCompare(a.RoomName, b.RoomName)
	})
	for _, r := range o.reducedBreaks {
		from, _ := n.room(r.FromRoomID)
		to, _ := n.room(r.ToRoomID)
		plan.ReducedBreaks = append(plan.ReducedBreaks, &queryv1.JudgingScheduleServiceReducedBreak{
			EntryId: r.EntryID, EntryTitle: n.title(r.EntryID), FromRoomName: from, ToRoomName: to,
			BreakMinutes: rpc.N32(r.Gap * minutes),
		})
	}
	return plan
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// upload is a CP-SAT solution checked against the edition as it stands, with its
// judges checked against the judges as they are now.
type upload struct {
	inputs      schedule.PlanInputs
	fingerprint string
	solution    schedule.Solution
	key         string
}

func (inv *inventory) readUpload(timing schedule.Timing, text string, judges []schedule.JudgeInput) (*upload, error) {
	inputs, fingerprint, err := inv.planOf(timing)
	if err != nil {
		return nil, err
	}
	read, err := schedule.ReadCPSATSolution(inputs, fingerprint, text, judges)
	if err != nil {
		return nil, rpc.BadRequest(err.Error())
	}
	return &upload{inputs, fingerprint, read, schedule.CandidateKey(fingerprint, read.Relaxed, read.Placements)}, nil
}

func (u *upload) outcome() outcome {
	return outcome{u.solution.Relaxed, u.solution.Score, u.solution.Placements, u.solution.ReducedBreaks}
}

// describeJudging is what a CP-SAT preview says about the judges.
func (u *upload) describeJudging(judges []schedule.JudgeInput) *queryv1.JudgingScheduleServicePlanJudging {
	return &queryv1.JudgingScheduleServicePlanJudging{
		Judges: rpc.N32(len(judges)), Presentations: rpc.N32(len(u.inputs.Tasks)),
		Unassigned: rpc.N32(u.solution.Judging.Metrics.Unassigned), Source: u.solution.Judging.Source,
	}
}
