// ports: packages/api/src/services/judging/schedule/{judges,cpsat-bridge,advice,board,judge-progress,judge-plan,rebalance}.ts, replayed from what the TypeScript produced (testdata/plan_golden.json.gz)
package schedule

import (
	"compress/gzip"
	"encoding/json"
	"io"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	"github.com/DataScience-GT/query/apps/api/internal/judging"
)

// The golden file holds inputs and what the TypeScript returned for them: seeded
// random events for the judge assigner, the problem files and solution files of the
// CP-SAT bridge, advice, and the board, progress, rebalance and plan helpers. Go must
// give the same, field for field and in the same order. The TypeScript wrote field
// names in camel case, which the decoder matches to the Go ones without regard to
// case. SCHEDULE_PLAN_GOLDEN_FILE replays one other file, the way the differential
// run does with many more cases.

type readOutcome struct {
	OK     bool
	Reason string
	Solution
}

type assignedOutcome struct {
	OK     bool
	Reason string
	Assigned
}

type planGolden struct {
	Assign []struct {
		Inputs     PlanInputs
		Placements []Placement
		Judges     []JudgeInput
		Keep       []JudgeAssignment
		Made       JudgeAssignmentResult
		Checks     []struct {
			Assignment []JudgeAssignment
			Validate   JudgeValidation
			Score      JudgeMetrics
			Shortfalls []JudgeShortfall
		}
	}
	Staff []struct {
		Inputs    PlanInputs
		Judges    []JudgeInput
		Order     string
		ExtraDrop int
		Rooms     []string
	}
	Problems []struct {
		Kind        string
		Inputs      PlanInputs
		Fingerprint string
		Hint        []Placement
		Placements  []Placement
		Judges      []JudgeInput
		Keep        []JudgeAssignment
		Compact     string
		Pretty      string
	}
	Reads []struct {
		Inputs      PlanInputs
		Fingerprint string
		Judges      []JudgeInput
		Text        string
		Result      readOutcome
		Error       string
	}
	AssignReads []struct {
		Inputs     PlanInputs
		Placements []Placement
		Judges     []JudgeInput
		Keep       []JudgeAssignment
		Text       string
		Result     assignedOutcome
		Error      string
	}
	Advice []struct {
		Inputs      PlanInputs
		Result      PlanResult
		Rooms       []AdviceRoom
		Judges      []JudgeInput
		Labels      map[string]string
		SlotMinutes int
		Advice      []Advice
		SlotsNeeded int
	}
	Board []struct {
		Roots        map[string]string
		Appointments []Booked
		Evaluations  []BoardEvaluation
		Now          time.Time
		Standings    []Standing
		Presence     []BoardPresence
		Staffed      []string
	}
	Progress []struct {
		Input struct {
			StartsAt, DeadlineAt time.Time
			AssignedJudgeID      *string
			Slot                 *judging.SlotMinutes
			Evaluations          []struct{ JudgeID string }
			Drafts               []Draft
		}
		Probes []struct {
			Now      time.Time
			Progress string
		}
	}
	ProgressByID []struct {
		Roots        map[string]string
		Appointments []ProgressAppointment
		Evaluations  []BoardEvaluation
		Drafts       []ProgressDraft
		Now          time.Time
		Slot         *judging.SlotMinutes
		Progress     map[string]string
	}
	Absent []struct {
		Judges       []JudgeInput
		Presence     []BoardPresence
		Appointments []Booking
		Now          time.Time
		Absent       []string
		Receivers    []string
	}
	Plan []struct {
		Rooms               []MoveRoom
		SponsorChallengeIDs []string
		Grid                Grid
		Appointments        []SavedAppointment
		JudgeIDs            []string
		Plan                JudgePlan
	}
	Roster []struct {
		Judges     []JudgeRow
		Seats      []GuestSeat
		Challenges []dbq.JudgingChallenge
		Rooms      []PlanRoom
		Roster     Roster
	}
	Changes []struct {
		Appointments []SavedAppointment
		Assignment   []JudgeAssignment
		Changes      []JudgeChange
	}
	Choices []struct {
		Roster      []JudgeInput
		Appointment SavedAppointment
		All         []SavedAppointment
		Choices     []JudgeChoice
	}
	Rebalance []struct {
		Appointments []SavedAppointment
		Here         []string
		Plan         Rebalance
	}
}

