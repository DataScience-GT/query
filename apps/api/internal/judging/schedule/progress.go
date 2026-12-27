package schedule

import (
	"slices"
	"time"

	"github.com/DataScience-GT/query/apps/api/internal/judging"
)

// How far the judge assigned to a presentation has got, for the organiser's live
// board. Pure: the router loads the rows, this decides. Organisers see judge names on
// the board already, but this says only whether the assigned judge or someone else is
// on the presentation, not who.
//
// From the presentation's start its assigned judge has until its takeover time
// (judging.TakeoverAt) to begin. After that any judge who may grade it can take it
// over, which the judge desk allows; the assignment itself is never rewritten. An
// evaluation or a draft is the sign a judge has begun.
//
// Once the deadline and the grace a last write gets have passed, a draft still
// carrying its deadline is about to be submitted for its judge. One that lost it
// never will be: it was empty, or could not be submitted, so it no longer counts as
// a start.

// Where a started presentation's grading stands against its assigned judge.
const (
	// ProgressGrading: their draft is open.
	ProgressGrading = "grading"
	// ProgressGraded: they submitted.
	ProgressGraded = "graded"
	// ProgressTakenOver: another judge has a draft or an evaluation.
	ProgressTakenOver = "taken_over"
	// ProgressNotStarted: nobody has begun and the takeover time has passed.
	ProgressNotStarted = "not_started"
)

// Draft is a judge's open draft of a presentation.
type Draft struct {
	JudgeID   string
	UpdatedAt time.Time
	// DeadlineAt is when it is submitted for the judge; nil once it lost it.
	DeadlineAt *time.Time
}

type ProgressInput struct {
	StartsAt time.Time
	// DeadlineAt is the presentation's deadline: judging for it ends here.
	DeadlineAt      time.Time
	AssignedJudgeID *string
	// Slot is the schedule's minutes, which set the takeover time.
	Slot *judging.SlotMinutes
	// EvaluatedBy are the judges who submitted an evaluation of the presentation.
	EvaluatedBy []string
	// Drafts are the judges with a draft of it open.
	Drafts []Draft
}

// JudgeProgress is "" when there is nothing to say yet: no assigned judge, a
// presentation that has not started, or one nobody has begun within the takeover
// window.
func JudgeProgress(in ProgressInput, now time.Time) string {
	if in.AssignedJudgeID == nil || *in.AssignedJudgeID == "" || now.Before(in.StartsAt) {
		return ""
	}
	assigned := *in.AssignedJudgeID

	if len(in.EvaluatedBy) > 0 {
		if slices.Contains(in.EvaluatedBy, assigned) {
			return ProgressGraded
		}
		return ProgressTakenOver
	}
	ended := !now.Before(in.DeadlineAt.Add(judging.DeadlineGrace))
	// Drafts a judge left behind when another took over stay in the table, so the one
	// saved last is the judge who has it.
	var holder *Draft
	for i := range in.Drafts {
		draft := &in.Drafts[i]
		if ended && draft.DeadlineAt == nil {
			continue
		}
		if holder == nil || draft.UpdatedAt.After(holder.UpdatedAt) {
			holder = draft
		}
	}
	if holder != nil {
		if holder.JudgeID == assigned {
			return ProgressGrading
		}
		return ProgressTakenOver
	}

	if !now.Before(judging.TakeoverAt(in.StartsAt, in.Slot)) {
		return ProgressNotStarted
	}
	return ""
}

// ProgressAppointment is an appointment with its assigned judge.
type ProgressAppointment struct {
	Booked
	AssignedJudgeID *string
}

// ProgressDraft is a draft of a project for a challenge.
type ProgressDraft struct {
	EntryID, ChallengeID string
	AppointmentID        *string
	Draft
}

// JudgeProgressByID is the progress of every appointment that has something to say,
// by id. One pass over the edition's evaluations and drafts, matched to appointments
// the way the board matches them.
func JudgeProgressByID(appointments []ProgressAppointment, evaluations []BoardEvaluation, drafts []ProgressDraft, rootIDOf func(string) string, now time.Time, slot *judging.SlotMinutes) map[string]string {
	evaluationsOf := map[string][]BoardEvaluation{}
	for _, e := range evaluations {
		evaluationsOf[e.EntryID] = append(evaluationsOf[e.EntryID], e)
	}
	draftsOf := map[string][]ProgressDraft{}
	for _, d := range drafts {
		draftsOf[d.EntryID] = append(draftsOf[d.EntryID], d)
	}

	result := map[string]string{}
	for _, a := range appointments {
		in := ProgressInput{StartsAt: a.StartsAt, DeadlineAt: a.DeadlineAt, AssignedJudgeID: a.AssignedJudgeID, Slot: slot}
		for _, e := range evaluationsOf[a.EntryID] {
			if belongsTo(a.ID, a.ChallengeID, e.ChallengeID, e.AppointmentID, rootIDOf) {
				in.EvaluatedBy = append(in.EvaluatedBy, e.JudgeID)
			}
		}
		for _, d := range draftsOf[a.EntryID] {
			// Left behind when its time ran out: not a start, wherever the slot is now.
			if d.AppointmentID != nil && d.DeadlineAt == nil {
				continue
			}
			if belongsTo(a.ID, a.ChallengeID, d.ChallengeID, d.AppointmentID, rootIDOf) {
				in.Drafts = append(in.Drafts, d.Draft)
			}
		}
		if progress := JudgeProgress(in, now); progress != "" {
			result[a.ID] = progress
		}
	}
	return result
}
