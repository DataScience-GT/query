package schedule

import (
	"errors"
	"math"
	"math/bits"
	"strconv"
	"strings"
	"unicode/utf16"
)

// AamoghCPSolver is the judging scheduler, built for this one problem rather than
// for constraint programming in general.
//
// Same rules and the same five goals as the CP-SAT model in
// packages/api/scripts/judging-schedule/cpsat.py, solved a different way:
//
//	bounds     Before searching, every goal gets a lower bound from counting
//	           alone (room capacity per challenge, each project's chain of
//	           presentations, the fewest buildings a project can stay in). A goal
//	           that reaches its bound is proven optimal and the search moves on.
//	symmetry   Rooms that judge the same challenge in the same building are
//	           interchangeable, so a value is "this class at this slot", not "this
//	           room at this slot".
//	sweep      The first schedule fills the grid slot by slot, sponsor
//	           presentations first, each free room taking the most constrained
//	           project that may present there.
//	repair     Large-neighbourhood search aimed at one goal at a time, in priority
//	           order: free the presentations that hold the goal where it is plus a
//	           window around them, and re-place them with a small exact search.
//	polish     Building changes and breaks only ever involve two projects per
//	           move, so they get a cheap trade-and-move climb with per-project
//	           costs, then exact re-seating one challenge at a time, before the
//	           exact repair takes a fixed number of kicks.
//	complete   When the repair cannot finish a schedule, a min-conflicts search
//	           looks for any complete one before breaks are relaxed.
//
// Budgets count work, not time, and the only randomness is a generator seeded from
// the inputs, so the same inputs always give the same schedule. The TypeScript
// solver does the same arithmetic in the same order, and the two give equal
// schedules: a schedule previewed by one is the one the other saves.

// SolverStats says what the bounds proved.
type SolverStats struct {
	// LowerBounds are per goal, in PlanScore order; nil where none is known.
	LowerBounds [5]*int
	// Proven marks the goals whose value equals its lower bound, so no schedule does
	// better.
	Proven [5]bool
}

type SolverResult struct {
	PlanResult
	Stats SolverStats
}

// Unplaced presentations are a sixth goal, ahead of the five public ones, so the
// same search that improves a schedule also completes a partial one.
const (
	goalUnplaced = iota
	goalSponsorFinish
	goalSponsorIdle
	goalFinish
	goalChanges
	goalBreaks
	goals
)

// scoreVec is the six goals, unplaced first, lower is better.
type scoreVec [goals]int

const (
	// nodesPerTask is the backtracking allowed per freed presentation. Small on
	// purpose: many cheap neighbourhoods beat a few exhaustive ones, and a failed
	// repair that stops early costs almost nothing.
	nodesPerTask = 3
	// branch is the candidate values kept per variable after ordering.
	branch = 3
	// trialsPerTask is the trials one presentation gets per polishing round. The scan
	// runs from the outermost slots in, where the gains are, so past this it is
	// mostly confirming that nothing helps.
	trialsPerTask = 96
	// maxFreed is the most presentations one neighbourhood may free.
	maxFreed = 48
	// patience is the neighbourhoods without progress before a goal is left as it
	// stands.
	patience = 400
	// unplacedPatience is the same for completing a schedule before the completion
	// search tries.
	unplacedPatience = 60
	// settleRounds is the most rounds of re-seating then sponsor moves when settling
	// a schedule.
	settleRounds = 8
	// kickLimit is the number of times the exact repair re-places a neighbourhood however
	// it fits, settles again and keeps the result if it is no worse. Building
	// changes and breaks are settled by exact re-seating, which no small repair
	// improves on.
	kickLimit = 20
	// completeCells is the cells the completion search may look at per presentation
	// before the relaxed retry takes over.
	completeCells = 500
	// tenure is the least number of moves a displaced presentation waits to retake
	// its cell.
	tenure = 10
)

// generator is small, fast and seedable; good enough to pick neighbourhoods. It is
// mulberry32, as the TypeScript wrote it, so the two draw the same numbers.
func generator(seed uint32) func() float64 {
	a := seed
	return func() float64 {
		a += 0x6d2b79f5
		t := a
		t = (t ^ t>>15) * (t | 1)
		t ^= t + (t^t>>7)*(t|61)
		return float64(t^t>>14) / 4294967296
	}
}

// hashOf is FNV-1a over UTF-16 code units, which is what charCodeAt reads.
func hashOf(text string) uint32 {
	h := uint32(0x811c9dc5)
	for _, unit := range utf16.Encode([]rune(text)) {
		h ^= uint32(unit)
		h *= 0x01000193
	}
	return h
}

