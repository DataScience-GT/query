package judgingschedule

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"reflect"
	"slices"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/jstext"
	"github.com/DataScience-GT/query/apps/api/internal/judging"
	"github.com/DataScience-GT/query/apps/api/internal/judging/grade"
	"github.com/DataScience-GT/query/apps/api/internal/judging/schedule"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
)

// appointment is a saved appointment with where it stands.
type appointment struct {
	dbq.ScheduleAppointmentsRow
	schedule.Standing
}

// board is the saved schedule with everything the board and the move pickers need.
type board struct {
	schedule     *dbq.JudgingSchedule
	inv          *inventory
	evaluations  []schedule.BoardEvaluation
	presence     []schedule.BoardPresence
	rootIDOf     func(string) string
	appointments []appointment
	// staffed is the rooms a judge was seen in lately.
	staffed map[string]bool
}

// loadBoard reads the edition's schedule and what stands against it. With lock the
// schedule row is held until the transaction ends, so moves and judge assignments
// take turns.
func loadBoard(ctx context.Context, db dbq.DBTX, hackathonID string, now time.Time, lock bool) (*board, error) {
	saved, err := savedSchedule(ctx, db, hackathonID, lock)
	if err != nil {
		return nil, err
	}
	q := dbq.New(db)
	b := &board{schedule: saved}
	var (
		booked      []dbq.ScheduleAppointmentsRow
		evaluations []dbq.ScheduleEvaluationsRow
		presence    []dbq.SchedulePresenceRow
	)
	err = reads(ctx, db,
		func(ctx context.Context) (err error) { b.inv, err = readInventory(ctx, db, hackathonID); return },
		func(ctx context.Context) (err error) {
			if saved != nil {
				booked, err = q.ScheduleAppointments(ctx, saved.ID)
			}
			return
		},
		func(ctx context.Context) (err error) {
			if saved != nil {
				evaluations, err = q.ScheduleEvaluations(ctx, hackathonID)
			}
			return
		},
		func(ctx context.Context) (err error) { presence, err = q.SchedulePresence(ctx, hackathonID); return },
	)
	if err != nil {
		return nil, err
	}
	for _, e := range evaluations {
		b.evaluations = append(b.evaluations, schedule.BoardEvaluation{
			JudgeID: e.JudgeID, ChallengeID: e.ChallengeID, AppointmentID: e.AppointmentID, RatingsComplete: e.RatingsComplete,
			EntryID: e.EntryID,
		})
	}
	for _, p := range presence {
		b.presence = append(b.presence, schedule.BoardPresence{JudgeID: p.JudgeID, RoomID: p.RoomID, JoinedAt: p.JoinedAt, LastSeenAt: p.LastSeenAt, LeftAt: p.LeftAt})
	}
	inv := b.inv

	roots := make(map[string]string, len(inv.challenges))
	for _, c := range inv.challenges {
		if root := judging.RootOf(inv.challenges, c.ID); root != nil {
			roots[c.ID] = root.ID
		}
	}
	b.rootIDOf = func(id string) string { return roots[id] }

	rows := make([]schedule.Booked, len(booked))
	for i, a := range booked {
		rows[i] = schedule.Booked{ID: a.ID, EntryID: a.EntryID, ChallengeID: a.ChallengeID, StartsAt: a.StartsAt, DeadlineAt: a.DeadlineAt}
	}
	standings := schedule.WithStatus(rows, b.evaluations, b.rootIDOf, now)
	for i, a := range booked {
		b.appointments = append(b.appointments, appointment{a, standings[i]})
	}
	b.staffed = schedule.StaffedRoomIDs(b.presence, now)
	return b, nil
}

func (b *board) find(id string) *appointment {
	for i := range b.appointments {
		if b.appointments[i].ID == id {
			return &b.appointments[i]
		}
	}
	return nil
}

// planned is the presentations the edition's scheduled challenges ask for.
func (b *board) planned() map[string]bool {
	keys := make(map[string]bool, len(b.inv.plan.Tasks))
	for _, t := range b.inv.plan.Tasks {
		keys[schedule.TaskKey(t.EntryID, t.ChallengeID)] = true
	}
	return keys
}

