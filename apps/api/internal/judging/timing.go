package judging

import (
	"fmt"
	"strconv"
	"time"
)

// When a judge may write an evaluation, and against what clock. Pure: the desk
// loads the rows, this decides.
//
// Nothing is timed until organisers save a schedule, and a challenge whose root is
// unscheduled or remote is never timed: open the project and judge it. A
// scheduled challenge is judged at its presentation. The judge has to be sitting
// in a room that serves the challenge, and the presentation has to have started.
// Until the slot's deadline (setup plus judging minutes in) the answers run
// against that deadline, and a draft still open when it passes is submitted for
// the judge. The deadline is a hard end: after it the judge can neither submit a
// first evaluation nor edit one they already submitted. Writes get DeadlineGrace
// past it, so an answer sent in the last seconds is not refused for the time it
// spent on the network.
//
// Where nothing is timed, a submitted evaluation stays editable while judging is
// open.
//
// A presentation can have one judge assigned to it. From its start until its
// takeover time only that judge may start grading it. That is TakeoverAfter after
// the start, or sooner in a short slot: setup plus half the judging time, so the
// takeover always opens well before the deadline. After that any judge who may
// grade it there can, as long as the assigned judge has not started (their draft
// holds the project). The assignment is never rewritten to hand the project over.

// DeadlineGrace is how long after a deadline a write sent before it still lands.
const DeadlineGrace = 15 * time.Second

// TakeoverAfter is the longest after a presentation starts that only its assigned
// judge may grade it. The assigned judge may be walking over from another room, so
// the first minutes are theirs. After that a project is better graded by someone in
// the room than not at all.
const TakeoverAfter = 5 * time.Minute

// SlotMinutes is the schedule's minutes for a presentation, which set how soon a
// takeover opens.
type SlotMinutes struct{ SetupMinutes, JudgingMinutes int32 }

// TimingAppointment is the project's presentation for the challenge in the saved
// schedule.
type TimingAppointment struct {
	ID                   string
	StartsAt, DeadlineAt time.Time
	// AssignedJudgeID is the judge the presentation is assigned to; nil for none.
	AssignedJudgeID *string
	// Slot is the saved schedule's minutes; nil, the takeover waits TakeoverAfter.
	Slot *SlotMinutes
}

// TimingEvaluation is a submitted evaluation: the appointment it was written
// against, nil for an untimed one.
type TimingEvaluation struct{ AppointmentID *string }

// TimingInput is what CheckTiming decides from.
type TimingInput struct {
	// JudgeID is the judge asking.
	JudgeID string
	// HasSchedule says the edition has a saved schedule.
	HasSchedule bool
	// Mode is the challenge's effective mode (its root's).
	Mode string
	// ChallengeID is the (root) challenge the evaluation is for.
	ChallengeID string
	// Evaluation is this judge's submitted evaluation of the project for the
	// challenge; nil when there is none.
	Evaluation  *TimingEvaluation
	Appointment *TimingAppointment
	// PresenceChallengeID is the challenge served by the room the judge is sitting
	// in, if any.
	PresenceChallengeID *string
	// Grace is DeadlineGrace for a write; reads leave it at 0.
	Grace time.Duration
}

// EvaluationTiming is the answer. CanEdit true carries DeadlineAt and
// AppointmentID; CanEdit false carries Reason, OpensAt and Ended.
type EvaluationTiming struct {
	CanEdit bool
	// DeadlineAt is set while a presentation has not ended: the draft is submitted
	// then. A write in the grace window gets a deadline that has just passed.
	DeadlineAt    *time.Time
	AppointmentID *string
	Reason        string
	// OpensAt is when the judge can start, if waiting is all it takes.
	OpensAt *time.Time
	// Ended says it is shut because the presentation's deadline has passed.
	Ended bool
}

const ended = "Judging for this presentation ended at its deadline, so scores for it are final."

// TakeoverAt is when a presentation assigned to someone else opens to everyone
// else.
func TakeoverAt(startsAt time.Time, slot *SlotMinutes) time.Time {
	after := TakeoverAfter
	if slot != nil {
		// (setup + judging / 2) minutes, in whole milliseconds.
		short := time.Duration(2*int64(slot.SetupMinutes)+int64(slot.JudgingMinutes)) * 30 * time.Second
		after = min(after, short)
	}
	return startsAt.Add(after)
}

// ReservedUntil is when a presentation opens to judgeID, if it is held back for
// another judge until then. It is nil when nobody is assigned, the judge is the
// one assigned, or the takeover time has passed. Whether the assigned judge has
// started is not decided here: a draft of theirs holds the project.
func ReservedUntil(appointment *TimingAppointment, judgeID string, now time.Time) *time.Time {
	if appointment == nil || appointment.AssignedJudgeID == nil || *appointment.AssignedJudgeID == "" || *appointment.AssignedJudgeID == judgeID {
		return nil
	}
	opens := TakeoverAt(appointment.StartsAt, appointment.Slot)
	if now.Before(opens) {
		return &opens
	}
	return nil
}

// CheckTiming decides whether the judge may write now, and against what deadline.
// It ports evaluationTiming.
func CheckTiming(in TimingInput, now time.Time) EvaluationTiming {
	timed := in.HasSchedule && in.Mode == ModeScheduled
	var deadline *time.Time
	if timed && in.Appointment != nil {
		d := in.Appointment.DeadlineAt
		deadline = &d
	}
	over := deadline != nil && !now.Before(deadline.Add(in.Grace))

	if in.Evaluation != nil {
		if over {
			return EvaluationTiming{Reason: ended, Ended: true}
		}
		// Counts down the time left to edit; nothing is submitted for the judge.
		return EvaluationTiming{CanEdit: true, DeadlineAt: deadline, AppointmentID: in.Evaluation.AppointmentID}
	}

	if !timed {
		return EvaluationTiming{CanEdit: true}
	}

	if in.Appointment == nil {
		return EvaluationTiming{Reason: "This project has no presentation slot for this challenge yet. Ask an organizer to place it on the schedule."}
	}

	if over {
		return EvaluationTiming{Reason: ended, Ended: true}
	}

	// Before the room: nothing the judge does now helps until the takeover time.
	if opensAt := ReservedUntil(in.Appointment, in.JudgeID, now); opensAt != nil {
		minutes := float64(opensAt.Sub(in.Appointment.StartsAt)) / float64(time.Minute)
		// Never names the judge.
		return EvaluationTiming{
			Reason: fmt.Sprintf("Another judge is assigned to this presentation. If they have not started %s minutes in, you can take it.",
				strconv.FormatFloat(minutes, 'f', -1, 64)),
			OpensAt: opensAt,
		}
	}

	if in.PresenceChallengeID == nil || *in.PresenceChallengeID != in.ChallengeID {
		return EvaluationTiming{Reason: "Join the room or table that judges this challenge to evaluate this project."}
	}

	if now.Before(in.Appointment.StartsAt) {
		startsAt := in.Appointment.StartsAt
		return EvaluationTiming{
			Reason:  "This project has not presented yet. You can judge it once its presentation starts.",
			OpensAt: &startsAt,
		}
	}

	// Not ended, so the deadline is still ahead or inside the write grace. A draft
	// first saved in the grace window must still carry it, or nothing submits it
	// for the judge.
	deadlineAt := in.Appointment.DeadlineAt
	appointmentID := in.Appointment.ID
	return EvaluationTiming{CanEdit: true, DeadlineAt: &deadlineAt, AppointmentID: &appointmentID}
}
