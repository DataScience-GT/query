// ports: packages/api/src/services/judging/schedule/rules.test.ts
package schedule

import (
	"slices"
	"strings"
	"testing"
)

var rulesInputs = PlanInputs{
	Rooms: []PlanRoom{room("g1", "general", "ENG"), room("g2", "general", "ENG"), room("s1", "sponsor", "HEC")},
	Tasks: []PlanTask{
		{EntryID: "a", ChallengeID: "general"},
		{EntryID: "a", ChallengeID: "sponsor", Sponsor: true},
		{EntryID: "b", ChallengeID: "general"},
	},
	Slots: 6, SameGap: 1, CrossGap: 2,
}

func goodSchedule() []Placement {
	return []Placement{
		{EntryID: "a", ChallengeID: "sponsor", RoomID: "s1", Slot: 0},
		{EntryID: "a", ChallengeID: "general", RoomID: "g1", Slot: 3},
		{EntryID: "b", ChallengeID: "general", RoomID: "g1", Slot: 0},
	}
}

// replaced is the good schedule with placement i changed.
func replaced(i int, change func(*Placement)) []Placement {
	placements := goodSchedule()
	change(&placements[i])
	return placements
}

func TestValidateAcceptsAScheduleThatKeepsEveryRule(t *testing.T) {
	t.Parallel()
	got := ValidateSchedule(rulesInputs, goodSchedule(), false)
	if !got.Valid || len(got.Errors) != 0 || len(got.ReducedBreaks) != 0 {
		t.Errorf("got %+v", got)
	}
}

func TestValidateCatchesADoubleBookedRoom(t *testing.T) {
	t.Parallel()
	got := ValidateSchedule(rulesInputs, replaced(2, func(p *Placement) { p.Slot = 3 }), false)
	if !slices.Equal(got.Errors, []string{"Room g1 is double-booked."}) {
		t.Errorf("errors = %q", got.Errors)
	}
}

func TestValidateCatchesARoomThatJudgesAnotherChallenge(t *testing.T) {
	t.Parallel()
	got := ValidateSchedule(rulesInputs, replaced(1, func(p *Placement) { p.RoomID = "s1" }), false)
	if !strings.Contains(strings.Join(got.Errors, " "), "another challenge") {
		t.Errorf("errors = %q", got.Errors)
	}
}

func TestValidateCatchesAMissingDuplicatedOrUnknownPresentation(t *testing.T) {
	t.Parallel()
	if got := ValidateSchedule(rulesInputs, goodSchedule()[:2], false); !slices.Contains(got.Errors, "b:general has no appointment.") {
		t.Errorf("missing: %q", got.Errors)
	}
	twice := append(goodSchedule(), Placement{EntryID: "b", ChallengeID: "general", RoomID: "g2", Slot: 0})
	if got := ValidateSchedule(rulesInputs, twice, false); !slices.Contains(got.Errors, "b:general is booked more than once.") {
		t.Errorf("duplicated: %q", got.Errors)
	}
	unknown := append(goodSchedule(), Placement{EntryID: "z", ChallengeID: "general", RoomID: "g2", Slot: 1})
	got := ValidateSchedule(rulesInputs, unknown, false)
	if got.Valid || !slices.Contains(got.Errors, "No such presentation: z:general.") {
		t.Errorf("unknown: %+v", got)
	}
	noRoom := ValidateSchedule(rulesInputs, replaced(0, func(p *Placement) { p.RoomID = "nowhere" }), false)
	if !slices.Contains(noRoom.Errors, "No such room: nowhere.") {
		t.Errorf("unknown room: %q", noRoom.Errors)
	}
}

func TestValidateCatchesASlotOutsideTheWindow(t *testing.T) {
	t.Parallel()
	for _, slot := range []int{-1, 6} {
		got := ValidateSchedule(rulesInputs, replaced(2, func(p *Placement) { p.Slot = slot }), false)
		if !slices.Contains(got.Errors, "b:general is outside the judging window.") {
			t.Errorf("slot %d: %q", slot, got.Errors)
		}
	}
}

