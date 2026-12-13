// ports: packages/api/src/services/judging/schedule/cpsat-bridge.test.ts
package schedule

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/DataScience-GT/query/apps/api/internal/judging"
)

var bridgePlan = PlanInputs{
	Rooms: []PlanRoom{room("g1", "general", "ENG"), room("g2", "general", "HEC"), room("s1", "sp1", "HEC")},
	Tasks: []PlanTask{
		{EntryID: "a", ChallengeID: "general"}, {EntryID: "a", ChallengeID: "sp1", Sponsor: true},
		{EntryID: "b", ChallengeID: "general"}, {EntryID: "b", ChallengeID: "sp1", Sponsor: true},
		{EntryID: "c", ChallengeID: "general"},
	},
	Slots:    4,
	SameGap:  1,
	CrossGap: 2,
}

// What `uv run cpsat.py problem.json --workers 1` wrote for CPSATProblem(plan,
// "fp-test"), verbatim apart from the timing.
var bridgePlacements = []Placement{
	placed("a", "general", "g2", 2),
	placed("a", "sp1", "s1", 0),
	placed("b", "general", "g2", 3),
	placed("b", "sp1", "s1", 1),
	placed("c", "general", "g2", 0),
}

func placementMaps(rows []Placement) []map[string]any {
	out := make([]map[string]any, len(rows))
	for i, p := range rows {
		out[i] = map[string]any{"entryId": p.EntryID, "challengeId": p.ChallengeID, "roomId": p.RoomID, "slot": p.Slot}
	}
	return out
}

func assignmentMaps(rows []JudgeAssignment) []map[string]any {
	out := make([]map[string]any, len(rows))
	for i, a := range rows {
		out[i] = map[string]any{"entryId": a.EntryID, "challengeId": a.ChallengeID, "judgeId": a.JudgeID}
	}
	return out
}

func bridgeSolution() map[string]any {
	return map[string]any{
		"format": "query-judging-schedule-solution", "version": 1, "fingerprint": "fp-test",
		"status": "optimal", "relaxed": false,
		"objective":  map[string]any{"sponsorFinish": 2, "sponsorIdle": 0, "finish": 4, "buildingChanges": 0, "breakSlots": 2},
		"placements": placementMaps(bridgePlacements),
		"reasons":    []string{},
		"solver":     map[string]any{"name": "cp-sat", "ortools": "9.15.6755", "seconds": 0},
	}
}

// with is solution with the keys in over set; a nil value removes the key.
func with(solution map[string]any, over map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range solution {
		out[k] = v
	}
	for k, v := range over {
		if v == nil {
			delete(out, k)
		} else {
			out[k] = v
		}
	}
	return out
}

func text(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}

// sameJSON says whether a and b are the same JSON, whatever the order of their keys.
func sameJSON(a, b any) bool {
	var x, y any
	return json.Unmarshal([]byte(text(a)), &x) == nil && json.Unmarshal([]byte(text(b)), &y) == nil && reflect.DeepEqual(x, y)
}

func readSolution(value any, fingerprint string) (Solution, error) {
	return ReadCPSATSolution(bridgePlan, fingerprint, text(value), nil)
}

func TestCPSATProblem(t *testing.T) {
	t.Parallel()
	t.Run("writes the file cpsat.py reads, rooms marked by their challenge", func(t *testing.T) {
		problem := CPSATProblem(bridgePlan, "fp-test", nil, nil)
		if problem.Format != "query-judging-schedule-problem" || problem.Version != 1 || problem.Fingerprint != "fp-test" ||
			problem.SlotCount != 4 || problem.SameGap != 1 || problem.CrossGap != 2 {
			t.Errorf("got %+v", problem.problemHead)
		}
		var sponsors []bool
		for _, r := range problem.Rooms {
			sponsors = append(sponsors, r.Sponsor)
		}
		if !slices.Equal(sponsors, []bool{false, false, true}) || len(problem.Tasks) != 5 {
			t.Errorf("room sponsors %v, %d tasks", sponsors, len(problem.Tasks))
		}
		// A file without judges is still the version-1 file it always was.
		raw, _ := ProblemJSON(problem, false)
		for _, key := range []string{"hint", "judges", "assignmentHint"} {
			if strings.Contains(string(raw), `"`+key+`"`) {
				t.Errorf("%s is in %s", key, raw)
			}
		}
	})

	t.Run("passes a starting schedule along as the hint", func(t *testing.T) {
		problem := CPSATProblem(bridgePlan, "fp-test", bridgePlacements, nil)
		if !sameJSON(problem.Hint, placementMaps(bridgePlacements)) {
			t.Errorf("hint %s", text(problem.Hint))
		}
	})
}