// removed says the project was deleted, or is no longer in this challenge, since the
// schedule was saved.
func (a appointment) removed(planned map[string]bool) bool {
	return a.EntryDeletedAt != nil || !planned[schedule.TaskKey(a.EntryID, a.ChallengeID)]
}

// judgingState is the board's judges: who can be given presentations, and the saved
// appointments the way the assigner takes them. An appointment is open to a new judge
// while it has not started and nobody has begun an evaluation. A draft that lost its
// deadline is not a beginning: it stayed behind when its time ran out unsubmitted, and
// the presentation may have been moved since. Its answers are kept either way.
type judgingState struct {
	roster schedule.Roster
	saved  []schedule.SavedAppointment
	drafts []dbq.ScheduleDraftsRow
	plan   schedule.JudgePlan
	timing schedule.Timing
}

func loadJudging(ctx context.Context, db dbq.DBTX, b *board, now time.Time) (*judgingState, error) {
	hackathonID := b.schedule.HackathonID
	var (
		roster schedule.Roster
		drafts []dbq.ScheduleDraftsRow
	)
	err := reads(ctx, db,
		func(ctx context.Context) (err error) {
			roster, err = readRoster(ctx, db, hackathonID, b.inv, now)
			return
		},
		func(ctx context.Context) (err error) {
			drafts, err = dbq.New(db).ScheduleDrafts(ctx, hackathonID)
			return
		},
	)
	if err != nil {
		return nil, err
	}

	timing := savedTiming(*b.schedule)
	planned := b.planned()
	started := func(a appointment) bool {
		return slices.ContainsFunc(drafts, func(d dbq.ScheduleDraftsRow) bool {
			if d.EntryID != a.EntryID || (d.AppointmentID != nil && d.DeadlineAt == nil) {
				return false
			}
			if d.AppointmentID != nil {
				return *d.AppointmentID == a.ID
			}
			root := judging.RootOf(b.inv.challenges, d.ChallengeID)
			return root != nil && root.ID == a.ChallengeID
		})
	}
	var saved []schedule.SavedAppointment
	for _, a := range b.appointments {
		// Saved appointments sit on the grid; one that does not has no slot to compare.
		slot, ok := timing.SlotAt(a.StartsAt)
		if !ok {
			continue
		}
		saved = append(saved, schedule.SavedAppointment{
			ID: a.ID, EntryID: a.EntryID, ChallengeID: a.ChallengeID, RoomID: a.RoomID, Slot: slot, AssignedJudgeID: a.AssignedJudgeID,
			Removed: a.removed(planned), Open: a.Status == judging.StatusFuture && !started(a),
		})
	}
	j := &judgingState{roster: roster, saved: saved, drafts: drafts, timing: timing}
	j.plan = b.judgePlan(j)
	return j, nil
}

// judgePlan is the saved appointments as the judge assigner takes them, for the
// roster the state holds.
func (b *board) judgePlan(j *judgingState) schedule.JudgePlan {
	ids := make(map[string]bool, len(j.roster.Judges))
	for _, judge := range j.roster.Judges {
		ids[judge.ID] = true
	}
	return schedule.JudgePlanOf(schedule.JudgePlanSource{
		Rooms: b.inv.moveRooms, SponsorChallengeIDs: b.inv.sponsors, Grid: j.timing.Grid(), Appointments: j.saved, JudgeIDs: ids,
	})
}

// stale says the appointments or judges differ from when they were last read.
func (j *judgingState) stale(than *judgingState) bool {
	return !reflect.DeepEqual(j.saved, than.saved) || !reflect.DeepEqual(j.roster.Judges, than.roster.Judges)
}

