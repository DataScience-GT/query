package schedule

// solve.ts also holds solvePlan, an older heuristic scheduler that no router code
// calls and that docs/judging/scheduler.md keeps as a reference; it is not ported.
// What the app uses from there is CapacityProblems and these types.

// PlanDiagnostic is why a schedule could not be built, for the caller to put into
// words. Kind says which of the other fields are set:
//
//	capacity  ChallengeID, Presentations, Rooms, Capacity
//	overload  EntryID, Presentations, SlotsNeeded, Slots
//	unplaced  EntryID, ChallengeID
type PlanDiagnostic struct {
	Kind                 string
	EntryID, ChallengeID string
	Presentations        int
	Rooms, Capacity      int
	SlotsNeeded, Slots   int
}

const (
	DiagnosticCapacity = "capacity"
	DiagnosticOverload = "overload"
	DiagnosticUnplaced = "unplaced"
)

// PlanResult is a schedule, or when OK is false the Diagnostics that say why there
// is none. Relaxed means some change of building got only the same-building break.
type PlanResult struct {
	OK            bool
	Relaxed       bool
	Placements    []Placement
	Score         PlanScore
	ReducedBreaks []ReducedBreak
	Diagnostics   []PlanDiagnostic
}

// CapacityProblems are the necessary conditions: a challenge cannot have more
// presentations than its rooms have slots, and a project cannot have more
// presentations than fit in the window with the shortest break between each.
// Passing these does not promise a schedule exists.
func CapacityProblems(in PlanInputs) []PlanDiagnostic {
	roomsPer := map[string]int{}
	for _, room := range in.Rooms {
		roomsPer[room.ChallengeID]++
	}
	var challenges, entries []string
	perChallenge := map[string]int{}
	perEntry := map[string]int{}
	for _, task := range in.Tasks {
		if perChallenge[task.ChallengeID] == 0 {
			challenges = append(challenges, task.ChallengeID)
		}
		perChallenge[task.ChallengeID]++
		if perEntry[task.EntryID] == 0 {
			entries = append(entries, task.EntryID)
		}
		perEntry[task.EntryID]++
	}

	var problems []PlanDiagnostic
	for _, challengeID := range challenges {
		rooms := roomsPer[challengeID]
		capacity := rooms * in.Slots
		if presentations := perChallenge[challengeID]; presentations > capacity {
			problems = append(problems, PlanDiagnostic{Kind: DiagnosticCapacity, ChallengeID: challengeID, Presentations: presentations, Rooms: rooms, Capacity: capacity})
		}
	}
	for _, entryID := range entries {
		presentations := perEntry[entryID]
		if slotsNeeded := presentations + (presentations-1)*in.SameGap; slotsNeeded > in.Slots {
			problems = append(problems, PlanDiagnostic{Kind: DiagnosticOverload, EntryID: entryID, Presentations: presentations, SlotsNeeded: slotsNeeded, Slots: in.Slots})
		}
	}
	return problems
}
