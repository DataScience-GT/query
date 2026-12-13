// ports: packages/api/src/services/judging/schedule/aamogh-cp-solver.test.ts
package schedule

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"
)

// bruteForce is every assignment of every task to every (room, slot): the true
// optimum, or false when there is none.
func bruteForce(in PlanInputs, relaxed bool) (PlanScore, bool) {
	var best PlanScore
	found := false
	var chosen []Placement
	cells := map[cell]bool{}
	var visit func(i int)
	visit = func(i int) {
		if i == len(in.Tasks) {
			if !ValidateSchedule(in, chosen, relaxed).Valid {
				return
			}
			if score := ScoreSchedule(in, chosen); !found || CompareScores(score, best) < 0 {
				best, found = score, true
			}
			return
		}
		t := in.Tasks[i]
		for _, r := range in.Rooms {
			if r.ChallengeID != t.ChallengeID {
				continue
			}
			for slot := range in.Slots {
				c := cell{r.ID, slot}
				if cells[c] {
					continue
				}
				cells[c] = true
				chosen = append(chosen, Placement{EntryID: t.EntryID, ChallengeID: t.ChallengeID, RoomID: r.ID, Slot: slot})
				visit(i + 1)
				chosen = chosen[:len(chosen)-1]
				delete(cells, c)
			}
		}
	}
	visit(0)
	return best, found
}

// lcg is a small seeded generator, so the random instances are the same every run.
// The TypeScript kept its state in a double, whose product loses low bits above
// 2^53, so this does too.
func lcg(seed float64) func(n int) int {
	state := seed
	return func(n int) int {
		state = math.Mod(state*1103515245+12345, 2147483648)
		return int(math.Mod(state, float64(n)))
	}
}

func smallInstance(seed int) PlanInputs {
	pick := lcg(float64(seed))
	buildings := []string{"ENG", "HEC"}
	rooms := []PlanRoom{room("g1", "general", buildings[pick(2)])}
	if pick(2) != 0 {
		rooms = append(rooms, room("g2", "general", buildings[pick(2)]))
	}
	rooms = append(rooms, room("s1", "sp1", buildings[pick(2)]))
	var tasks []PlanTask
	projects := 2 + pick(2)
	for p := range projects {
		tasks = append(tasks, task(fmt.Sprintf("p%d", p), "general"))
		if pick(3) > 0 {
			tasks = append(tasks, task(fmt.Sprintf("p%d", p), "sp1"))
		}
	}
	return PlanInputs{Rooms: rooms, Tasks: tasks, Slots: 4 + pick(2), SameGap: pick(2), CrossGap: 1 + pick(2)}
}

func solved(t *testing.T, in PlanInputs) SolverResult {
	t.Helper()
	result, err := AamoghCPSolver(in)
	if err != nil {
		t.Fatal(err)
	}
	if !result.OK {
		t.Fatalf("expected a schedule: %+v", result.Diagnostics)
	}
	return result
}

// largeEvent is 300 projects, 8 general rooms over three buildings, four sponsor
// rooms.
func largeEvent() PlanInputs {
	var rooms []PlanRoom
	for i := range 8 {
		rooms = append(rooms, room(fmt.Sprintf("g%d", i), "general", fmt.Sprintf("B%d", i%3)))
	}
	for i := range 4 {
		rooms = append(rooms, room(fmt.Sprintf("s%d", i), fmt.Sprintf("sp%d", i), fmt.Sprintf("B%d", i%3)))
	}
	var tasks []PlanTask
	for n := range 300 {
		id := fmt.Sprintf("e%03d", n)
		tasks = append(tasks, task(id, "general"))
		for k := range 4 {
			if (n*37+k*53)%100 < 13 {
				tasks = append(tasks, task(id, fmt.Sprintf("sp%d", k)))
			}
		}
	}
	return PlanInputs{Rooms: rooms, Tasks: tasks, Slots: 48, SameGap: 1, CrossGap: 2}
}