// boardJudging is what the board shows about judges: loads, and where there are too
// few.
func (j *judgingState) boardJudging(b *board, now time.Time) *queryv1.JudgingScheduleServiceBoardJudging {
	var live []schedule.SavedAppointment
	for _, a := range j.saved {
		if !a.Removed {
			live = append(live, a)
		}
	}
	out := &queryv1.JudgingScheduleServiceBoardJudging{Judges: rpc.N32(len(j.roster.Judges))}
	loads := map[string]int{}
	var loaded []string
	unassigned := 0
	for _, a := range live {
		if a.AssignedJudgeID != nil {
			out.Assigned++
			if loads[*a.AssignedJudgeID] == 0 {
				loaded = append(loaded, *a.AssignedJudgeID)
			}
			loads[*a.AssignedJudgeID]++
		}
		if a.Open && a.AssignedJudgeID == nil {
			unassigned++
		}
	}
	// Still waiting for a judge: ones that have started or are over cannot be given one.
	out.Unassigned = rpc.N32(unassigned)

	available := make(map[string]schedule.JudgeInput, len(j.roster.Judges))
	var listed []string
	for _, judge := range j.roster.Judges {
		available[judge.ID] = judge
		listed = append(listed, judge.ID)
	}
	for _, id := range loaded {
		if _, ok := available[id]; !ok {
			listed = append(listed, id)
		}
	}
	for _, id := range listed {
		judge, ok := available[id]
		load := &queryv1.JudgingScheduleServiceJudgeLoad{JudgeId: id, Name: nameOf(j.roster, id), Available: ok, Load: rpc.N32(loads[id])}
		if ok {
			load.Kind = &judge.Kind
			if judge.RoomID != nil {
				if room, known := b.inv.names.rooms[*judge.RoomID]; known {
					load.RoomName = &room.JudgingRoom.Name
				}
			}
		}
		out.Loads = append(out.Loads, load)
	}
	kindRank := func(l *queryv1.JudgingScheduleServiceJudgeLoad) int {
		if l.Kind != nil && *l.Kind == judging.KindGuest {
			return 1
		}
		return 0
	}
	slices.SortStableFunc(out.Loads, func(a, b *queryv1.JudgingScheduleServiceJudgeLoad) int {
		return cmp.Or(kindRank(a)-kindRank(b), jstext.LocaleCompare(a.Name, b.Name))
	})

	from := j.timing.FirstSlotFrom(now)
	for _, w := range schedule.JudgeShortfalls(j.plan.Inputs, j.plan.Placements, j.roster.Judges, j.plan.Current) {
		if w.Slot < from {
			continue
		}
		label := b.inv.names.label(w.ChallengeID)
		out.Warnings = append(out.Warnings, warning(j.timing, w, label))
	}
	return out
}

// nameOf is a judge's name, which is a stand-in for one who is gone.
func nameOf(r schedule.Roster, id string) string {
	if name, ok := r.Names[id]; ok {
		return name
	}
	return "Removed judge"
}

func warning(timing schedule.Timing, w schedule.JudgeShortfall, label string) *queryv1.JudgingScheduleServiceWarning {
	return &queryv1.JudgingScheduleServiceWarning{
		Slot: rpc.N32(w.Slot), StartsAt: rpc.TS(timing.SlotStartsAt(w.Slot)), ChallengeId: w.ChallengeID, ChallengeLabel: label,
		Presentations: rpc.N32(w.Presentations), JudgesFree: rpc.N32(w.JudgesFree), Message: schedule.DescribeShortfall(w, label),
	}
}

// attendance is who is absent, and who may be given freed work, as of one read of the
// board.
type attendance struct {
	absent, receivers map[string]bool
	// underWay says the earliest open appointment is within schedule.LateWithin of
	// starting, the point at which a member never seen counts as absent.
	underWay bool
}

func (j *judgingState) attendanceAt(b *board, now time.Time) attendance {
	open := make(map[string]bool, len(j.saved))
	for _, s := range j.saved {
		open[s.ID] = s.Open
	}
	bookings := make([]schedule.Booking, len(b.appointments))
	var earliest time.Time
	haveOpen := false
	for i, a := range b.appointments {
		bookings[i] = schedule.Booking{AssignedJudgeID: a.AssignedJudgeID, StartsAt: a.StartsAt, Open: open[a.ID], Status: a.Status}
		if open[a.ID] && (!haveOpen || a.StartsAt.Before(earliest)) {
			earliest, haveOpen = a.StartsAt, true
		}
	}
	absent := schedule.AbsentJudgeIDs(j.roster.Judges, b.presence, bookings, now)
	return attendance{
		absent:    absent,
		receivers: schedule.ReceiverIDs(j.roster.Judges, b.presence, absent, now),
		underWay:  haveOpen && !now.Before(earliest.Add(-schedule.LateWithin)),
	}
}

