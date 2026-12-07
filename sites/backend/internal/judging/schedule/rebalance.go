package schedule

import (
	"slices"
	"time"

	"github.com/DataScience-GT/query/sites/backend/internal/judging"
)

// Re-balancing judges while judging runs: who has gone, and which open appointments
// are freed for the assigner to give again.

const (
	// LeftGrace is long enough to walk to another room and join it.
	LeftGrace = 5 * time.Minute
	// QuietAfter: phones lock between presentations and stop the heartbeat; a judge
	// rests a slot after four in a row.
	QuietAfter = 10 * time.Minute
	// LateWithin: a judge never seen is late once a presentation of theirs is this
	// close.
	LateWithin = 10 * time.Minute
)

// Booking is an appointment of the edition with its status.
type Booking struct {
	AssignedJudgeID *string
	StartsAt        time.Time
	Open            bool
	Status          string
}

// lastActive is when a presence row was last heard from: joined, or its heartbeat.
func lastActive(row BoardPresence) time.Time {
	if row.JoinedAt.After(row.LastSeenAt) {
		return row.JoinedAt
	}
	return row.LastSeenAt
}

// AbsentJudgeIDs is the member judges who are not here: they left their room and did
// not join another within LeftGrace; their heartbeat is older than QuietAfter; a
// presentation of theirs was missed and they were not seen since it began; or judging
// is under way, they never joined, and a presentation of theirs that is still open
// starts within 10 minutes. Guests are pinned to their room and always count as here.
func AbsentJudgeIDs(judges []JudgeInput, presence []BoardPresence, appointments []Booking, now time.Time) map[string]bool {
	rowsOf := map[string][]BoardPresence{}
	for _, row := range presence {
		rowsOf[row.JudgeID] = append(rowsOf[row.JudgeID], row)
	}
	underWay := slices.ContainsFunc(appointments, func(a Booking) bool { return !a.StartsAt.After(now) })

	absent := map[string]bool{}
	for _, judge := range judges {
		if judge.Kind != judging.KindMember {
			continue
		}
		rows := rowsOf[judge.ID]
		var mine []Booking
		for _, a := range appointments {
			if a.AssignedJudgeID != nil && *a.AssignedJudgeID == judge.ID {
				mine = append(mine, a)
			}
		}
		var open []BoardPresence
		for _, row := range rows {
			if row.LeftAt == nil {
				open = append(open, row)
			}
		}
		var lastSeen time.Time
		for _, row := range rows {
			if active := lastActive(row); active.After(lastSeen) {
				lastSeen = active
			}
		}

		switch {
		case len(open) > 0:
			var beat time.Time
			for _, row := range open {
				if row.LastSeenAt.After(beat) {
					beat = row.LastSeenAt
				}
			}
			if now.Sub(beat) > QuietAfter {
				absent[judge.ID] = true
			}
		case len(rows) > 0:
			var leftAt time.Time
			for _, row := range rows {
				if row.LeftAt.After(leftAt) {
					leftAt = *row.LeftAt
				}
			}
			if now.Sub(leftAt) > LeftGrace {
				absent[judge.ID] = true
			}
		case underWay && slices.ContainsFunc(mine, func(a Booking) bool { return a.Open && !a.StartsAt.After(now.Add(LateWithin)) }):
			absent[judge.ID] = true
		}
		if !absent[judge.ID] && slices.ContainsFunc(mine, func(a Booking) bool {
			return a.Status == judging.StatusMissed && (len(rows) == 0 || lastSeen.Before(a.StartsAt))
		}) {
			absent[judge.ID] = true
		}
	}
	return absent
}

// ReceiverIDs is the judges who may be given freed work: guests, who are pinned to
// their room, and members who are actually here, with a room open or seen within
// QuietAfter. A member who never arrived is not absent (see AbsentJudgeIDs) but takes
// nothing new; what they hold stays theirs.
func ReceiverIDs(judges []JudgeInput, presence []BoardPresence, absent map[string]bool, now time.Time) map[string]bool {
	since := now.Add(-QuietAfter)
	receivers := map[string]bool{}
	for _, judge := range judges {
		if absent[judge.ID] {
			continue
		}
		if judge.Kind == judging.KindGuest || slices.ContainsFunc(presence, func(row BoardPresence) bool {
			return row.JudgeID == judge.ID && (row.LeftAt == nil || !lastActive(row).Before(since))
		}) {
			receivers[judge.ID] = true
		}
	}
	return receivers
}

// Rebalance is what to give again, and what stays.
type Rebalance struct {
	// Free is the open appointments with no judge, or whose judge is not here.
	Free []SavedAppointment
	// Keep is every other open appointment, to hand the assigner next to the judges of
	// the ones that are no longer open.
	Keep []JudgeAssignment
}

// RebalancePlan is what to give again to the judges in here.
func RebalancePlan(appointments []SavedAppointment, here map[string]bool) Rebalance {
	var plan Rebalance
	for _, a := range appointments {
		if !a.Open || a.Removed {
			continue
		}
		if a.AssignedJudgeID != nil && here[*a.AssignedJudgeID] {
			plan.Keep = append(plan.Keep, JudgeAssignment{EntryID: a.EntryID, ChallengeID: a.ChallengeID, JudgeID: *a.AssignedJudgeID})
		} else {
			plan.Free = append(plan.Free, a)
		}
	}
	return plan
}
