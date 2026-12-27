package judgingschedule

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/apps/api/internal/audit"
	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/jstime"
	"github.com/DataScience-GT/query/apps/api/internal/judging"
	"github.com/DataScience-GT/query/apps/api/internal/judging/schedule"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
)

// choice is a free slot a presentation can take.
type choice struct {
	roomID, roomName string
	buildingName     *string
	schedule.AppointmentTimes
	reducedBreaks int
}

func (c choice) message() *queryv1.JudgingScheduleServiceChoice {
	return &queryv1.JudgingScheduleServiceChoice{
		RoomId: c.roomID, RoomName: c.roomName, BuildingName: c.buildingName,
		StartsAt: rpc.TS(c.StartsAt), DeadlineAt: rpc.TS(c.DeadlineAt), EndsAt: rpc.TS(c.EndsAt), ReducedBreaks: rpc.N32(c.reducedBreaks),
	}
}

// choices are the messages of a ranked list, and the first of them, which is the
// suggestion.
func choices(ranked []choice) ([]*queryv1.JudgingScheduleServiceChoice, *queryv1.JudgingScheduleServiceChoice) {
	out := make([]*queryv1.JudgingScheduleServiceChoice, len(ranked))
	for i, c := range ranked {
		out[i] = c.message()
	}
	if len(out) == 0 {
		return out, nil
	}
	return out, out[0]
}

// rankChoices is every free future slot task can take, best first. Only rooms with a
// judge seen in the last 15 minutes are offered: a slot in an empty room is a
// presentation nobody sees. current is the appointment being moved, nil for a
// presentation with none.
func (b *board) rankChoices(task schedule.TaskRef, current *appointment, now time.Time) []choice {
	timing := savedTiming(*b.schedule)
	// Saved appointments sit on the grid: save and every move put them there.
	slotOf := func(startsAt time.Time) int {
		slot, _ := timing.SlotAt(startsAt)
		return slot
	}
	req := schedule.MoveRequest{
		Grid: timing.Grid(), Rooms: b.inv.moveRooms, SponsorChallengeIDs: b.inv.sponsors, Task: task, FromSlot: timing.FirstSlotFrom(now),
	}
	for _, a := range b.appointments {
		if current == nil || a.ID != current.ID {
			req.Booked = append(req.Booked, schedule.Placement{EntryID: a.EntryID, ChallengeID: a.ChallengeID, RoomID: a.RoomID, Slot: slotOf(a.StartsAt)})
		}
	}
	if current != nil {
		req.Current = &schedule.Seat{RoomID: current.RoomID, Slot: slotOf(current.StartsAt)}
	}
	for _, r := range b.inv.plan.Rooms {
		if r.ChallengeID == task.ChallengeID && b.staffed[r.ID] {
			req.OpenRoomIDs = append(req.OpenRoomIDs, r.ID)
		}
	}

	var ranked []choice
	for _, c := range schedule.MoveChoices(req) {
		name, building := b.inv.names.room(c.RoomID)
		ranked = append(ranked, choice{roomID: c.RoomID, roomName: name, buildingName: building, AppointmentTimes: timing.AppointmentTimes(c.Slot), reducedBreaks: c.ReducedBreaks})
	}
	return ranked
}

// pickChoice is the choice the organiser named, which must still be open.
func pickChoice(ranked []choice, roomID string, startsAt time.Time, acknowledge bool, timing schedule.Timing) (choice, error) {
	for _, c := range ranked {
		if c.roomID != roomID || !c.StartsAt.Equal(startsAt) {
			continue
		}
		if c.reducedBreaks > 0 && !acknowledge {
			return c, rpc.PreconditionFailed("That time leaves the team less than " + strconv.Itoa(int(timing.CrossBuildingBreakMinutes)) + " minutes to change buildings. Confirm the shorter break to book it.")
		}
		return c, nil
	}
	return choice{}, rpc.Conflict("That time at that room or table is no longer open for this project. Reload the choices and pick another.")
}

func assertMovable(status string) error {
	switch status {
	case judging.StatusPending:
		return rpc.PreconditionFailed("This presentation is happening now, so it stays where it is. Move it once its slot has passed if nobody judged it.")
	case judging.StatusComplete, judging.StatusIncomplete:
		return rpc.PreconditionFailed("Judges have already evaluated this presentation, so it stays where it is.")
	}
	return nil
}

