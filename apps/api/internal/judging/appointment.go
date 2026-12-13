package judging

import "time"

// Where one scheduled presentation stands, for the organiser board and the hacker
// itinerary alike. Evaluations decide it once any exist; until then the clock does.
const (
	// StatusComplete: every evaluation holds every rating, the same rule placings
	// count by. A project is graded once per challenge, so another judge sitting in
	// the room cannot add one and does not hold the slot open.
	StatusComplete = "complete"
	// StatusIncomplete: some evaluation exists, but one is short of a rating.
	StatusIncomplete = "incomplete"
	// StatusMissed: grading has closed (the deadline and its grace) and nobody
	// evaluated it. Teardown time after the deadline cannot save it, so it does not
	// read "on now" through it.
	StatusMissed = "missed"
	// StatusPending: the slot has started, nothing submitted yet.
	StatusPending = "pending"
	// StatusFuture: the slot has not started.
	StatusFuture = "future"
)

// Evaluation is a judge's evaluation of a project for a challenge, as the status of
// an appointment and a hacker's itinerary read it.
type Evaluation struct {
	JudgeID, ChallengeID string
	AppointmentID        *string
	// RatingsComplete says it holds every rating, so placings count it.
	RatingsComplete bool
}

// GradingClosesAt is when a judge can no longer submit for the appointment.
func GradingClosesAt(deadlineAt time.Time) time.Time { return deadlineAt.Add(DeadlineGrace) }

// AppointmentStatus is where an appointment stands at now. evaluations are those of
// this appointment's project for its challenge.
func AppointmentStatus(startsAt, deadlineAt time.Time, evaluations []Evaluation, now time.Time) string {
	if len(evaluations) > 0 {
		for _, e := range evaluations {
			if !e.RatingsComplete {
				return StatusIncomplete
			}
		}
		return StatusComplete
	}
	if !now.Before(GradingClosesAt(deadlineAt)) {
		return StatusMissed
	}
	if !now.Before(startsAt) {
		return StatusPending
	}
	return StatusFuture
}
