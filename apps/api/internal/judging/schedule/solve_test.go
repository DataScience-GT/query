// ports: packages/api/src/services/judging/schedule/solve.test.ts (capacityProblems)
package schedule

import (
	"slices"
	"testing"
)

// Two buildings. "a" presents to General in ENG and to the sponsor in HEC.
var small = PlanInputs{
	Rooms: []PlanRoom{room("g1", "general", "ENG"), room("s1", "sponsor", "HEC")},
	Tasks: []PlanTask{
		{EntryID: "a", ChallengeID: "general"},
		{EntryID: "a", ChallengeID: "sponsor", Sponsor: true},
		{EntryID: "b", ChallengeID: "general"},
	},
	Slots: 4, SameGap: 1, CrossGap: 2,
}

func TestCapacityFlagsAChallengeWithMorePresentationsThanItsRoomsHold(t *testing.T) {
	t.Parallel()
	in := small
	in.Slots = 1
	in.Tasks = []PlanTask{{EntryID: "a", ChallengeID: "general"}, {EntryID: "b", ChallengeID: "general"}}
	want := []PlanDiagnostic{{Kind: DiagnosticCapacity, ChallengeID: "general", Presentations: 2, Rooms: 1, Capacity: 1}}
	if got := CapacityProblems(in); !slices.Equal(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestCapacityFlagsAChallengeWithNoRoomAtAll(t *testing.T) {
	t.Parallel()
	in := small
	in.Tasks = []PlanTask{{EntryID: "a", ChallengeID: "mlh", Sponsor: true}}
	got := CapacityProblems(in)
	if len(got) != 1 || got[0].Kind != DiagnosticCapacity || got[0].Rooms != 0 || got[0].Capacity != 0 {
		t.Errorf("got %+v", got)
	}
}

func TestCapacityFlagsAProjectWhosePresentationsCannotFitWithBreaks(t *testing.T) {
	t.Parallel()
	in := PlanInputs{
		Rooms: []PlanRoom{room("x", "x", "ENG"), room("y", "y", "ENG")},
		Tasks: []PlanTask{{EntryID: "a", ChallengeID: "x", Sponsor: true}, {EntryID: "a", ChallengeID: "y", Sponsor: true}},
		Slots: 2, SameGap: 1, CrossGap: 1,
	}
	want := []PlanDiagnostic{{Kind: DiagnosticOverload, EntryID: "a", Presentations: 2, SlotsNeeded: 3, Slots: 2}}
	if got := CapacityProblems(in); !slices.Equal(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}