func loadPlanGolden(t testing.TB) planGolden {
	t.Helper()
	var raw []byte
	var err error
	if file := os.Getenv("SCHEDULE_PLAN_GOLDEN_FILE"); file != "" {
		raw, err = os.ReadFile(file) //nolint:gosec // G304: the path is a test's.
	} else {
		var f *os.File
		if f, err = os.Open("testdata/plan_golden.json.gz"); err == nil {
			defer func() { _ = f.Close() }()
			var zr *gzip.Reader
			if zr, err = gzip.NewReader(f); err == nil {
				raw, err = io.ReadAll(zr)
			}
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	var g planGolden
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	return g
}

// normal is v as JSON read back, without the nulls, empty lists and empty objects
// that Go and the TypeScript write differently.
func normal(v any) any {
	raw, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	var tree any
	if err := json.Unmarshal(raw, &tree); err != nil {
		panic(err)
	}
	return prune(tree)
}

func prune(v any) any {
	switch v := v.(type) {
	case map[string]any:
		for k, child := range v {
			if v[k] = prune(child); v[k] == nil {
				delete(v, k)
			}
		}
		if len(v) == 0 {
			return nil
		}
	case []any:
		for i := range v {
			v[i] = prune(v[i])
		}
		if len(v) == 0 {
			return nil
		}
	}
	return v
}

// agree fails the test, once per kind, when got is not what the TypeScript returned.
func agree(t *testing.T, failures map[string]int, kind string, n int, got, want any) {
	t.Helper()
	if reflect.DeepEqual(normal(got), normal(want)) {
		return
	}
	failures[kind]++
	if failures[kind] <= 3 {
		g, _ := json.Marshal(normal(got))
		w, _ := json.Marshal(normal(want))
		t.Errorf("%s case %d:\n got  %.1500s\n want %.1500s", kind, n, g, w)
	}
}

func setOf(ids []string) map[string]bool {
	set := map[string]bool{}
	for _, id := range ids {
		set[id] = true
	}
	return set
}

func sortedKeys(set map[string]bool) []string {
	var ids []string
	for id := range set {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

func TestGoldenJudges(t *testing.T) {
	t.Parallel()
	g := loadPlanGolden(t)
	failures := map[string]int{}
	for n, c := range g.Assign {
		agree(t, failures, "assign", n, AssignJudges(c.Inputs, c.Placements, c.Judges, c.Keep), c.Made)
		for k, check := range c.Checks {
			agree(t, failures, "validate", n*10+k, ValidateJudgeAssignment(c.Inputs, c.Placements, c.Judges, check.Assignment), check.Validate)
			agree(t, failures, "score", n*10+k, ScoreJudgeAssignment(c.Inputs, c.Placements, c.Judges, check.Assignment), check.Score)
			agree(t, failures, "shortfalls", n*10+k, JudgeShortfalls(c.Inputs, c.Placements, c.Judges, check.Assignment), check.Shortfalls)
		}
	}
	for n, c := range g.Staff {
		var keepFirst func(a, b PlanRoom) int
		if c.Order == "reverse" {
			keepFirst = func(a, b PlanRoom) int { return -strings.Compare(a.ID, b.ID) }
		}
		var ids []string
		for _, room := range RoomsJudgesCanStaff(c.Inputs, c.Judges, keepFirst, c.ExtraDrop) {
			ids = append(ids, room.ID)
		}
		agree(t, failures, "staff", n, ids, c.Rooms)
	}
	t.Logf("%d assign cases, %d staff cases", len(g.Assign), len(g.Staff))
}

func TestGoldenCPSAT(t *testing.T) {
	t.Parallel()
	g := loadPlanGolden(t)
	failures := map[string]int{}
	for n, c := range g.Problems {
		var problem any
		if c.Kind == "assignment" {
			problem = CPSATAssignmentProblem(c.Inputs, c.Placements, c.Judges, c.Keep)
		} else {
			problem = CPSATProblem(c.Inputs, c.Fingerprint, c.Hint, c.Judges)
		}
		compact, err := ProblemJSON(problem, false)
		if err != nil {
			t.Fatal(err)
		}
		pretty, _ := ProblemJSON(problem, true)
		if string(compact) != c.Compact || string(pretty) != c.Pretty {
			failures["problem"]++
			if failures["problem"] <= 3 {
				t.Errorf("problem case %d (%s):\n got  %.800s\n want %.800s", n, c.Kind, compact, c.Compact)
			}
		}
	}
	skipped := 0
	for n, c := range g.Reads {
		if c.Error != "" {
			skipped++
			continue
		}
		solution, err := ReadCPSATSolution(c.Inputs, c.Fingerprint, c.Text, c.Judges)
		got := readOutcome{OK: err == nil, Solution: solution}
		if err != nil {
			got.Reason = err.Error()
		}
		agree(t, failures, "read", n, got, c.Result)
	}
	for n, c := range g.AssignReads {
		if c.Error != "" {
			skipped++
			continue
		}
		assigned, err := ReadCPSATAssignments(c.Inputs, c.Placements, c.Judges, c.Keep, c.Text)
		got := assignedOutcome{OK: err == nil, Assigned: assigned}
		if err != nil {
			got.Reason = err.Error()
		}
		agree(t, failures, "assignRead", n, got, c.Result)
	}
	t.Logf("%d problems, %d reads, %d assignment reads, %d the TypeScript threw on", len(g.Problems), len(g.Reads), len(g.AssignReads), skipped)
}

func TestGoldenAdvice(t *testing.T) {
	t.Parallel()
	g := loadPlanGolden(t)
	failures := map[string]int{}
	for n, c := range g.Advice {
		labelOf := func(id string) string {
			if label, ok := c.Labels[id]; ok {
				return label
			}
			return id
		}
		got := AdviceFor(AdviceSource{Inputs: c.Inputs, Result: c.Result, Rooms: c.Rooms, Judges: c.Judges, LabelOf: labelOf, SlotMinutes: c.SlotMinutes})
		agree(t, failures, "advice", n, got, c.Advice)
		agree(t, failures, "slotsNeeded", n, SlotsNeeded(c.Inputs), c.SlotsNeeded)
	}
	t.Logf("%d advice cases", len(g.Advice))
}

func TestGoldenBoard(t *testing.T) {
	t.Parallel()
	g := loadPlanGolden(t)
	failures := map[string]int{}
	for n, c := range g.Board {
		rootIDOf := func(id string) string { return c.Roots[id] }
		agree(t, failures, "withStatus", n, WithStatus(c.Appointments, c.Evaluations, rootIDOf, c.Now), c.Standings)
		agree(t, failures, "staffed", n, sortedKeys(StaffedRoomIDs(c.Presence, c.Now)), c.Staffed)
	}
	for n, c := range g.Progress {
		for k, probe := range c.Probes {
			in := ProgressInput{StartsAt: c.Input.StartsAt, DeadlineAt: c.Input.DeadlineAt, AssignedJudgeID: c.Input.AssignedJudgeID, Slot: c.Input.Slot, Drafts: c.Input.Drafts}
			for _, e := range c.Input.Evaluations {
				in.EvaluatedBy = append(in.EvaluatedBy, e.JudgeID)
			}
			agree(t, failures, "progress", n*10+k, JudgeProgress(in, probe.Now), probe.Progress)
		}
	}
	for n, c := range g.ProgressByID {
		rootIDOf := func(id string) string { return c.Roots[id] }
		agree(t, failures, "progressById", n, JudgeProgressByID(c.Appointments, c.Evaluations, c.Drafts, rootIDOf, c.Now, c.Slot), c.Progress)
	}
	t.Logf("%d board, %d progress, %d progress-by-id cases", len(g.Board), len(g.Progress), len(g.ProgressByID))
}

func TestGoldenPlans(t *testing.T) {
	t.Parallel()
	g := loadPlanGolden(t)
	failures := map[string]int{}
	for n, c := range g.Absent {
		absent := AbsentJudgeIDs(c.Judges, c.Presence, c.Appointments, c.Now)
		agree(t, failures, "absent", n, sortedKeys(absent), c.Absent)
		agree(t, failures, "receivers", n, sortedKeys(ReceiverIDs(c.Judges, c.Presence, absent, c.Now)), c.Receivers)
	}
	for n, c := range g.Rebalance {
		agree(t, failures, "rebalance", n, RebalancePlan(c.Appointments, setOf(c.Here)), c.Plan)
	}
	for n, c := range g.Changes {
		agree(t, failures, "changes", n, JudgeChanges(c.Appointments, c.Assignment), c.Changes)
	}
	for n, c := range g.Plan {
		got := JudgePlanOf(JudgePlanSource{Rooms: c.Rooms, SponsorChallengeIDs: setOf(c.SponsorChallengeIDs), Grid: c.Grid, Appointments: c.Appointments, JudgeIDs: setOf(c.JudgeIDs)})
		agree(t, failures, "plan", n, got, c.Plan)
	}
	for n, c := range g.Roster {
		agree(t, failures, "roster", n, RosterOf(RosterSource{Judges: c.Judges, Seats: c.Seats, Challenges: c.Challenges, Rooms: c.Rooms}), c.Roster)
	}
	for n, c := range g.Choices {
		agree(t, failures, "choices", n, JudgeChoices(Roster{Judges: c.Roster}, c.Appointment, c.All), c.Choices)
	}
	t.Logf("%d absent, %d rebalance, %d changes, %d plan, %d roster, %d choices cases", len(g.Absent), len(g.Rebalance), len(g.Changes), len(g.Plan), len(g.Roster), len(g.Choices))
}

// BenchmarkAssignJudges is the assigner on every case of the golden file (an
// SCHEDULE_PLAN_GOLDEN_FILE with large events makes it worth reading).
func BenchmarkAssignJudges(b *testing.B) {
	g := loadPlanGolden(b)
	b.ResetTimer()
	for range b.N {
		for _, c := range g.Assign {
			AssignJudges(c.Inputs, c.Placements, c.Judges, c.Keep)
		}
	}
}
