package schedule

import (
	"fmt"
	"slices"
)

// The schedule's rules and its yardstick, written separately from the solver on
// purpose: every candidate the solver hands back is re-checked here, so a bug in
// its bookkeeping shows up as a refused preview rather than two projects booked
// into one room.

// PlanScore is lower better, compared left to right, all in slots:
//
//	0  when the last sponsor presentation ends
//	1  empty slots inside sponsor rooms' busy spans, summed
//	2  when the last presentation of all ends
//	3  how often a project changes building between presentations
//	4  minus the empty slots between each project's presentations, so more
//	   breathing room wins once everything else ties
type PlanScore [5]int

func CompareScores(a, b PlanScore) int { return lexCompare(a[:], b[:]) }

// lexCompare orders two equally long score vectors left to right: negative when a
// is better (lower), positive when b is, zero on a tie.
func lexCompare(a, b []int) int {
	for i := range a {
		if a[i] != b[i] {
			return a[i] - b[i]
		}
	}
	return 0
}

// ReducedBreak is two back-to-back presentations of one project in different
// buildings with less than the cross-building break between them, allowed only
// when an organiser accepts shorter breaks. Gap is the empty slots actually left
// between the two.
type ReducedBreak struct {
	EntryID, FromRoomID, ToRoomID string
	Gap                           int
}

// Validation is the verdict of ValidateSchedule.
type Validation struct {
	Valid         bool
	Errors        []string
	ReducedBreaks []ReducedBreak
}

// cell is one room at one slot.
type cell struct {
	room string
	slot int
}

type itinerary struct {
	entryID string
	list    []Placement
}

// itineraries are each project's placements, earliest first, in the order the
// projects first appear.
func itineraries(placements []Placement) []itinerary {
	var out []itinerary
	index := map[string]int{}
	for _, p := range placements {
		i, ok := index[p.EntryID]
		if !ok {
			i = len(out)
			index[p.EntryID] = i
			out = append(out, itinerary{entryID: p.EntryID})
		}
		out[i].list = append(out[i].list, p)
	}
	for _, it := range out {
		slices.SortStableFunc(it.list, func(a, b Placement) int { return a.Slot - b.Slot })
	}
	return out
}

// ValidateSchedule checks a complete schedule against the hard rules. With
// relaxed, a change of building needs only the same-building break, and each
// place that uses the allowance is listed in ReducedBreaks.
func ValidateSchedule(in PlanInputs, placements []Placement, relaxed bool) Validation {
	var errors []string
	seenError := map[string]bool{}
	fail := func(format string, args ...any) {
		message := fmt.Sprintf(format, args...)
		if !seenError[message] {
			seenError[message] = true
			errors = append(errors, message)
		}
	}

	rooms := map[string]PlanRoom{}
	for _, room := range in.Rooms {
		rooms[room.ID] = room
	}
	tasks := map[string]bool{}
	var taskKeys []string
	for _, task := range in.Tasks {
		if key := task.key(); !tasks[key] {
			tasks[key] = true
			taskKeys = append(taskKeys, key)
		}
	}
	placed := map[string]bool{}
	cells := map[cell]bool{}
	var known []Placement

	for _, p := range placements {
		key := p.key()
		room, roomKnown := rooms[p.RoomID]
		if !tasks[key] {
			fail("No such presentation: %s.", key)
			continue
		}
		if !roomKnown {
			fail("No such room: %s.", p.RoomID)
			continue
		}
		if placed[key] {
			fail("%s is booked more than once.", key)
		}
		placed[key] = true
		if room.ChallengeID != p.ChallengeID {
			fail("%s is in room %s, which judges another challenge.", key, room.ID)
		}
		if p.Slot < 0 || p.Slot >= in.Slots {
			fail("%s is outside the judging window.", key)
		}
		c := cell{p.RoomID, p.Slot}
		if cells[c] {
			fail("Room %s is double-booked.", p.RoomID)
		}
		cells[c] = true
		known = append(known, p)
	}

	for _, key := range taskKeys {
		if !placed[key] {
			fail("%s has no appointment.", key)
		}
	}

	var reducedBreaks []ReducedBreak
	for _, it := range itineraries(known) {
		for i := 1; i < len(it.list); i++ {
			before, after := it.list[i-1], it.list[i]
			gap := after.Slot - before.Slot - 1
			strict := in.SameGap
			if rooms[before.RoomID].BuildingID != rooms[after.RoomID].BuildingID {
				strict = in.CrossGap
			}
			needed := strict
			if relaxed {
				needed = in.SameGap
			}
			if gap < needed {
				fail("%s has too little time between presentations.", it.entryID)
			} else if gap < strict {
				reducedBreaks = append(reducedBreaks, ReducedBreak{EntryID: it.entryID, FromRoomID: before.RoomID, ToRoomID: after.RoomID, Gap: gap})
			}
		}
	}

	return Validation{Valid: len(errors) == 0, Errors: errors, ReducedBreaks: reducedBreaks}
}

// ScoreSchedule scores placements without checking them. Rooms need only their
// building, so a saved schedule whose room has since lost one can still be
// scored: leave that room's BuildingID empty.
func ScoreSchedule(in PlanInputs, placements []Placement) PlanScore {
	building := make(map[string]string, len(in.Rooms))
	for _, r := range in.Rooms {
		building[r.ID] = r.BuildingID
	}
	sponsor := map[string]bool{}
	for _, t := range in.Tasks {
		if t.Sponsor {
			sponsor[t.key()] = true
		}
	}

	sponsorFinish, overallFinish := 0, 0
	type span struct{ first, last, count int }
	sponsorRooms := map[string]*span{}
	var roomOrder []string
	for _, p := range placements {
		overallFinish = max(overallFinish, p.Slot+1)
		if !sponsor[p.key()] {
			continue
		}
		sponsorFinish = max(sponsorFinish, p.Slot+1)
		s := sponsorRooms[p.RoomID]
		if s == nil {
			s = &span{first: p.Slot, last: p.Slot}
			sponsorRooms[p.RoomID] = s
			roomOrder = append(roomOrder, p.RoomID)
		}
		s.first, s.last = min(s.first, p.Slot), max(s.last, p.Slot)
		s.count++
	}

	idle := 0
	for _, id := range roomOrder {
		s := sponsorRooms[id]
		idle += s.last - s.first + 1 - s.count
	}

	changes, lessBreaks := 0, 0
	for _, it := range itineraries(placements) {
		for i := 1; i < len(it.list); i++ {
			before, after := it.list[i-1], it.list[i]
			if building[before.RoomID] != building[after.RoomID] {
				changes++
			}
			lessBreaks -= after.Slot - before.Slot - 1
		}
	}

	return PlanScore{sponsorFinish, idle, overallFinish, changes, lessBreaks}
}