// tightEvent is a tight event: every project presents to general and about a
// third also to each of three sponsors, rooms almost full, two buildings apart.
func tightEvent(seed, projects, slots int) PlanInputs {
	pick := lcg(float64(seed))
	var rooms []PlanRoom
	for i := range (projects + slots - 1) / slots {
		rooms = append(rooms, room(fmt.Sprintf("g%d", i), "general", fmt.Sprintf("B%d", i%2)))
	}
	var tasks []PlanTask
	var count [3]int
	for p := range projects {
		id := fmt.Sprintf("e%03d", p)
		tasks = append(tasks, task(id, "general"))
		for k := range 3 {
			if pick(3) == 0 {
				tasks = append(tasks, task(id, fmt.Sprintf("sp%d", k)))
				count[k]++
			}
		}
	}
	for k := range 3 {
		for j := range max(1, (count[k]+slots-1)/slots) {
			rooms = append(rooms, room(fmt.Sprintf("s%d%d", k, j), fmt.Sprintf("sp%d", k), fmt.Sprintf("B%d", (k+j)%2)))
		}
	}
	return PlanInputs{Rooms: rooms, Tasks: tasks, Slots: slots, SameGap: 1, CrossGap: 2}
}

func TestFindsTheTrueOptimumOnEverySmallInstance(t *testing.T) {
	t.Parallel()
	for seed := 1; seed <= 40; seed++ {
		in := smallInstance(seed)
		strict, strictFound := bruteForce(in, false)
		optimum, optimumFound := strict, strictFound
		if !strictFound {
			optimum, optimumFound = bruteForce(in, true)
		}
		result, err := AamoghCPSolver(in)
		if err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
		if !optimumFound {
			if result.OK {
				t.Errorf("seed %d: a schedule where none exists", seed)
			}
			continue
		}
		if !result.OK {
			t.Fatalf("seed %d: no schedule, optimum exists", seed)
		}
		if result.Relaxed != !strictFound {
			t.Errorf("seed %d: relaxed = %v, want %v", seed, result.Relaxed, !strictFound)
		}
		if result.Score != optimum {
			t.Errorf("seed %d: score %v, want %v", seed, result.Score, optimum)
		}
	}
}

func TestNeverClaimsALowerBoundAboveTheTrueOptimum(t *testing.T) {
	t.Parallel()
	for seed := 1; seed <= 40; seed++ {
		in := smallInstance(seed)
		optimum, found := bruteForce(in, false)
		if !found {
			optimum, found = bruteForce(in, true)
		}
		result, err := AamoghCPSolver(in)
		if err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
		if !found || !result.OK {
			continue
		}
		for goal, bound := range result.Stats.LowerBounds {
			if bound != nil && optimum[goal] < *bound {
				t.Errorf("seed %d goal %d: optimum %d below the bound %d", seed, goal, optimum[goal], *bound)
			}
		}
	}
}

func TestMarksAGoalProvenOnlyWhenItSitsOnItsBound(t *testing.T) {
	t.Parallel()
	result := solved(t, largeEvent())
	for goal, proven := range result.Stats.Proven {
		bound := result.Stats.LowerBounds[goal]
		if want := bound != nil && result.Score[goal] == *bound; proven != want {
			t.Errorf("goal %d proven = %v, want %v", goal, proven, want)
		}
	}
	// Counting alone settles the first four goals on this event.
	if got := result.Stats.Proven[:4]; !slices.Equal(got, []bool{true, true, true, true}) {
		t.Errorf("proven = %v", result.Stats.Proven)
	}
}

func TestShortensCrossBuildingBreaksOnlyWhenNothingElseFitsAndSaysSo(t *testing.T) {
	t.Parallel()
	// "a" must present in ENG and HEC with a 3-slot walk, in a 3-slot window.
	in := PlanInputs{
		Rooms: []PlanRoom{room("g1", "general", "ENG"), room("s1", "sp1", "HEC")},
		Tasks: []PlanTask{task("a", "general"), task("a", "sp1")},
		Slots: 3, SameGap: 1, CrossGap: 3,
	}
	result := solved(t, in)
	if !result.Relaxed || len(result.ReducedBreaks) != 1 {
		t.Errorf("relaxed = %v with %d reduced breaks, want true with 1", result.Relaxed, len(result.ReducedBreaks))
	}
	if !ValidateSchedule(in, result.Placements, true).Valid {
		t.Error("not valid with relaxed breaks")
	}
	if ValidateSchedule(in, result.Placements, false).Valid {
		t.Error("valid with strict breaks")
	}
}