func TestReadCPSATSolution(t *testing.T) {
	t.Parallel()
	t.Run("accepts what the script wrote and scores it by the portal's rules", func(t *testing.T) {
		got, err := readSolution(bridgeSolution(), "fp-test")
		if err != nil || got.Status != "optimal" || got.Relaxed || got.Score != (PlanScore{2, 0, 4, 0, -2}) {
			t.Fatalf("got %+v, %v", got, err)
		}
	})

	t.Run("agrees with AamoghCPSolver on the optimum", func(t *testing.T) {
		ours, err := AamoghCPSolver(bridgePlan)
		theirs, readErr := readSolution(bridgeSolution(), "fp-test")
		if err != nil || !ours.OK || readErr != nil {
			t.Fatalf("both should solve this: %v, %+v, %v", err, ours.PlanResult, readErr)
		}
		if ours.Score != theirs.Score {
			t.Errorf("ours %v, theirs %v", ours.Score, theirs.Score)
		}
	})

	t.Run("refuses a solution to a problem that has since changed", func(t *testing.T) {
		if _, err := readSolution(bridgeSolution(), "fp-now"); err == nil {
			t.Fatal("want a refusal")
		}
	})

	t.Run("refuses files that are not a solution", func(t *testing.T) {
		if _, err := ReadCPSATSolution(bridgePlan, "fp-test", "not json", nil); err == nil {
			t.Error("not json")
		}
		if _, err := readSolution(map[string]any{"hello": "world"}, "fp-test"); err == nil {
			t.Error("hello world")
		}
	})

	t.Run("explains a proof of infeasibility and a timeout", func(t *testing.T) {
		_, err := readSolution(with(bridgeSolution(), map[string]any{"status": "infeasible", "placements": []any{}, "reasons": []string{"sp1: 3 presentations but only 2 room slots"}}), "fp-test")
		if err == nil || !strings.Contains(err.Error(), "sp1: 3 presentations") {
			t.Errorf("infeasible: %v", err)
		}
		_, err = readSolution(with(bridgeSolution(), map[string]any{"status": "unknown", "placements": []any{}}), "fp-test")
		if err == nil || !strings.Contains(err.Error(), "--time-limit") {
			t.Errorf("unknown: %v", err)
		}
	})

	t.Run("re-checks the rules instead of trusting the file", func(t *testing.T) {
		doubleBooked := slices.Clone(bridgePlacements)
		doubleBooked[4].Slot = 2
		_, err := readSolution(with(bridgeSolution(), map[string]any{"placements": placementMaps(doubleBooked)}), "fp-test")
		if err == nil || !strings.Contains(err.Error(), "double-booked") {
			t.Errorf("got %v", err)
		}
	})

	t.Run("flags a schedule that only works with shortened breaks", func(t *testing.T) {
		// a walks from HEC at slot 0 to ENG at slot 2: one empty slot, needs two.
		shortened := slices.Clone(bridgePlacements)
		shortened[0].RoomID = "g1"
		got, err := readSolution(with(bridgeSolution(), map[string]any{"placements": placementMaps(shortened)}), "fp-test")
		if err != nil || !got.Relaxed || len(got.ReducedBreaks) != 1 {
			t.Fatalf("got %+v, %v", got, err)
		}
	})

	t.Run("still reads a version-1 file written before judges", func(t *testing.T) {
		got, err := readSolution(bridgeSolution(), "fp-test")
		if err != nil || got.Judging.Source != SourceInApp || len(got.Judging.Assignments) != 0 {
			t.Fatalf("got %+v, %v", got.Judging, err)
		}
	})
}

var bridgeJudges = []JudgeInput{
	{ID: "m1", Kind: judging.KindMember, ChallengeIDs: []string{"general", "sp1"}},
	{ID: "m2", Kind: judging.KindMember, ChallengeIDs: []string{"general", "sp1"}},
	{ID: "gs", Kind: judging.KindGuest, ChallengeIDs: []string{"sp1"}, RoomID: ptr("s1")},
}

var judgedPlacements = []Placement{
	placed("a", "general", "g2", 2),
	placed("a", "sp1", "s1", 0),
	placed("b", "general", "g2", 3),
	placed("b", "sp1", "s1", 1),
	placed("c", "general", "g2", 1),
}

var judgedAssignments = []JudgeAssignment{
	judgeRow("a", "general", "m1"),
	judgeRow("a", "sp1", "gs"),
	judgeRow("b", "general", "m2"),
	judgeRow("b", "sp1", "gs"),
	judgeRow("c", "general", "m2"),
}