func TestValidateCatchesAProjectInTwoPlacesAtOnce(t *testing.T) {
	t.Parallel()
	got := ValidateSchedule(rulesInputs, []Placement{
		{EntryID: "a", ChallengeID: "sponsor", RoomID: "s1", Slot: 2},
		{EntryID: "a", ChallengeID: "general", RoomID: "g1", Slot: 2},
		goodSchedule()[2],
	}, true)
	if !slices.Contains(got.Errors, "a has too little time between presentations.") {
		t.Errorf("errors = %q", got.Errors)
	}
}

func TestValidateNeedsTheSameBuildingBreakWithinABuilding(t *testing.T) {
	t.Parallel()
	tight := rulesInputs
	tight.Rooms = nil
	for _, r := range rulesInputs.Rooms {
		r.BuildingID = "ENG"
		tight.Rooms = append(tight.Rooms, r)
	}
	if !ValidateSchedule(tight, replaced(1, func(p *Placement) { p.Slot = 2 }), false).Valid {
		t.Error("one empty slot in a building should do")
	}
	if ValidateSchedule(tight, replaced(1, func(p *Placement) { p.Slot = 1 }), false).Valid {
		t.Error("no empty slot in a building should not")
	}
}

func TestValidateNeedsTheCrossBuildingBreakWhenTheBuildingChanges(t *testing.T) {
	t.Parallel()
	short := replaced(1, func(p *Placement) { p.Slot = 2 })
	if ValidateSchedule(rulesInputs, short, false).Valid {
		t.Error("one empty slot between buildings should not do")
	}
	relaxed := ValidateSchedule(rulesInputs, short, true)
	if !relaxed.Valid || !slices.Equal(relaxed.ReducedBreaks, []ReducedBreak{{EntryID: "a", FromRoomID: "s1", ToRoomID: "g1", Gap: 1}}) {
		t.Errorf("relaxed = %+v", relaxed)
	}
	// Relaxed still keeps the same-building minimum.
	if ValidateSchedule(rulesInputs, replaced(1, func(p *Placement) { p.Slot = 1 }), true).Valid {
		t.Error("no empty slot should not do, even relaxed")
	}
}

func TestScoreScoresFinishTimesSponsorIdleBuildingChangesAndBreaks(t *testing.T) {
	t.Parallel()
	// Sponsor ends after slot 0; everything after slot 3; "a" changes building once
	// with two empty slots between.
	if got, want := ScoreSchedule(rulesInputs, goodSchedule()), (PlanScore{1, 0, 4, 1, -2}); got != want {
		t.Errorf("score = %v, want %v", got, want)
	}
}

func TestScoreCountsIdleSlotsInsideASponsorRoomsBusySpan(t *testing.T) {
	t.Parallel()
	sponsorOnly := PlanInputs{
		Rooms: rulesInputs.Rooms,
		Tasks: []PlanTask{{EntryID: "a", ChallengeID: "sponsor", Sponsor: true}, {EntryID: "b", ChallengeID: "sponsor", Sponsor: true}},
	}
	got := ScoreSchedule(sponsorOnly, []Placement{
		{EntryID: "a", ChallengeID: "sponsor", RoomID: "s1", Slot: 1},
		{EntryID: "b", ChallengeID: "sponsor", RoomID: "s1", Slot: 4},
	})
	if want := (PlanScore{5, 2, 5, 0, 0}); got != want {
		t.Errorf("score = %v, want %v", got, want)
	}
}

func TestScoreIsAllZerosForAnEmptySchedule(t *testing.T) {
	t.Parallel()
	if got := ScoreSchedule(rulesInputs, nil); got != (PlanScore{}) {
		t.Errorf("score = %v", got)
	}
}

func TestCompareScoresComparesLeftToRight(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		a, b PlanScore
		sign int
	}{
		{PlanScore{1, 9, 9, 9, 9}, PlanScore{2, 0, 0, 0, 0}, -1},
		{PlanScore{2, 0, 5, 0, 0}, PlanScore{2, 0, 4, 9, 9}, 1},
		{PlanScore{1, 2, 3, 4, -5}, PlanScore{1, 2, 3, 4, -5}, 0},
		{PlanScore{1, 2, 3, 4, -6}, PlanScore{1, 2, 3, 4, -5}, -1},
	} {
		if got := CompareScores(c.a, c.b); (got > 0) != (c.sign > 0) || (got < 0) != (c.sign < 0) {
			t.Errorf("CompareScores(%v, %v) = %d, want sign %d", c.a, c.b, got, c.sign)
		}
	}
}