// model is the problem as indexes instead of ids.
type model struct {
	R, T, S, C, E     int
	sameGap, crossGap int
	roomChallenge     []int
	roomBuilding      []int
	taskChallenge     []int
	taskEntry         []int
	taskSponsor       []bool
	entryTasks        [][]int
	challengeTasks    [][]int
	// classesOf are the symmetry classes of each challenge: one per (challenge,
	// building), each with its rooms.
	classesOf   [][][]int
	classOfRoom [][]int
	roomsOf     [][]int
	buildings   int
	// mostTasks is the most presentations any one project has.
	mostTasks int
}

func compile(in PlanInputs, relaxed bool) *model {
	m := &model{R: len(in.Rooms), T: len(in.Tasks), S: in.Slots, sameGap: in.SameGap, crossGap: in.CrossGap}
	if relaxed {
		m.crossGap = in.SameGap
	}

	challengeIndex := map[string]int{}
	buildingIndex := map[string]int{}
	entryIndex := map[string]int{}
	indexOf := func(index map[string]int, key string) int {
		value, ok := index[key]
		if !ok {
			value = len(index)
			index[key] = value
		}
		return value
	}

	m.roomChallenge = make([]int, m.R)
	m.roomBuilding = make([]int, m.R)
	for r, room := range in.Rooms {
		m.roomChallenge[r] = indexOf(challengeIndex, room.ChallengeID)
		m.roomBuilding[r] = indexOf(buildingIndex, room.BuildingID)
	}
	m.taskChallenge = make([]int, m.T)
	m.taskEntry = make([]int, m.T)
	m.taskSponsor = make([]bool, m.T)
	for t, task := range in.Tasks {
		m.taskChallenge[t] = indexOf(challengeIndex, task.ChallengeID)
		m.taskEntry[t] = indexOf(entryIndex, task.EntryID)
		m.taskSponsor[t] = task.Sponsor
	}
	m.C = len(challengeIndex)
	m.E = len(entryIndex)

	m.entryTasks = make([][]int, m.E)
	m.challengeTasks = make([][]int, m.C)
	for t := range m.T {
		m.entryTasks[m.taskEntry[t]] = append(m.entryTasks[m.taskEntry[t]], t)
		m.mostTasks = max(m.mostTasks, len(m.entryTasks[m.taskEntry[t]]))
		m.challengeTasks[m.taskChallenge[t]] = append(m.challengeTasks[m.taskChallenge[t]], t)
	}

	classOf := make([]int, m.R)
	classIndex := map[[2]int]int{}
	var classes [][]int
	m.classesOf = make([][][]int, m.C)
	m.roomsOf = make([][]int, m.C)
	for r := range m.R {
		key := [2]int{m.roomChallenge[r], m.roomBuilding[r]}
		class, ok := classIndex[key]
		if !ok {
			class = len(classes)
			classIndex[key] = class
			classes = append(classes, nil)
		}
		classes[class] = append(classes[class], r)
		classOf[r] = class
		m.roomsOf[m.roomChallenge[r]] = append(m.roomsOf[m.roomChallenge[r]], r)
	}
	for _, rooms := range classes {
		c := m.roomChallenge[rooms[0]]
		m.classesOf[c] = append(m.classesOf[c], rooms)
	}
	m.classOfRoom = make([][]int, m.R)
	for r := range m.R {
		m.classOfRoom[r] = classes[classOf[r]]
	}
	m.buildings = len(buildingIndex)
	return m
}

// noBound is a goal with no lower bound.
var noBound = math.Inf(-1)

// lowerBounds are per internal goal; noBound where nothing useful is known, and
// +Inf where a challenge with presentations has no room.
func lowerBounds(m *model) []float64 {
	busiest := func(sponsorOnly bool) float64 {
		count := make([]int, m.C)
		for t := range m.T {
			if !sponsorOnly || m.taskSponsor[t] {
				count[m.taskChallenge[t]]++
			}
		}
		most := 0.0
		for c := range m.C {
			if count[c] > 0 {
				if len(m.roomsOf[c]) == 0 {
					return math.Inf(1)
				}
				most = max(most, math.Ceil(float64(count[c])/float64(len(m.roomsOf[c]))))
			}
		}
		return most
	}
	chain := func(n int) int {
		if n == 0 {
			return 0
		}
		return n + (n-1)*m.sameGap
	}

	sponsorChain, longestChain, changes := 0, 0, 0
	for _, tasks := range m.entryTasks {
		longestChain = max(longestChain, chain(len(tasks)))
		sponsors := 0
		for _, t := range tasks {
			if m.taskSponsor[t] {
				sponsors++
			}
		}
		sponsorChain = max(sponsorChain, chain(sponsors))
		changes += fewestBuildings(m, tasks) - 1
	}

	sponsorFinish := max(busiest(true), float64(sponsorChain))
	return []float64{
		0,
		sponsorFinish,
		0,
		max(busiest(false), float64(longestChain), sponsorFinish),
		float64(max(0, changes)),
		noBound,
	}
}