func TestReportsCapacityItCanCountInsteadOfSearching(t *testing.T) {
	t.Parallel()
	result, err := AamoghCPSolver(PlanInputs{
		Rooms: []PlanRoom{room("g1", "general", "ENG")},
		Tasks: []PlanTask{task("a", "general"), task("b", "general"), task("c", "general")},
		Slots: 2, SameGap: 1, CrossGap: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.OK || len(result.Diagnostics) == 0 || result.Diagnostics[0].Kind != DiagnosticCapacity {
		t.Errorf("result = %+v", result)
	}
}

func TestFinishesATightScheduleThatTheRepairAloneLeavesIncomplete(t *testing.T) {
	t.Parallel()
	// The sweep and the repair leave presentations unplaced here, even with relaxed
	// breaks; the completion search finds a schedule that keeps the full
	// cross-building break.
	in := tightEvent(3, 16, 5)
	result := solved(t, in)
	if result.Relaxed {
		t.Error("relaxed")
	}
	if len(result.Placements) != len(in.Tasks) {
		t.Errorf("%d placements for %d tasks", len(result.Placements), len(in.Tasks))
	}
	if !ValidateSchedule(in, result.Placements, false).Valid {
		t.Error("not valid")
	}
	// The search draws from the seeded generator, so a save still lands on what was
	// previewed.
	if again := solved(t, in); !slices.Equal(again.Placements, result.Placements) {
		t.Error("a second solve placed differently")
	}
}

func TestPolishesTheBestScheduleAgainAfterTheKicks(t *testing.T) {
	t.Parallel()
	// The kicks keep the best schedule they settle on, which here still has a trade
	// open that buys one more break.
	result := solved(t, tightEvent(19, 10, 5))
	if CompareScores(result.Score, PlanScore{5, 2, 5, 0, -13}) > 0 {
		t.Errorf("score %v", result.Score)
	}
}

func TestNamesWhatItCouldNotPlaceWhenNoScheduleExists(t *testing.T) {
	t.Parallel()
	// A project's two presentations need a slot between them, which in a three-slot
	// day means slots 0 and 2: three projects cannot all fit.
	var tasks []PlanTask
	for _, id := range []string{"a", "b", "c"} {
		tasks = append(tasks, task(id, "general"), task(id, "sp1"))
	}
	result, err := AamoghCPSolver(PlanInputs{
		Rooms: []PlanRoom{room("g1", "general", "ENG"), room("s1", "sp1", "ENG")},
		Tasks: tasks, Slots: 3, SameGap: 1, CrossGap: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.OK || len(result.Diagnostics) == 0 {
		t.Fatalf("result = %+v", result)
	}
	for _, d := range result.Diagnostics {
		if d.Kind != DiagnosticUnplaced {
			t.Errorf("diagnostic kind %q", d.Kind)
		}
	}
}

func TestGivesTheSameScheduleForTheSameInputs(t *testing.T) {
	t.Parallel()
	in := largeEvent()
	if !slices.Equal(solved(t, in).Placements, solved(t, in).Placements) {
		t.Error("two solves placed differently")
	}
}

func TestSchedulesThreeHundredProjectsInTwelveRoomsValidlyAndQuickly(t *testing.T) {
	in := largeEvent()
	started := time.Now()
	result := solved(t, in)
	elapsed := time.Since(started)
	if check := ValidateSchedule(in, result.Placements, result.Relaxed); !check.Valid {
		t.Errorf("invalid: %s", strings.Join(check.Errors, " "))
	}
	if len(result.Placements) != len(in.Tasks) {
		t.Errorf("%d placements for %d tasks", len(result.Placements), len(in.Tasks))
	}
	if elapsed > 10*time.Second {
		t.Errorf("took %v", elapsed)
	}
}
