// ports: packages/api/src/services/judging/schedule/board.test.ts
package schedule

import (
	"testing"
	"time"

	"github.com/DataScience-GT/query/apps/api/internal/judging"
)

func clock(hhmm string) time.Time { return at("2027-02-08T" + hhmm + ":00Z") }

var boardAppointment = Booked{ID: "apt", EntryID: "a", ChallengeID: "mlh", StartsAt: clock("15:00"), DeadlineAt: clock("15:08")}

func presence(over func(*BoardPresence)) BoardPresence {
	p := BoardPresence{JudgeID: "j1", RoomID: "r1", JoinedAt: clock("14:00"), LastSeenAt: clock("15:05")}
	over(&p)
	return p
}

func boardEvaluation(over func(*BoardEvaluation)) BoardEvaluation {
	e := BoardEvaluation{Evaluation: judging.Evaluation{JudgeID: "j1", ChallengeID: "mlh", RatingsComplete: true}, EntryID: "a"}
	over(&e)
	return e
}

func rootsOf(id string) string {
	return map[string]string{"mlh": "mlh", "mlh-ai": "mlh", "general": "general"}[id]
}

func TestStaffedRoomIDs(t *testing.T) {
	t.Parallel()
	// counts judges still in a room and heard from in the last 15 minutes
	now := clock("15:20")
	rooms := StaffedRoomIDs([]BoardPresence{
		presence(func(p *BoardPresence) { p.RoomID, p.LastSeenAt = "r1", clock("15:05") }),
		presence(func(p *BoardPresence) { p.RoomID, p.LastSeenAt = "r2", clock("15:04") }),
		presence(func(p *BoardPresence) { p.RoomID, p.LastSeenAt, p.LeftAt = "r3", clock("15:19"), ptr(clock("15:19")) }),
	}, now)
	if len(rooms) != 1 || !rooms["r1"] {
		t.Errorf("got %v", rooms)
	}
}

func TestWithStatus(t *testing.T) {
	t.Parallel()
	standing := func(evaluations []BoardEvaluation, now time.Time) Standing {
		return WithStatus([]Booked{boardAppointment}, evaluations, rootsOf, now)[0]
	}

	t.Run("follows the clock with no evaluations, and allows moving future and missed ones", func(t *testing.T) {
		if got, want := standing(nil, clock("14:59")), (Standing{Status: "future", CanMove: true}); got != want {
			t.Errorf("before: %+v", got)
		}
		if got := standing(nil, clock("15:05")); got.Status != "pending" || got.CanMove {
			t.Errorf("during: %+v", got)
		}
		if got := standing(nil, clock("15:30")); got.Status != "missed" || !got.CanMove {
			t.Errorf("after: %+v", got)
		}
	})

	t.Run("matches evaluations by appointment, or by project and challenge root", func(t *testing.T) {
		evaluations := []BoardEvaluation{
			boardEvaluation(func(e *BoardEvaluation) { e.JudgeID, e.ChallengeID = "j1", "mlh-ai" }),
			boardEvaluation(func(e *BoardEvaluation) { e.JudgeID, e.AppointmentID, e.ChallengeID = "j2", ptr("apt"), "mlh" }),
			boardEvaluation(func(e *BoardEvaluation) { e.JudgeID, e.AppointmentID = "j3", ptr("other") }),
			boardEvaluation(func(e *BoardEvaluation) { e.JudgeID, e.ChallengeID = "j4", "general" }),
			boardEvaluation(func(e *BoardEvaluation) { e.JudgeID, e.EntryID = "j5", "b" }),
		}
		if got, want := standing(evaluations, clock("15:30")), (Standing{Status: "complete", EvaluationCount: 2}); got != want {
			t.Errorf("got %+v", got)
		}
	})

	t.Run("is complete once the project is graded, whoever else sat in the room", func(t *testing.T) {
		// Graded once per challenge: a second judge in the room cannot add an evaluation,
		// so their presence must not hold the slot open.
		if got := standing([]BoardEvaluation{boardEvaluation(func(*BoardEvaluation) {})}, clock("15:30")); got.Status != "complete" {
			t.Errorf("got %+v", got)
		}
		short := boardEvaluation(func(e *BoardEvaluation) { e.RatingsComplete = false })
		if got := standing([]BoardEvaluation{short}, clock("15:30")); got.Status != "incomplete" {
			t.Errorf("got %+v", got)
		}
	})
}
