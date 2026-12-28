package grade

import (
	"context"
	"errors"
	"slices"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	"github.com/DataScience-GT/query/apps/api/internal/judging"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
)

// The projects a judge is offered at a challenge, read from the database. The desk's
// next-project pick and the check on a judge's first claim of a project both go
// through LoadQueue, so they never disagree about what is on offer.

// Queue is what a judge is offered at a challenge.
type Queue struct {
	// Timed says it is a scheduled challenge under a saved schedule: the schedule
	// decides who sees what.
	Timed bool
	// NeedsRoom says it is timed, and the judge is not seated in a room that serves
	// the challenge.
	NeedsRoom bool
	// Candidates are the challenge's projects and where each stands for the judge. A
	// project the judge has only opened counts as open (see LoadQueue). For a timed
	// challenge, only the presentations running now in the judge's room that the judge
	// may start: not one still reserved for another judge (judging.ReservedUntil).
	// Those assigned to the judge say so.
	Candidates []Candidate
}

// QueueInput says whose queue to load. Challenge is the root being graded. FilterID
// narrows the projects to one prize inside it, as the desk's challenge filter does;
// "" for none.
type QueueInput struct {
	HackathonID, JudgeID string
	Challenge            dbq.JudgingChallenge
	Seat                 *Seat
	FilterID             string
	// Accounts are the judge's portal accounts (see Accounts): their own team's
	// projects are left out, since claiming one is refused.
	Accounts             []string
}

// LoadQueue reads the projects a judge is offered at a challenge.
func LoadQueue(ctx context.Context, db dbq.DBTX, in QueueInput, now time.Time) (Queue, error) {
	q := dbq.New(db)
	challenge, seat := in.Challenge, in.Seat

	schedule, err := q.GradeSchedule(ctx, in.HackathonID)
	hasSchedule := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return Queue{}, err
	}
	// A scheduled challenge is judged where it presents.
	timed := hasSchedule && challenge.Mode == judging.ModeScheduled
	if timed && (seat == nil || seat.ChallengeID != challenge.ID) {
		return Queue{Timed: true, NeedsRoom: true}, nil
	}

	prizeID := challenge.ID
	if in.FilterID != "" {
		prizeID = in.FilterID
	}
	entryIDs, err := q.GradeQueueEntries(ctx, dbq.GradeQueueEntriesParams{ChallengeID: prizeID, HackathonID: in.HackathonID})
	if err != nil || len(entryIDs) == 0 {
		return Queue{Timed: timed}, err
	}
	if len(in.Accounts) > 0 {
		own, err := q.GradeOwnTeamEntries(ctx, dbq.GradeOwnTeamEntriesParams{EntryIds: entryIDs, UserIds: in.Accounts})
		if err != nil {
			return Queue{}, err
		}
		entryIDs = slices.DeleteFunc(entryIDs, func(id string) bool { return slices.Contains(own, id) })
	}

	evaluations, err := q.GradeQueueEvaluations(ctx, dbq.GradeQueueEvaluationsParams{ChallengeID: challenge.ID, EntryIds: entryIDs})
	if err != nil {
		return Queue{}, err
	}
	drafts, err := q.GradeQueueDrafts(ctx, dbq.GradeQueueDraftsParams{ChallengeID: challenge.ID, EntryIds: entryIDs})
	if err != nil {
		return Queue{}, err
	}

	graded := map[string]bool{}
	held := make([]EntryEvaluation, len(evaluations))
	for i, evaluation := range evaluations {
		held[i] = EntryEvaluation{evaluation.EntryID, evaluation.JudgeID}
		if evaluation.JudgeID == in.JudgeID {
			graded[evaluation.EntryID] = true
		}
	}
	// A project the judge has only opened (the desk's startGrading draft, never saved
	// to) stays on offer to them. Otherwise opening projects and backing out of them,
	// or skipping them, would walk the judge down their queue.
	opened := map[string]bool{}
	heldDrafts := make([]EntryDraft, len(drafts))
	for i, draft := range drafts {
		heldDrafts[i] = EntryDraft{draft.EntryID, Draft{draft.JudgeID, draft.UpdatedAt, draft.DeadlineAt}}
		if draft.JudgeID == in.JudgeID && draft.Revision == 0 && !graded[draft.EntryID] {
			opened[draft.EntryID] = true
		}
	}

	states := States(in.JudgeID, entryIDs, held, heldDrafts, now, nil)
	candidates := make([]Candidate, len(entryIDs))
	for i, entryID := range entryIDs {
		state := states[entryID]
		if state == StateMine && opened[entryID] {
			state = StateOpen
		}
		candidates[i] = Candidate{EntryID: entryID, Grading: state}
	}

	if timed && seat != nil {
		slots, err := q.GradeQueueAppointments(ctx, dbq.GradeQueueAppointmentsParams{
			ScheduleID: schedule.ID, ChallengeID: challenge.ID, RoomID: seat.RoomID, EntryIds: entryIDs,
		})
		if err != nil {
			return Queue{}, err
		}
		running, assigned := map[string]bool{}, map[string]bool{}
		for _, slot := range slots {
			canEdit := judging.CheckTiming(judging.TimingInput{
				JudgeID: in.JudgeID, HasSchedule: true, Mode: challenge.Mode, ChallengeID: challenge.ID,
				Appointment: &judging.TimingAppointment{
					ID: slot.ID, StartsAt: slot.StartsAt, DeadlineAt: slot.DeadlineAt, AssignedJudgeID: slot.AssignedJudgeID,
					Slot: &judging.SlotMinutes{SetupMinutes: schedule.SetupMinutes, JudgingMinutes: schedule.JudgingMinutes},
				},
				PresenceChallengeID: &seat.ChallengeID,
			}, now).CanEdit
			running[slot.EntryID] = running[slot.EntryID] || canEdit
			if slot.AssignedJudgeID != nil && *slot.AssignedJudgeID == in.JudgeID {
				assigned[slot.EntryID] = true
			}
		}
		candidates = slices.DeleteFunc(candidates, func(c Candidate) bool { return !running[c.EntryID] })
		for i := range candidates {
			candidates[i].Assigned = assigned[candidates[i].EntryID]
		}
	}

	return Queue{Timed: timed, Candidates: candidates}, nil
}