// movedPresence says presence moved anyone in or out of the absent or receiving sets.
func (h attendance) movedPresence(than attendance) bool {
	return !maps.Equal(h.absent, than.absent) || !maps.Equal(h.receivers, than.receivers)
}

// givable is the roster without the absent judges. Of the rest, only receivers keep
// their challenges; the others stay able to grade nothing, so they keep what they
// hold and gain no more.
func givable(roster schedule.Roster, absent, receivers map[string]bool) schedule.Roster {
	out := schedule.Roster{Names: roster.Names}
	for _, judge := range roster.Judges {
		if absent[judge.ID] {
			continue
		}
		if !receivers[judge.ID] {
			judge.ChallengeIDs = nil
		}
		out.Judges = append(out.Judges, judge)
	}
	return out
}

// withoutAbsent is the judging with the judges who are absent set aside, for handing
// out work on a day when it matters. Before judging is under way nobody has checked
// in, so every judge may be given work; once it is, only receivers may.
func (j *judgingState) withoutAbsent(b *board, h attendance) *judgingState {
	receivers := h.receivers
	if !h.underWay {
		receivers = make(map[string]bool, len(j.roster.Judges))
		for _, judge := range j.roster.Judges {
			receivers[judge.ID] = true
		}
	}
	if len(h.absent) == 0 && !slices.ContainsFunc(j.roster.Judges, func(judge schedule.JudgeInput) bool { return !receivers[judge.ID] }) {
		return j
	}
	out := *j
	out.roster = givable(j.roster, h.absent, receivers)
	out.plan = b.judgePlan(&out)
	return &out
}

