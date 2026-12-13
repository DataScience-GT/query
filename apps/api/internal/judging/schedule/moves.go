package schedule

import (
	"cmp"
	"slices"
	"strings"
)

// Where one presentation can go once a schedule is saved: a late import that needs
// a slot, or a team that missed theirs. Every other appointment stays put. A change
// of building may get only the same-building break, since on the day a short walk
// beats no slot at all, but each choice says how many breaks it shortens and the
// ones that shorten none come first.

// MoveRoom is a room the schedule mentions. BuildingID is nil once a room loses
// its building; it then counts as its own.
type MoveRoom struct {
	ID, ChallengeID string
	BuildingID      *string
}

// TaskRef is the presentation being placed.
type TaskRef struct{ EntryID, ChallengeID string }

// Seat is where a presentation is now.
type Seat struct {
	RoomID string
	Slot   int
}

type MoveRequest struct {
	Grid
	// Rooms is every room the schedule mentions, archived ones included.
	Rooms               []MoveRoom
	SponsorChallengeIDs map[string]bool
	// Booked is every appointment except the one being placed.
	Booked []Placement
	Task   TaskRef
	// Current is where it is now; nil for a presentation with no appointment yet.
	Current *Seat
	// OpenRoomIDs are the rooms that may take it: in service, for its challenge,
	// with a judge in.
	OpenRoomIDs []string
	// FromSlot is the first slot that has not started yet.
	FromSlot int
}

// MoveChoice is one place a presentation can go. ReducedBreaks counts the breaks
// next to it that fall short of the walk between buildings.
type MoveChoice struct {
	RoomID        string
	Slot          int
	ReducedBreaks int
	Score         PlanScore
}

// MoveChoices is every place the presentation can go, best first.
func MoveChoices(req MoveRequest) []MoveChoice {
	buildingOf := make(map[string]string, len(req.Rooms))
	challengeOf := make(map[string]string, len(req.Rooms))
	var scoring PlanInputs
	for _, room := range req.Rooms {
		building := "room:" + room.ID
		if room.BuildingID != nil {
			building = *room.BuildingID
		}
		buildingOf[room.ID] = building
		challengeOf[room.ID] = room.ChallengeID
		scoring.Rooms = append(scoring.Rooms, PlanRoom{ID: room.ID, BuildingID: building})
	}
	taken := map[cell]bool{}
	var siblings []Placement
	for _, p := range req.Booked {
		taken[cell{p.RoomID, p.Slot}] = true
		if p.EntryID == req.Task.EntryID {
			siblings = append(siblings, p)
		}
		scoring.Tasks = append(scoring.Tasks, PlanTask{EntryID: p.EntryID, ChallengeID: p.ChallengeID, Sponsor: req.SponsorChallengeIDs[p.ChallengeID]})
	}
	scoring.Tasks = append(scoring.Tasks, PlanTask{EntryID: req.Task.EntryID, ChallengeID: req.Task.ChallengeID, Sponsor: req.SponsorChallengeIDs[req.Task.ChallengeID]})

	var choices []MoveChoice
	for _, roomID := range req.OpenRoomIDs {
		if challengeOf[roomID] != req.Task.ChallengeID {
			continue
		}
		building := buildingOf[roomID]

		for slot := req.FromSlot; slot < req.Slots; slot++ {
			if taken[cell{roomID, slot}] || (req.Current != nil && *req.Current == Seat{roomID, slot}) {
				continue
			}

			// Only the presentations just before and after this one matter: the rest
			// of the project's day is already settled.
			var before, after *Placement
			clash := false
			for i := range siblings {
				p := &siblings[i]
				switch {
				case p.Slot == slot:
					clash = true
				case p.Slot < slot && (before == nil || p.Slot > before.Slot):
					before = p
				case p.Slot > slot && (after == nil || p.Slot < after.Slot):
					after = p
				}
			}
			if clash {
				continue
			}

			fits := true
			reducedBreaks := 0
			next := func(first, second int, other *Placement) {
				gap := second - first - 1
				if gap < req.SameGap {
					fits = false
				} else if otherBuilding, known := buildingOf[other.RoomID]; (!known || otherBuilding != building) && gap < req.CrossGap {
					reducedBreaks++
				}
			}
			if before != nil {
				next(before.Slot, slot, before)
			}
			if after != nil {
				next(slot, after.Slot, after)
			}
			if !fits {
				continue
			}

			placed := Placement{EntryID: req.Task.EntryID, ChallengeID: req.Task.ChallengeID, RoomID: roomID, Slot: slot}
			choices = append(choices, MoveChoice{
				RoomID:        roomID,
				Slot:          slot,
				ReducedBreaks: reducedBreaks,
				Score:         ScoreSchedule(scoring, append(slices.Clip(req.Booked), placed)),
			})
		}
	}

	slices.SortStableFunc(choices, func(a, b MoveChoice) int {
		return cmp.Or(
			shortened(a)-shortened(b),
			CompareScores(a.Score, b.Score),
			a.Slot-b.Slot,
			strings.Compare(a.RoomID, b.RoomID),
		)
	})
	return choices
}

// shortened is 1 for a choice that shortens any break, which sorts after the ones
// that shorten none.
func shortened(c MoveChoice) int {
	if c.ReducedBreaks > 0 {
		return 1
	}
	return 0
}