// fewestBuildings is the fewest buildings a project's presentations can be spread
// over: the smallest set of buildings that has a room for each of its challenges. A
// project visits each building once at best, so this minus one is the fewest
// building changes it can make.
func fewestBuildings(m *model, tasks []int) int {
	// Exact over subsets while buildings are few; otherwise a safe bound of 1.
	if len(tasks) < 2 || m.buildings > 16 {
		return 1
	}
	options := make([]int, len(tasks))
	for i, t := range tasks {
		for _, r := range m.roomsOf[m.taskChallenge[t]] {
			options[i] |= 1 << m.roomBuilding[r]
		}
	}
	best := math.MaxInt
	for set := 1; set < 1<<m.buildings; set++ {
		ok := true
		for _, mask := range options {
			if mask&set == 0 {
				ok = false
				break
			}
		}
		if ok {
			best = min(best, bits.OnesCount(uint(set)))
			if best == 1 {
				break
			}
		}
	}
	if best == math.MaxInt {
		return 1
	}
	return best
}

// AamoghCPSolver builds a schedule: full cross-building breaks first, and when no
// complete schedule is found that way, the same-building break everywhere, flagged
// as relaxed. Every schedule returned has passed ValidateSchedule; the result also
// says what the bounds proved. It fails only when the schedule it built breaks its
// own rules, which is a bug.
func AamoghCPSolver(in PlanInputs) (SolverResult, error) {
	report := func(bounds []float64, score *scoreVec) SolverStats {
		var stats SolverStats
		for g := range stats.LowerBounds {
			if b := bounds[g+1]; !math.IsInf(b, 0) {
				bound := int(b)
				stats.LowerBounds[g] = &bound
			}
			stats.Proven[g] = score != nil && float64(score[g+1]) == bounds[g+1]
		}
		return stats
	}

	if capacity := CapacityProblems(in); len(capacity) > 0 {
		return SolverResult{PlanResult: PlanResult{Diagnostics: capacity}, Stats: report(lowerBounds(compile(in, false)), nil)}, nil
	}

	keys := make([]string, len(in.Tasks))
	for i, t := range in.Tasks {
		keys[i] = t.key()
	}
	seed := hashOf(strings.Join(keys, "|") + "#" + strconv.Itoa(in.Slots) + ":" + strconv.Itoa(in.SameGap) + ":" + strconv.Itoa(in.CrossGap))
	iterations := min(20_000, 2_000+len(in.Tasks)*12)

	var unplaced []PlanDiagnostic
	var bounds []float64
	for _, relaxed := range []bool{false, true} {
		if relaxed && in.CrossGap == in.SameGap {
			break
		}
		m := compile(in, relaxed)
		bounds = lowerBounds(m)
		b := newBoard(m)
		sweep(m, b)
		score := improve(m, b, bounds, iterations, seed)
		if score[goalUnplaced] > 0 && complete(m, b, generator(seed), completeCells*m.T) {
			score = improve(m, b, bounds, iterations, seed)
		}

		if score[goalUnplaced] > 0 {
			unplaced = nil
			for t := range m.T {
				if b.roomOf[t] < 0 {
					unplaced = append(unplaced, PlanDiagnostic{Kind: DiagnosticUnplaced, EntryID: in.Tasks[t].EntryID, ChallengeID: in.Tasks[t].ChallengeID})
				}
			}
			continue
		}

		placements := b.placements(in)
		check := ValidateSchedule(in, placements, relaxed)
		if !check.Valid {
			return SolverResult{}, errors.New("aamoghCPSolver built a schedule that breaks its own rules: " + strings.Join(check.Errors, " "))
		}
		publicScore := ScoreSchedule(in, placements)
		if publicScore != (PlanScore{score[1], score[2], score[3], score[4], score[5]}) {
			return SolverResult{}, errors.New("aamoghCPSolver scored its schedule differently from scoreSchedule")
		}
		return SolverResult{
			PlanResult: PlanResult{OK: true, Relaxed: len(check.ReducedBreaks) > 0, Placements: placements, Score: publicScore, ReducedBreaks: check.ReducedBreaks},
			Stats:      report(bounds, &score),
		}, nil
	}

	return SolverResult{PlanResult: PlanResult{Diagnostics: unplaced}, Stats: report(bounds, nil)}, nil
}