// QueueRefusal is what a judge who picks a project their queue does not offer is told.
const QueueRefusal = "Grade the projects your queue offers so every judge sees a random mix. Use Grade next project."

// OfferInput is a judge's first claim of a project.
type OfferInput struct {
	HackathonID, JudgeID, EntryID string
	Challenge                     dbq.JudgingChallenge
	Challenges                    []dbq.JudgingChallenge
	// Accounts are as in QueueInput, and Skip as in NextToGrade, so the check sees
	// the window the pick did.
	Accounts, Skip                []string
}

// AssertQueueOffers is, for a judge's first claim of a project (they hold no draft of
// it and have not graded it), the check that at an untimed challenge it is one of the
// projects their queue offers (see QueueWindowSize). A judge who narrowed the list to
// one prize is offered that prize's own window, so the project counts if it sits in the
// window of any prize it is entered in. Run it after ClaimGrading, in the same
// transaction.
func AssertQueueOffers(ctx context.Context, tx dbq.DBTX, in OfferInput, now time.Time) error {
	offers := func(queue Queue) bool {
		return slices.Contains(Offered(in.JudgeID, in.Challenge.ID, queue.Candidates, in.Skip, QueueWindowSize), in.EntryID)
	}
	// A timed challenge stops at the schedule check, so the seat is never read.
	load := func(filterID string) (Queue, error) {
		return LoadQueue(ctx, tx, QueueInput{HackathonID: in.HackathonID, JudgeID: in.JudgeID, Challenge: in.Challenge, FilterID: filterID, Accounts: in.Accounts}, now)
	}

	whole, err := load("")
	if err != nil || whole.Timed || offers(whole) {
		return err
	}

	var below []string
	for _, c := range judging.DescendantsOf(in.Challenges, in.Challenge.ID) {
		below = append(below, c.ID)
	}
	if len(below) > 0 {
		entered, err := dbq.New(tx).GradeEntryPrizes(ctx, dbq.GradeEntryPrizesParams{EntryID: in.EntryID, ChallengeIds: below})
		if err != nil {
			return err
		}
		for _, prizeID := range entered {
			prize, err := load(prizeID)
			if err != nil || offers(prize) {
				return err
			}
		}
	}

	return rpc.Refuse(connect.CodeFailedPrecondition, QueueRefusal)
}