// MoveChoices is where an appointment could go instead: every future free slot in a
// staffed room of its challenge that keeps the team's breaks, those that shorten a
// walk between buildings last. The first is the suggestion.
func (s *Service) MoveChoices(ctx context.Context, req *connect.Request[queryv1.JudgingScheduleServiceMoveChoicesRequest]) (*connect.Response[queryv1.JudgingScheduleServiceMoveChoicesResponse], error) {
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
	if err := assertMovable(a.Status); err != nil {
		return nil, err
	}

	ranked, smart := choices(b.rankChoices(schedule.TaskRef{EntryID: a.EntryID, ChallengeID: a.ChallengeID}, a, now))
	roomName, building := b.inv.names.room(a.RoomID)
	return connect.NewResponse(&queryv1.JudgingScheduleServiceMoveChoicesResponse{
		Appointment: &queryv1.JudgingScheduleServiceMovingAppointment{
			Id: a.ID, EntryId: a.EntryID, EntryTitle: a.EntryTitle, ChallengeId: a.ChallengeID, ChallengeLabel: b.inv.names.label(a.ChallengeID),
			RoomId: a.RoomID, RoomName: roomName, BuildingName: building, StartsAt: rpc.TS(a.StartsAt), EndsAt: rpc.TS(a.EndsAt), Revision: a.Revision, Status: a.Status,
		},
		Choices: ranked, SmartChoice: smart,
	}), nil
}