// What `uv run cpsat.py problem.json --workers 1` wrote for CPSATProblem(plan,
// "fp-test", nil, bridgeJudges), verbatim apart from the timing.
func judgedSolution() map[string]any {
	return with(bridgeSolution(), map[string]any{
		"objective":        map[string]any{"judgeShortfall": 0, "sponsorFinish": 2, "sponsorIdle": 0, "finish": 4, "buildingChanges": 0, "breakSlots": 2},
		"placements":       placementMaps(judgedPlacements),
		"assignmentStatus": "optimal",
		"judging":          map[string]any{"unassigned": 0, "memberOnSponsor": 0, "maxLoad": 2, "loadSpread": 1, "repeats": 2, "dayPartsCovered": 5, "avgDistinctRooms": 1.0},
		"assignments":      assignmentMaps(judgedAssignments),
	})
}

func readJudged(value any, now []JudgeInput) (Solution, error) {
	return ReadCPSATSolution(bridgePlan, "fp-test", text(value), now)
}

func TestCPSATProblemWithJudges(t *testing.T) {
	t.Parallel()
	t.Run("lists the judges with their run limit", func(t *testing.T) {
		problem := CPSATProblem(bridgePlan, "fp-test", nil, bridgeJudges)
		want := `[{"id":"m1","kind":"member","challengeIds":["general","sp1"],"roomId":null,"maxConsecutive":4},` +
			`{"id":"m2","kind":"member","challengeIds":["general","sp1"],"roomId":null,"maxConsecutive":4},` +
			`{"id":"gs","kind":"guest","challengeIds":["sp1"],"roomId":"s1","maxConsecutive":4}]`
		if text(problem.Judges) != want {
			t.Errorf("judges %s", text(problem.Judges))
		}
		if problem.AssignmentHint != nil {
			t.Error("no hint, so no assignment hint")
		}
		if got := CPSATProblem(bridgePlan, "fp-test", nil, nil); got.Judges != nil {
			t.Error("no judges, so no judges key")
		}
	})

	t.Run("sends where the in-app assignment would put the judges for a hint", func(t *testing.T) {
		judges := slices.Clone(bridgeJudges)
		judges[0].MaxConsecutive = 2
		problem := CPSATProblem(bridgePlan, "fp-test", judgedPlacements, judges)
		if problem.Judges[0].MaxConsecutive != 2 {
			t.Errorf("limit %d", problem.Judges[0].MaxConsecutive)
		}
		if problem.AssignmentHint == nil || len(*problem.AssignmentHint) != 5 {
			t.Fatalf("hint %+v", problem.AssignmentHint)
		}
		who := map[string]bool{}
		for _, h := range *problem.AssignmentHint {
			who[h.JudgeID] = true
		}
		if len(who) != 3 || !who["m1"] || !who["m2"] || !who["gs"] {
			t.Errorf("judges %v", who)
		}
	})
}

func TestReadCPSATSolutionWithJudges(t *testing.T) {
	t.Parallel()
	t.Run("takes the judges the script chose, once they pass the rules", func(t *testing.T) {
		got, err := readJudged(judgedSolution(), bridgeJudges)
		if err != nil || got.Judging.Source != SourceCPSAT || !slices.Equal(got.Judging.Assignments, judgedAssignments) {
			t.Fatalf("got %+v, %v", got.Judging, err)
		}
		if m := got.Judging.Metrics; m.Unassigned != 0 || m.MaxLoad != 2 || m.LoadSpread != 1 || m.Repeats != 2 {
			t.Errorf("metrics %+v", m)
		}
	})

	t.Run("assigns the judges itself when the file has none", func(t *testing.T) {
		got, err := readJudged(with(judgedSolution(), map[string]any{"assignments": nil}), bridgeJudges)
		if err != nil {
			t.Fatal(err)
		}
		if got.Judging.Source != SourceInApp || got.Judging.Metrics.Unassigned != 0 || len(got.Judging.Assignments) != 5 {
			t.Errorf("got %+v", got.Judging)
		}
	})

	t.Run("assigns the judges itself when the file's break the rules for the judges now", func(t *testing.T) {
		// The guest has since gone: gs is not among the judges any more.
		got, err := readJudged(judgedSolution(), bridgeJudges[:2])
		if err != nil {
			t.Fatal(err)
		}
		if got.Judging.Source != SourceInApp {
			t.Errorf("source %s", got.Judging.Source)
		}
		for _, a := range got.Judging.Assignments {
			if a.JudgeID == "gs" {
				t.Errorf("%+v", a)
			}
		}
	})

	t.Run("assigns the judges itself when the file puts one judge in two places", func(t *testing.T) {
		clashing := slices.Clone(judgedAssignments)
		clashing[4].JudgeID = "gs"
		got, err := readJudged(with(judgedSolution(), map[string]any{"assignments": assignmentMaps(clashing)}), bridgeJudges)
		if err != nil || got.Judging.Source != SourceInApp {
			t.Fatalf("got %+v, %v", got.Judging, err)
		}
	})

	t.Run("leaves presentations without a judge rather than refuse the schedule", func(t *testing.T) {
		got, err := readJudged(judgedSolution(), nil)
		if err != nil || len(got.Judging.Assignments) != 0 || got.Judging.Metrics.Unassigned != 5 {
			t.Fatalf("got %+v, %v", got.Judging, err)
		}
	})
}

