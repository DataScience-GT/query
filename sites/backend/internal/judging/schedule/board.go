package schedule

import (
	"time"

	"github.com/DataScience-GT/query/sites/backend/internal/judging"
)

// The organiser's view of a saved schedule: where each appointment stands and which
// rooms have someone in them right now.

// staffedWithin is how recently a judge's heartbeat counts a room as staffed.
const staffedWithin = 15 * time.Minute

// BoardEvaluation is an evaluation of a project for a challenge. RatingsComplete
// says it holds every rating, so placings count it.
type BoardEvaluation struct {
	judging.Evaluation
	EntryID string
}

// BoardPresence is a judge sitting in a room.
type BoardPresence struct {
	JudgeID, RoomID      string
	JoinedAt, LastSeenAt time.Time
	LeftAt               *time.Time
}

// Booked is an appointment as the board reads it.
type Booked struct {
	ID, EntryID, ChallengeID string
	StartsAt, DeadlineAt     time.Time
}

// belongsTo says whether an evaluation or draft of the appointment's project belongs
// to the appointment: it names it, or, when it names none, its challenge sits under
// the appointment's. The caller has matched the project. rootIDOf is "" for a
// challenge it does not know.
func belongsTo(appointmentID, appointmentChallengeID string, challengeID string, namedAppointmentID *string, rootIDOf func(string) string) bool {
	if namedAppointmentID != nil && *namedAppointmentID != "" {
		return *namedAppointmentID == appointmentID
	}
	return rootIDOf(challengeID) == appointmentChallengeID
}

// StaffedRoomIDs is the rooms with a judge still in them and heard from in the last
// 15 minutes.
func StaffedRoomIDs(presence []BoardPresence, now time.Time) map[string]bool {
	since := now.Add(-staffedWithin)
	rooms := map[string]bool{}
	for _, p := range presence {
		if p.LeftAt == nil && !p.LastSeenAt.Before(since) {
			rooms[p.RoomID] = true
		}
	}
	return rooms
}

// Standing is where an appointment stands, how many evaluations it has, and whether
// an organiser may move it: only before it starts, or once it has passed with nobody
// judging it.
type Standing struct {
	Status          string
	CanMove         bool
	EvaluationCount int
}

// WithStatus is the standing of each appointment, in the same order. An evaluation
// belongs to an appointment when it names it, or, when it names none, when it is for
// the same project and its challenge sits under the appointment's.
func WithStatus(appointments []Booked, evaluations []BoardEvaluation, rootIDOf func(string) string, now time.Time) []Standing {
	byEntry := map[string][]BoardEvaluation{}
	for _, e := range evaluations {
		byEntry[e.EntryID] = append(byEntry[e.EntryID], e)
	}

	standings := make([]Standing, len(appointments))
	for i, a := range appointments {
		var mine []judging.Evaluation
		for _, e := range byEntry[a.EntryID] {
			if belongsTo(a.ID, a.ChallengeID, e.ChallengeID, e.AppointmentID, rootIDOf) {
				mine = append(mine, e.Evaluation)
			}
		}
		status := judging.AppointmentStatus(a.StartsAt, a.DeadlineAt, mine, now)
		standings[i] = Standing{
			Status:          status,
			CanMove:         status == judging.StatusFuture || status == judging.StatusMissed,
			EvaluationCount: len(mine),
		}
	}
	return standings
}