// Move moves an appointment to one of its choices. The revision is the one the
// organiser saw: if someone else moved it since, nothing changes.
func (s *Service) Move(ctx context.Context, req *connect.Request[queryv1.JudgingScheduleServiceMoveRequest]) (*connect.Response[queryv1.JudgingScheduleServiceMoveResponse], error) {
	m := req.Msg
	stale := func() error {
		return rpc.Conflict("Someone else moved this appointment since you opened it. Reload the board to see where it is now, then choose again.")
	}
	var out *queryv1.JudgingScheduleServiceMoveResponse
	var cleared *string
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
		if a.Revision != m.Revision {
			return stale()
		}
		if err := assertMovable(a.Status); err != nil {
			return err
		}
		picked, err := pickChoice(b.rankChoices(schedule.TaskRef{EntryID: a.EntryID, ChallengeID: a.ChallengeID}, a, now), m.RoomId, jstime.Millis(m.StartsAt.AsTime()), m.AcknowledgeReducedBreaks, savedTiming(*b.schedule))
		if err != nil {
			return err
		}

		// Its judge stays only if they may grade in the new room and are free at the
		// new time; otherwise the organiser assigns judges again.
		if a.AssignedJudgeID != nil {
			j, err := loadJudging(ctx, tx, b, now)
			if err != nil {
				return err
			}
			if clearsJudge(j, a, picked) {
				cleared = a.AssignedJudgeID
			}
		}
		revision, err := dbq.New(tx).ScheduleAppointmentMove(ctx, dbq.ScheduleAppointmentMoveParams{
			ID: a.ID, Revision: m.Revision, RoomID: picked.roomID, StartsAt: picked.StartsAt, DeadlineAt: picked.DeadlineAt, EndsAt: picked.EndsAt, ClearJudge: cleared != nil,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return stale()
		}
		if err != nil {
			return err
		}
		out = &queryv1.JudgingScheduleServiceMoveResponse{
			AppointmentId: a.ID, Revision: revision, FromRoomId: a.RoomID, FromStartsAt: rpc.TS(a.StartsAt), ToRoomId: picked.roomID, ToStartsAt: rpc.TS(picked.StartsAt),
			ReducedBreaks: rpc.N32(picked.reducedBreaks), ClearedJudgeId: cleared,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Entry{
		UserID: rpc.CallerFrom(ctx).ID, Action: "judging.schedule.move", ResourceID: out.AppointmentId,
		Metadata: map[string]any{
			"hackathonId": m.HackathonId, "appointmentId": out.AppointmentId, "revision": out.Revision, "fromRoomId": out.FromRoomId,
			"fromStartsAt": iso(out.FromStartsAt.AsTime()), "toRoomId": out.ToRoomId, "toStartsAt": iso(out.ToStartsAt.AsTime()),
			"reducedBreaks": out.ReducedBreaks, "clearedJudgeId": ptrValue(cleared),
		},
	})
	return connect.NewResponse(out), nil
}

// clearsJudge says the appointment's judge cannot keep it at its new place and time:
// they are gone, may not grade in the new room, or would be in two places at once.
func clearsJudge(j *judgingState, a *appointment, to choice) bool {
	i := slices.IndexFunc(j.roster.Judges, func(judge schedule.JudgeInput) bool { return judge.ID == *a.AssignedJudgeID })
	if i < 0 {
		return true
	}
	judge := j.roster.Judges[i]
	slot, ok := j.timing.SlotAt(to.StartsAt)
	if !ok || !judge.MayGrade(a.EntryID, a.ChallengeID, to.roomID) {
		return true
	}
	return slices.ContainsFunc(j.saved, func(other schedule.SavedAppointment) bool {
		return other.ID != a.ID && !other.Removed && other.AssignedJudgeID != nil && *other.AssignedJudgeID == judge.ID && other.Slot == slot
	})
}

// Stranded says the project's presentation for the challenge is past its deadline
// and no free slot is left to move it to, so no judge could grade it again. A room
// nobody sits in now counts: a judge can still walk to it.
func Stranded(ctx context.Context, db dbq.DBTX, hackathonID, entryID, challengeID string, now time.Time) (bool, error) {
	b, err := loadBoard(ctx, db, hackathonID, now, false)
	if err != nil {
		return false, err
	}
	for _, a := range b.appointments {
		if a.EntryID != entryID || a.ChallengeID != challengeID {
			continue
		}
		if now.Before(a.DeadlineAt) {
			return false, nil
		}
		b.staffed = map[string]bool{}
		for _, r := range b.inv.plan.Rooms {
			b.staffed[r.ID] = true
		}
		return len(b.rankChoices(schedule.TaskRef{EntryID: entryID, ChallengeID: challengeID}, &a, now)) == 0, nil
	}
	return false, nil
}

// assertAssignable is the saved schedule, once task is known to need an appointment
// in it.
func (b *board) assertAssignable(task schedule.TaskRef) error {
	if b.schedule == nil {
		return noSchedule()
	}
	key := schedule.TaskKey(task.EntryID, task.ChallengeID)
	if !b.planned()[key] {
		return rpc.NotFound("That project is not entered in a scheduled challenge, so it has nothing to book.")
	}
	for _, a := range b.appointments {
		if schedule.TaskKey(a.EntryID, a.ChallengeID) == key {
			return rpc.Conflict("That presentation already has an appointment. Move it instead.")
		}
	}
	return nil
}

// AssignChoices is where a presentation with no appointment yet could go, best first.
func (s *Service) AssignChoices(ctx context.Context, req *connect.Request[queryv1.JudgingScheduleServiceAssignChoicesRequest]) (*connect.Response[queryv1.JudgingScheduleServiceAssignChoicesResponse], error) {
	m := req.Msg
	now := s.now()
	b, err := loadBoard(ctx, s.db, m.HackathonId, now, false)
	if err != nil {
		return nil, err
	}
	want := schedule.TaskRef{EntryID: m.EntryId, ChallengeID: m.ChallengeId}
	if err := b.assertAssignable(want); err != nil {
		return nil, err
	}
	ranked, smart := choices(b.rankChoices(want, nil, now))
	return connect.NewResponse(&queryv1.JudgingScheduleServiceAssignChoicesResponse{
		Task: task(b.inv.names, m.EntryId, m.ChallengeId), Choices: ranked, SmartChoice: smart,
	}), nil
}

// Assign books a presentation that has no appointment into one of its choices.
func (s *Service) Assign(ctx context.Context, req *connect.Request[queryv1.JudgingScheduleServiceAssignRequest]) (*connect.Response[queryv1.JudgingScheduleServiceAssignResponse], error) {
	m := req.Msg
	var out *queryv1.JudgingScheduleServiceAssignResponse
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		now := s.now()
		b, err := loadBoard(ctx, tx, m.HackathonId, now, true)
		if err != nil {
			return err
		}
		want := schedule.TaskRef{EntryID: m.EntryId, ChallengeID: m.ChallengeId}
		if err := b.assertAssignable(want); err != nil {
			return err
		}
		picked, err := pickChoice(b.rankChoices(want, nil, now), m.RoomId, jstime.Millis(m.StartsAt.AsTime()), m.AcknowledgeReducedBreaks, savedTiming(*b.schedule))
		if err != nil {
			return err
		}
		id, err := dbq.New(tx).ScheduleAppointmentInsert(ctx, dbq.ScheduleAppointmentInsertParams{
			ScheduleID: b.schedule.ID, HackathonID: m.HackathonId, EntryID: m.EntryId, ChallengeID: m.ChallengeId,
			RoomID: picked.roomID, StartsAt: picked.StartsAt, DeadlineAt: picked.DeadlineAt, EndsAt: picked.EndsAt,
		})
		if err != nil {
			return err
		}
		out = &queryv1.JudgingScheduleServiceAssignResponse{
			AppointmentId: id, EntryId: m.EntryId, ChallengeId: m.ChallengeId, RoomId: picked.roomID, StartsAt: rpc.TS(picked.StartsAt), ReducedBreaks: rpc.N32(picked.reducedBreaks),
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Entry{
		UserID: rpc.CallerFrom(ctx).ID, Action: "judging.schedule.assign", ResourceID: out.AppointmentId,
		Metadata: map[string]any{
			"hackathonId": m.HackathonId, "appointmentId": out.AppointmentId, "entryId": out.EntryId, "challengeId": out.ChallengeId,
			"roomId": out.RoomId, "startsAt": iso(out.StartsAt.AsTime()), "reducedBreaks": out.ReducedBreaks,
		},
	})
	return connect.NewResponse(out), nil
}