func TestAssigningJudgesToAScheduleAlreadyMade(t *testing.T) {
	t.Parallel()
	keep := []JudgeAssignment{judgeRow("c", "general", "m1")}
	problem := CPSATAssignmentProblem(bridgePlan, judgedPlacements, bridgeJudges, keep)
	answer := func(over map[string]any) string {
		return text(with(judgedSolution(), with(map[string]any{
			"fingerprint": problem.Fingerprint,
			"assignments": assignmentMaps([]JudgeAssignment{
				judgeRow("c", "general", "m1"), judgeRow("a", "general", "m2"), judgeRow("a", "sp1", "gs"),
				judgeRow("b", "general", "m2"), judgeRow("b", "sp1", "gs"),
			}),
		}, over)))
	}
	read := func(text string, kept []JudgeAssignment) (Assigned, error) {
		return ReadCPSATAssignments(bridgePlan, judgedPlacements, bridgeJudges, kept, text)
	}

	t.Run("writes the schedule, the judges and what to keep into the problem", func(t *testing.T) {
		if !sameJSON(problem.Placements, placementMaps(judgedPlacements)) || !sameJSON(problem.Locked, assignmentMaps(keep)) ||
			len(problem.Judges) != 3 || len(problem.AssignmentHint) != 5 {
			t.Errorf("got %s", text(problem))
		}
		if got := CPSATAssignmentProblem(bridgePlan, judgedPlacements, bridgeJudges, nil); got.Locked != nil {
			t.Error("nothing kept, so no locked key")
		}
	})

	t.Run("reads the assignments, scored", func(t *testing.T) {
		got, err := read(answer(nil), keep)
		if err != nil || got.Status != "optimal" || got.Metrics.Unassigned != 0 || got.Metrics.MemberOnSponsor != 0 {
			t.Fatalf("got %+v, %v", got, err)
		}
	})

	t.Run("refuses an answer for another schedule", func(t *testing.T) {
		if _, err := read(answer(map[string]any{"fingerprint": "fp-test"}), keep); err == nil {
			t.Fatal("want a refusal")
		}
	})

	t.Run("refuses a proof that nothing fits and a timeout", func(t *testing.T) {
		for _, status := range []string{"infeasible", "unknown"} {
			if _, err := read(answer(map[string]any{"status": status}), keep); err == nil {
				t.Errorf("%s: want a refusal", status)
			}
		}
	})

	t.Run("refuses an answer with no assignments or no JSON", func(t *testing.T) {
		for _, bad := range []string{answer(map[string]any{"assignments": nil}), "nope", "{}"} {
			if _, err := read(bad, keep); err == nil {
				t.Errorf("%s: want a refusal", bad)
			}
		}
	})

	t.Run("refuses assignments that break a rule", func(t *testing.T) {
		// m1 at a:sp1 (slot 0) and c:general (slot 1) in different buildings.
		_, err := read(answer(map[string]any{"assignments": assignmentMaps([]JudgeAssignment{judgeRow("c", "general", "m1"), judgeRow("a", "sp1", "m1")})}), keep)
		if err == nil || !strings.Contains(err.Error(), "against the rules") {
			t.Errorf("got %v", err)
		}
	})

	t.Run("refuses an answer that moves what it was told to keep", func(t *testing.T) {
		_, err := read(answer(map[string]any{"assignments": assignmentMaps([]JudgeAssignment{judgeRow("c", "general", "m2"), judgeRow("a", "general", "m1")})}), keep)
		if err == nil || !strings.Contains(err.Error(), "keep") {
			t.Errorf("got %v", err)
		}
	})

	t.Run("does not blame the script for a rule the kept assignments already broke", func(t *testing.T) {
		// m1 kept at b:sp1 (slot 1, HEC) and c:general (slot 1, HEC): two places at
		// once, so before CP-SAT ran.
		hasty := []JudgeAssignment{judgeRow("b", "sp1", "m1"), judgeRow("c", "general", "m1")}
		text := answer(map[string]any{"assignments": assignmentMaps(append(slices.Clone(hasty),
			judgeRow("a", "general", "m2"), judgeRow("a", "sp1", "gs"), judgeRow("b", "general", "m2")))})
		if _, err := read(text, hasty); err != nil {
			t.Errorf("got %v", err)
		}
	})
}
