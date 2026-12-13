// ports: packages/api/src/services/judging/schedule/moves.test.ts
package schedule

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// General in two ENG rooms and one HEC room; Mongo in HEC. "a" presents to Mongo at
// slot 2 and to General at slot 5; "b" holds g1 at slots 0-1.
func baseMove() MoveRequest {
	return MoveRequest{
		Grid: Grid{Slots: 8, SameGap: 1, CrossGap: 2},
		Rooms: []MoveRoom{
			{ID: "g1", ChallengeID: "general", BuildingID: ptr("ENG")},
			{ID: "g2", ChallengeID: "general", BuildingID: ptr("ENG")},
			{ID: "g3", ChallengeID: "general", BuildingID: ptr("HEC")},
			{ID: "m1", ChallengeID: "mongo", BuildingID: ptr("HEC")},
		},
		SponsorChallengeIDs: map[string]bool{"mongo": true},
		Booked: []Placement{
			{EntryID: "a", ChallengeID: "mongo", RoomID: "m1", Slot: 2},
			{EntryID: "b", ChallengeID: "general", RoomID: "g1", Slot: 0},
			{EntryID: "c", ChallengeID: "general", RoomID: "g1", Slot: 1},
		},
		Task:        TaskRef{EntryID: "a", ChallengeID: "general"},
		Current:     &Seat{RoomID: "g1", Slot: 5},
		OpenRoomIDs: []string{"g1", "g2", "g3", "m1"},
		FromSlot:    1,
	}
}

func places(req MoveRequest) []string {
	var out []string
	for _, c := range MoveChoices(req) {
		out = append(out, fmt.Sprintf("%s@%d", c.RoomID, c.Slot))
	}
	return out
}

func TestOffersOnlyFreeFutureSlotsInRoomsOfTheSameChallenge(t *testing.T) {
	t.Parallel()
	all := places(baseMove())
	for place, why := range map[string]string{
		"m1@6": "another challenge's room",
		"g1@1": `taken by "c"`,
		"g2@0": "already started",
		"g1@5": "where it already is",
	} {
		if slices.Contains(all, place) {
			t.Errorf("offers %s: %s", place, why)
		}
	}
	if !slices.Contains(all, "g2@6") {
		t.Error("does not offer g2@6")
	}
}

func TestKeepsAtLeastTheSameBuildingBreakFromTheProjectsOtherPresentations(t *testing.T) {
	t.Parallel()
	all := places(baseMove())
	// Mongo is at slot 2: slots 1, 2 and 3 are too close in any room.
	for _, room := range []string{"g1", "g2", "g3"} {
		for _, slot := range []int{2, 3} {
			if place := fmt.Sprintf("%s@%d", room, slot); slices.Contains(all, place) {
				t.Errorf("offers %s", place)
			}
		}
	}
	if slices.Contains(all, "g3@1") {
		t.Error("offers g3@1")
	}
}

func TestListsBreaksShortOfTheWalkBetweenBuildingsLastAndCountsThem(t *testing.T) {
	t.Parallel()
	choices := MoveChoices(baseMove())
	find := func(room string, slot int) MoveChoice {
		for _, c := range choices {
			if c.RoomID == room && c.Slot == slot {
				return c
			}
		}
		t.Fatalf("no choice %s@%d", room, slot)
		return MoveChoice{}
	}
	// g2@4 is in ENG, one empty slot after Mongo in HEC: a reduced break.
	if got := find("g2", 4).ReducedBreaks; got != 1 {
		t.Errorf("g2@4 reduces %d breaks, want 1", got)
	}
	// g3@4 is in HEC with Mongo: a full break.
	if got := find("g3", 4).ReducedBreaks; got != 0 {
		t.Errorf("g3@4 reduces %d breaks, want 0", got)
	}
	first := slices.IndexFunc(choices, func(c MoveChoice) bool { return c.ReducedBreaks > 0 })
	for _, c := range choices[first:] {
		if c.ReducedBreaks == 0 {
			t.Errorf("%s@%d comes after a reduced break", c.RoomID, c.Slot)
		}
	}
	if choices[0].ReducedBreaks != 0 {
		t.Error("the best choice reduces a break")
	}
}

func TestRanksByTheWholeSchedulesScore(t *testing.T) {
	t.Parallel()
	smart := MoveChoices(baseMove())[0]
	// Ties on finish times; staying in HEC with Mongo avoids a building change.
	if smart.RoomID != "g3" || smart.ReducedBreaks != 0 || smart.Score[3] != 0 {
		t.Errorf("best = %+v", smart)
	}
}

func TestSkipsRoomsThatAreNotOpen(t *testing.T) {
	t.Parallel()
	req := baseMove()
	req.OpenRoomIDs = []string{"g2"}
	for _, place := range places(req) {
		if !strings.HasPrefix(place, "g2@") {
			t.Errorf("offers %s", place)
		}
	}
}

func TestPlacesAPresentationThatHasNoAppointmentYet(t *testing.T) {
	t.Parallel()
	req := baseMove()
	req.Task = TaskRef{EntryID: "d", ChallengeID: "general"}
	req.Current = nil
	choices := MoveChoices(req)
	if len(choices) == 0 {
		t.Fatal("no choices")
	}
	for _, c := range choices {
		if c.ReducedBreaks != 0 {
			t.Errorf("%s@%d reduces %d breaks", c.RoomID, c.Slot, c.ReducedBreaks)
		}
	}
	// Finishing earliest wins: g1@2 and g2@1 both end the day sooner than later slots.
	if choices[0].Score[2] != 3 {
		t.Errorf("best finishes at %d, want 3", choices[0].Score[2])
	}
}

func TestTreatsARoomWithoutABuildingAsItsOwnBuilding(t *testing.T) {
	t.Parallel()
	req := baseMove()
	req.Rooms[2].BuildingID = nil
	for _, c := range MoveChoices(req) {
		if c.RoomID == "g3" && c.Slot == 4 {
			if c.ReducedBreaks != 1 {
				t.Errorf("g3@4 reduces %d breaks, want 1", c.ReducedBreaks)
			}
			return
		}
	}
	t.Error("no choice g3@4")
}

func TestOffersNothingWhenTheWindowIsFull(t *testing.T) {
	t.Parallel()
	req := baseMove()
	req.FromSlot = 8
	if got := MoveChoices(req); len(got) != 0 {
		t.Errorf("got %v", got)
	}
}