// Get is the board: every appointment with its status, the rooms and whether a judge
// is in each, and the presentations that have no appointment.
func (s *Service) Get(ctx context.Context, req *connect.Request[queryv1.JudgingScheduleServiceGetRequest]) (*connect.Response[queryv1.JudgingScheduleServiceGetResponse], error) {
	id := req.Msg.HackathonId
	if err := s.hackathonExists(ctx, id); err != nil {
		return nil, err
	}
	now := s.now()
	// Drafts past their deadline count as submitted; there is no worker that submits
	// them, so the board does before reading statuses.
	if err := grade.ReconcileDueDrafts(ctx, s.db, id, now); err != nil {
		return nil, err
	}
	// Same for judges who left: nothing else moves their presentations.
	s.RebalanceIfDue(ctx, id, now)
	b, err := loadBoard(ctx, s.db, id, now, false)
	if err != nil {
		return nil, err
	}
	auto, err := dbq.New(s.db).ScheduleAutoRebalance(ctx, id)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	var j *judgingState
	if b.schedule != nil {
		if j, err = loadJudging(ctx, s.db, b, now); err != nil {
			return nil, err
		}
	}

	planned, names := b.planned(), b.inv.names
	booked := make(map[string]bool, len(b.appointments))
	for _, a := range b.appointments {
		booked[schedule.TaskKey(a.EntryID, a.ChallengeID)] = true
	}
	scheduledRooms := make(map[string]bool, len(b.inv.plan.Rooms))
	for _, r := range b.inv.plan.Rooms {
		scheduledRooms[r.ID] = true
	}
	// Its judge can be chosen anew: it has not started and nobody has begun on it.
	assignable := map[string]bool{}
	progress := map[string]string{}
	if j != nil {
		for _, a := range j.saved {
			assignable[a.ID] = a.Open && !a.Removed
		}
		// Where each assigned judge has got on a presentation that has started.
		var live []schedule.ProgressAppointment
		for _, a := range b.appointments {
			if !a.removed(planned) {
				live = append(live, schedule.ProgressAppointment{
					ID: a.ID, EntryID: a.EntryID, ChallengeID: a.ChallengeID, StartsAt: a.StartsAt, DeadlineAt: a.DeadlineAt,
					AssignedJudgeID: a.AssignedJudgeID,
				})
			}
		}
		drafts := make([]schedule.ProgressDraft, len(j.drafts))
		for i, d := range j.drafts {
			drafts[i] = schedule.ProgressDraft{
				EntryID: d.EntryID, ChallengeID: d.ChallengeID, AppointmentID: d.AppointmentID,
				JudgeID: d.JudgeID, UpdatedAt: d.UpdatedAt, DeadlineAt: d.DeadlineAt,
			}
		}
		progress = schedule.JudgeProgressByID(live, b.evaluations, drafts, b.rootIDOf, now, &judging.SlotMinutes{SetupMinutes: b.schedule.SetupMinutes, JudgingMinutes: b.schedule.JudgingMinutes})
	}

	out := &queryv1.JudgingScheduleServiceGetResponse{ServerNow: rpc.TS(now)}
	if row := b.schedule; row != nil {
		timing := savedTiming(*row)
		out.Schedule = &queryv1.JudgingScheduleServiceSchedule{
			Id: row.ID, WindowStart: rpc.TS(row.WindowStart), WindowEnd: rpc.TS(row.WindowEnd), SetupMinutes: row.SetupMinutes, JudgingMinutes: row.JudgingMinutes,
			TeardownMinutes: row.TeardownMinutes, SameBuildingBreakMinutes: row.SameBuildingBreakMinutes, CrossBuildingBreakMinutes: row.CrossBuildingBreakMinutes,
			SlotMinutes: rpc.N32(timing.SlotMinutes()), ReducedBreaksAcknowledgedAt: rpc.TSPtr(row.ReducedBreaksAcknowledgedAt), FirstResultAt: rpc.TSPtr(row.FirstResultAt),
			CreatedAt: rpc.TS(row.CreatedAt), CanDrop: row.FirstResultAt == nil,
		}
	}
	for _, r := range b.inv.rooms {
		room := r.JudgingRoom
		if room.ArchivedAt != nil {
			continue
		}
		out.Rooms = append(out.Rooms, &queryv1.JudgingScheduleServiceRoom{
			Id: room.ID, Name: room.Name, Kind: room.Kind, BuildingId: room.BuildingID, BuildingName: r.BuildingName,
			ChallengeId: room.ChallengeID, ChallengeLabel: names.label(room.ChallengeID),
			// Takes appointments: in a building, serving a scheduled challenge.
			Scheduled: scheduledRooms[room.ID], Staffed: b.staffed[room.ID],
		})
	}
	for _, a := range b.appointments {
		roomName, building := names.room(a.RoomID)
		item := &queryv1.JudgingScheduleServiceAppointment{
			Id: a.ID, EntryId: a.EntryID, EntryTitle: a.EntryTitle, Removed: a.removed(planned), ChallengeId: a.ChallengeID, ChallengeLabel: names.label(a.ChallengeID),
			RoomId: a.RoomID, RoomName: roomName, BuildingName: building, StartsAt: rpc.TS(a.StartsAt), DeadlineAt: rpc.TS(a.DeadlineAt), EndsAt: rpc.TS(a.EndsAt),
			Revision: a.Revision, Status: a.Status, CanMove: a.CanMove, EvaluationCount: rpc.N32(a.EvaluationCount),
			AssignedJudgeId: a.AssignedJudgeID, CanAssignJudge: assignable[a.ID],
		}
		if a.AssignedJudgeID != nil {
			name := "Removed judge"
			if j != nil {
				name = nameOf(j.roster, *a.AssignedJudgeID)
			}
			item.AssignedJudgeName = &name
		}
		if p, ok := progress[a.ID]; ok {
			item.JudgeProgress = &p
		}
		out.Appointments = append(out.Appointments, item)
	}
	if j != nil {
		out.Judging = j.boardJudging(b, now)
		out.Judging.AutoRebalance = auto
		out.Judging.LastRebalancedAt = rpc.TSPtr(b.schedule.LastRebalancedAt)
		out.Judging.LastRebalanceChanged = b.schedule.LastRebalanceChanged
		for _, t := range b.inv.plan.Tasks {
			if !booked[schedule.TaskKey(t.EntryID, t.ChallengeID)] {
				out.Unscheduled = append(out.Unscheduled, task(names, t.EntryID, t.ChallengeID))
			}
		}
	}
	return connect.NewResponse(out), nil
}

func task(n names, entryID, challengeID string) *queryv1.JudgingScheduleServiceTask {
	return &queryv1.JudgingScheduleServiceTask{
		EntryId: entryID, EntryTitle: n.title(entryID), ChallengeId: challengeID, ChallengeLabel: n.label(challengeID),
	}
}
