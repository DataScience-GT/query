// ports: packages/api/src/services/judging/schedule/judges.test.ts
package schedule

import (
	"fmt"
	"math"
	"slices"
	"testing"

	"github.com/DataScience-GT/query/apps/api/internal/judging"
)

var judgesPlan = PlanInputs{
	Rooms: []PlanRoom{
		room("g1", "general", "ENG"),
		room("g2", "general", "ENG"),
		room("g3", "general", "HEC"),
		room("s1", "sponsor", "HEC"),
	},
	Tasks: []PlanTask{
		task("a", "general"), task("b", "general"), task("c", "general"), task("d", "general"),
		task("a", "sponsor"), task("b", "sponsor"),
	},
	Slots:    12,
	SameGap:  1,
	CrossGap: 2,
}

func placed(entryID, challengeID, roomID string, slot int) Placement {
	return Placement{EntryID: entryID, ChallengeID: challengeID, RoomID: roomID, Slot: slot}
}

func member(id string) JudgeInput {
	return JudgeInput{ID: id, Kind: judging.KindMember, ChallengeIDs: []string{"general", "sponsor"}}
}

func memberLimit(id string, limit int) JudgeInput {
	j := member(id)
	j.MaxConsecutive = limit
	return j
}

func guest(id string, roomID *string, challengeIDs ...string) JudgeInput {
	if challengeIDs == nil {
		challengeIDs = []string{"sponsor"}
	}
	return JudgeInput{ID: id, Kind: judging.KindGuest, ChallengeIDs: challengeIDs, RoomID: roomID}
}

func judgeRow(entryID, challengeID, judgeID string) JudgeAssignment {
	return JudgeAssignment{EntryID: entryID, ChallengeID: challengeID, JudgeID: judgeID}
}

var judgesPlacements = []Placement{
	placed("a", "general", "g1", 0),
	placed("b", "general", "g2", 0),
	placed("c", "general", "g1", 3),
	placed("d", "general", "g3", 3),
	placed("a", "sponsor", "s1", 6),
	placed("b", "sponsor", "s1", 7),
}

func members(n int) []JudgeInput {
	var out []JudgeInput
	for i := 1; i <= n; i++ {
		out = append(out, member(fmt.Sprintf("m%d", i)))
	}
	return out
}

func TestMayGradeRefusesAJudgeTheirOwnTeamsProject(t *testing.T) {
	judge := JudgeInput{ID: "m", Kind: judging.KindMember, ChallengeIDs: []string{"general"}, TeamEntryIDs: []string{"own"}}
	if judge.MayGrade("own", "general", "g1") || !judge.MayGrade("other", "general", "g1") {
		t.Error("want every project but their own")
	}
}

func TestMayGrade(t *testing.T) {
	t.Parallel()
	t.Run("lets a member grade the challenges they are given, in any room", func(t *testing.T) {
		judge := member("m")
		judge.ChallengeIDs = []string{"general"}
		if !judge.MayGrade("e", "general", "g2") || judge.MayGrade("e", "sponsor", "s1") {
			t.Fatal("a member grades what they are given, anywhere")
		}
	})
	t.Run("keeps a guest to their own room, and a guest with no room out", func(t *testing.T) {
		if !guest("x", new("s1")).MayGrade("e", "sponsor", "s1") {
			t.Error("a guest grades in their room")
		}
		if guest("x", new("s1")).MayGrade("e", "sponsor", "s2") {
			t.Error("a guest does not grade in another room")
		}
		if guest("x", nil).MayGrade("e", "sponsor", "s1") {
			t.Error("a guest with no room grades nowhere")
		}
	})
}

func TestValidateJudgeAssignment(t *testing.T) {
	t.Parallel()
	check := func(judges []JudgeInput, assignment []JudgeAssignment) JudgeValidation {
		return ValidateJudgeAssignment(judgesPlan, judgesPlacements, judges, assignment)
	}

	t.Run("accepts a judge who keeps every rule, and does not mind presentations left out", func(t *testing.T) {
		result := check([]JudgeInput{member("m1"), guest("g", new("s1"))}, []JudgeAssignment{
			judgeRow("a", "general", "m1"), judgeRow("c", "general", "m1"), judgeRow("a", "sponsor", "g"),
		})
		if !result.Valid || len(result.Problems) != 0 {
			t.Fatalf("got %+v", result)
		}
	})

	t.Run("refuses a challenge or a room the judge may not grade", func(t *testing.T) {
		m1 := member("m1")
		m1.ChallengeIDs = []string{"general"}
		problems := check([]JudgeInput{m1, guest("g", new("s1"))}, []JudgeAssignment{
			judgeRow("a", "sponsor", "m1"), judgeRow("a", "general", "g"),
		}).Problems
		for _, want := range []string{"Judge m1 may not grade a:sponsor: wrong challenge.", "Judge g may not grade a:general: wrong challenge."} {
			if !slices.Contains(problems, want) {
				t.Errorf("no %q in %q", want, problems)
			}
		}
		wrongRoom := check([]JudgeInput{guest("g", new("s1"), "general", "sponsor")}, []JudgeAssignment{judgeRow("a", "general", "g")})
		if want := []string{"Judge g may not grade a:general: wrong room."}; !slices.Equal(wrongRoom.Problems, want) {
			t.Errorf("got %q, want %q", wrongRoom.Problems, want)
		}
	})

	t.Run("refuses unknown presentations and judges, and two judges for one presentation", func(t *testing.T) {
		problems := check([]JudgeInput{member("m1"), member("m2")}, []JudgeAssignment{
			judgeRow("zz", "general", "m1"), judgeRow("a", "general", "nobody"),
			judgeRow("c", "general", "m1"), judgeRow("c", "general", "m2"),
		}).Problems
		for _, want := range []string{"No such presentation: zz:general.", "No such judge: nobody.", "c:general has more than one judge."} {
			if !slices.Contains(problems, want) {
				t.Errorf("no %q in %q", want, problems)
			}
		}
	})

	t.Run("refuses a judge in two rooms at once", func(t *testing.T) {
		problems := check([]JudgeInput{member("m1")}, []JudgeAssignment{judgeRow("a", "general", "m1"), judgeRow("b", "general", "m1")}).Problems
		if want := []string{"Judge m1 is booked twice in slot 1."}; !slices.Equal(problems, want) {
			t.Errorf("got %q, want %q", problems, want)
		}
	})

	t.Run("needs the same-building break to change rooms and the longer one to change buildings", func(t *testing.T) {
		both := func(second Placement) JudgeValidation {
			return ValidateJudgeAssignment(judgesPlan, []Placement{placed("a", "general", "g1", 0), second}, []JudgeInput{member("m1")},
				[]JudgeAssignment{judgeRow("a", "general", "m1"), judgeRow(second.EntryID, second.ChallengeID, "m1")})
		}
		// g1 to g2 is one building: one free slot between (slots 0 and 2).
		if got := both(placed("b", "general", "g2", 1)); len(got.Problems) != 1 {
			t.Errorf("g1 to g2 with no slot between: %+v", got)
		}
		if got := both(placed("b", "general", "g2", 2)); !got.Valid {
			t.Errorf("g1 to g2 with one slot between: %+v", got)
		}
		// g1 to g3 is another building: two free slots between.
		if got := both(placed("b", "general", "g3", 2)); len(got.Problems) != 1 {
			t.Errorf("g1 to g3 with one slot between: %+v", got)
		}
		if got := both(placed("b", "general", "g3", 3)); !got.Valid {
			t.Errorf("g1 to g3 with two slots between: %+v", got)
		}
	})

	t.Run("lets a judge stay in one room without a break, up to the run limit", func(t *testing.T) {
		wide := judgesPlan
		wide.Tasks = nil
		for _, e := range []string{"a", "b", "c", "d", "e", "f"} {
			wide.Tasks = append(wide.Tasks, PlanTask{EntryID: e, ChallengeID: "general"})
		}
		run := func(count int, judge JudgeInput) JudgeValidation {
			var spots []Placement
			var rows []JudgeAssignment
			for slot, e := range []string{"a", "b", "c", "d", "e", "f"}[:count] {
				spots = append(spots, placed(e, "general", "g1", slot))
				rows = append(rows, judgeRow(e, "general", judge.ID))
			}
			return ValidateJudgeAssignment(wide, spots, []JudgeInput{judge}, rows)
		}
		if MaxConsecutive != 4 {
			t.Fatalf("MaxConsecutive = %d", MaxConsecutive)
		}
		if !run(4, member("m1")).Valid {
			t.Error("4 in a row is allowed")
		}
		if want := []string{"Judge m1 grades more than 4 slots in a row."}; !slices.Equal(run(5, member("m1")).Problems, want) {
			t.Errorf("5 in a row: %q", run(5, member("m1")).Problems)
		}
		if !run(5, memberLimit("m1", 5)).Valid {
			t.Error("5 in a row is allowed with a limit of 5")
		}
		if run(6, memberLimit("m1", 2)).Valid {
			t.Error("6 in a row is not allowed with a limit of 2")
		}
	})

	t.Run("allows a free slot to end a run", func(t *testing.T) {
		var spots []Placement
		wide := judgesPlan
		wide.Tasks = nil
		var rows []JudgeAssignment
		for i, slot := range []int{0, 1, 2, 3, 5} {
			e := []string{"a", "b", "c", "d", "e"}[i]
			spots = append(spots, placed(e, "general", "g1", slot))
			wide.Tasks = append(wide.Tasks, PlanTask{EntryID: e, ChallengeID: "general"})
			rows = append(rows, judgeRow(e, "general", "m1"))
		}
		if result := ValidateJudgeAssignment(wide, spots, []JudgeInput{member("m1")}, rows); !result.Valid {
			t.Fatalf("got %+v", result)
		}
	})
}

func TestScoreJudgeAssignment(t *testing.T) {
	t.Parallel()
	// counts what is left out, the loads, the rooms and the parts of the day.
	judges := []JudgeInput{member("m1"), member("m2"), guest("g", new("s1"))}
	m := ScoreJudgeAssignment(judgesPlan, judgesPlacements, judges, []JudgeAssignment{
		judgeRow("a", "general", "m1"), judgeRow("c", "general", "m1"), judgeRow("b", "general", "m2"),
		judgeRow("a", "sponsor", "g"), judgeRow("b", "sponsor", "m2"),
	})
	// Members: 2 against 2; the guest is a pool of one. m1 is in g1 twice.
	if m.Unassigned != 1 || m.MemberOnSponsor != 1 || m.MaxLoad != 2 || m.LoadSpread != 0 || m.Repeats != 1 {
		t.Errorf("got %+v", m)
	}
	for judge, load := range map[string]int{"m1": 2, "m2": 2, "g": 1} {
		if m.Loads[judge] != load {
			t.Errorf("load of %s = %d, want %d", judge, m.Loads[judge], load)
		}
	}
	// m1: g1; m2: g2, s1; g: s1.
	if math.Abs(m.AvgDistinctRooms-4.0/3) > 1e-9 {
		t.Errorf("AvgDistinctRooms = %v", m.AvgDistinctRooms)
	}
}

func TestAssignJudges(t *testing.T) {
	t.Parallel()
	valid := func(t *testing.T, in PlanInputs, spots []Placement, judges []JudgeInput, assignment []JudgeAssignment) {
		t.Helper()
		if result := ValidateJudgeAssignment(in, spots, judges, assignment); !result.Valid {
			t.Fatalf("problems: %q", result.Problems)
		}
	}

	t.Run("gives every presentation a judge who may grade it, keeping the rules", func(t *testing.T) {
		judges := []JudgeInput{member("m1"), member("m2"), guest("g", new("s1"))}
		got := AssignJudges(judgesPlan, judgesPlacements, judges, nil)
		if len(got.Assignment) != len(judgesPlacements) || got.Metrics.Unassigned != 0 {
			t.Fatalf("got %+v", got)
		}
		valid(t, judgesPlan, judgesPlacements, judges, got.Assignment)
	})

	t.Run("leaves sponsor presentations to the sponsor's judge while that judge can take them", func(t *testing.T) {
		judges := []JudgeInput{member("m1"), member("m2"), guest("g", new("s1"))}
		got := AssignJudges(judgesPlan, judgesPlacements, judges, nil)
		var sponsor []string
		for _, r := range got.Assignment {
			if r.ChallengeID == "sponsor" {
				sponsor = append(sponsor, r.JudgeID)
			}
		}
		if !slices.Equal(sponsor, []string{"g", "g"}) || got.Metrics.MemberOnSponsor != 0 {
			t.Fatalf("sponsor judges %q, metrics %+v", sponsor, got.Metrics)
		}
	})

	t.Run("asks a table judge to cover the sponsor when no sponsor judge can", func(t *testing.T) {
		// Both sponsor presentations at once: the one guest can take only one.
		clash := []Placement{placed("a", "sponsor", "s1", 6), placed("b", "sponsor", "s1", 7), placed("a", "general", "g1", 0)}
		got := AssignJudges(judgesPlan, clash, []JudgeInput{member("m1"), guest("g", new("s1"))}, nil)
		// Back to back in one room needs no break: the guest takes both.
		guests := 0
		for _, r := range got.Assignment {
			if r.JudgeID == "g" {
				guests++
			}
		}
		if guests != 2 || got.Metrics.MemberOnSponsor != 0 {
			t.Fatalf("guest has %d, metrics %+v", guests, got.Metrics)
		}

		together := []Placement{placed("a", "sponsor", "s1", 6), placed("b", "sponsor", "s2", 6)}
		withTwoRooms := judgesPlan
		withTwoRooms.Rooms = append(slices.Clone(judgesPlan.Rooms), room("s2", "sponsor", "HEC"))
		result := AssignJudges(withTwoRooms, together, []JudgeInput{member("m1"), guest("g", new("s1"))}, nil)
		if result.Metrics.Unassigned != 0 || result.Metrics.MemberOnSponsor != 1 {
			t.Fatalf("metrics %+v", result.Metrics)
		}
		for _, r := range result.Assignment {
			if r.EntryID == "b" && r.JudgeID != "m1" {
				t.Errorf("b is judged by %s, want m1", r.JudgeID)
			}
		}
	})

	t.Run("evens the load between judges of one pool", func(t *testing.T) {
		var only []Placement
		for _, p := range judgesPlacements {
			if p.ChallengeID == "general" {
				only = append(only, p)
			}
		}
		got := AssignJudges(judgesPlan, only, members(2), nil)
		if got.Metrics.Loads["m1"] != 2 || got.Metrics.Loads["m2"] != 2 || got.Metrics.MaxLoad != 2 || got.Metrics.LoadSpread != 0 {
			t.Fatalf("metrics %+v", got.Metrics)
		}
	})

	t.Run("spreads one judge over rooms and over the day", func(t *testing.T) {
		wide := judgesPlan
		wide.SameGap, wide.CrossGap, wide.Slots = 0, 0, 8
		wide.Tasks = nil
		for _, e := range []string{"a", "b", "c", "d"} {
			wide.Tasks = append(wide.Tasks, PlanTask{EntryID: e, ChallengeID: "general"})
		}
		// Two presentations in each of two rooms, early then late.
		spots := []Placement{placed("a", "general", "g1", 0), placed("b", "general", "g2", 1), placed("c", "general", "g1", 6), placed("d", "general", "g2", 7)}
		got := AssignJudges(wide, spots, members(2), nil)
		m := got.Metrics
		// Each judge sees both rooms and both ends of the day.
		if m.Loads["m1"] != 2 || m.Loads["m2"] != 2 || m.Repeats != 0 || m.AvgDistinctRooms != 2 || m.DayPartsCovered != 4 {
			t.Fatalf("metrics %+v", m)
		}
		who := map[string]bool{}
		for _, r := range got.Assignment {
			who[r.JudgeID] = true
		}
		if len(who) != 2 {
			t.Errorf("judges used: %v", who)
		}
	})

	t.Run("reports the slot where judges run out", func(t *testing.T) {
		rush := []Placement{placed("a", "general", "g1", 0), placed("b", "general", "g2", 0), placed("c", "general", "g3", 0)}
		judges := members(2)
		got := AssignJudges(judgesPlan, rush, judges, nil)
		if got.Metrics.Unassigned != 1 {
			t.Fatalf("metrics %+v", got.Metrics)
		}
		shortfalls := JudgeShortfalls(judgesPlan, rush, judges, got.Assignment)
		if want := []JudgeShortfall{{Slot: 0, ChallengeID: "general", Presentations: 3, JudgesFree: 2}}; !slices.Equal(shortfalls, want) {
			t.Fatalf("got %+v", shortfalls)
		}
		if got, want := DescribeShortfall(shortfalls[0], "General"), "Slot 1: 3 presentations in General, only 2 judges free"; got != want {
			t.Errorf("got %q, want %q", got, want)
		}
		if got, want := DescribeShortfall(JudgeShortfall{Slot: 4, ChallengeID: "x", Presentations: 1, JudgesFree: 1}, "Acme"), "Slot 5: 1 presentation in Acme, only 1 judge free"; got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})

	t.Run("does not count a judge who cannot walk there as free", func(t *testing.T) {
		// m1 grades in ENG at slot 0; slot 1 is HEC and needs two free slots.
		spots := []Placement{placed("a", "general", "g1", 0), placed("b", "general", "g3", 1)}
		judges := []JudgeInput{member("m1")}
		got := AssignJudges(judgesPlan, spots, judges, nil)
		if len(got.Assignment) != 1 {
			t.Fatalf("got %+v", got.Assignment)
		}
		slot := 0
		if got.Assignment[0].EntryID == "a" {
			slot = 1
		}
		want := []JudgeShortfall{{Slot: slot, ChallengeID: "general", Presentations: 1, JudgesFree: 0}}
		if shortfalls := JudgeShortfalls(judgesPlan, spots, judges, got.Assignment); !slices.Equal(shortfalls, want) {
			t.Errorf("got %+v, want %+v", shortfalls, want)
		}
	})

	t.Run("keeps assignments it is told to keep, and plans around them", func(t *testing.T) {
		var only []Placement
		for _, p := range judgesPlacements {
			if p.ChallengeID == "general" {
				only = append(only, p)
			}
		}
		keep := []JudgeAssignment{judgeRow("a", "general", "m1"), judgeRow("c", "general", "m1")}
		got := AssignJudges(judgesPlan, only, members(2), keep)
		if len(got.Assignment) != 4 {
			t.Fatalf("got %+v", got.Assignment)
		}
		for _, k := range keep {
			if !slices.Contains(got.Assignment, k) {
				t.Errorf("%+v was not kept", k)
			}
		}
		// b and d share a slot with the kept ones, so only m2 is free for them.
		for _, r := range got.Assignment {
			if (r.EntryID == "b" || r.EntryID == "d") && r.JudgeID != "m2" {
				t.Errorf("%s is judged by %s, want m2", r.EntryID, r.JudgeID)
			}
		}
	})

	t.Run("gives the same answer however its inputs are ordered", func(t *testing.T) {
		judges := []JudgeInput{member("m1"), member("m2"), member("m3"), guest("g", new("s1"))}
		first := AssignJudges(judgesPlan, judgesPlacements, judges, nil)
		reversedSpots := slices.Clone(judgesPlacements)
		slices.Reverse(reversedSpots)
		reversedJudges := slices.Clone(judges)
		slices.Reverse(reversedJudges)
		again := AssignJudges(judgesPlan, reversedSpots, reversedJudges, nil)
		if !slices.Equal(again.Assignment, first.Assignment) {
			t.Errorf("assignment %+v, want %+v", again.Assignment, first.Assignment)
		}
		if fmt.Sprint(again.Metrics) != fmt.Sprint(first.Metrics) {
			t.Errorf("metrics %+v, want %+v", again.Metrics, first.Metrics)
		}
	})

	t.Run("assigns nothing without judges", func(t *testing.T) {
		got := AssignJudges(judgesPlan, judgesPlacements, nil, nil)
		if len(got.Assignment) != 0 || got.Metrics.Unassigned != len(judgesPlacements) || got.Metrics.AvgDistinctRooms != 0 {
			t.Fatalf("got %+v", got)
		}
	})
}

// judgeLCG is a small deterministic generator, so these cases never change between runs.
func judgeLCG(seed uint32) func(n int) int {
	state := seed
	return func(n int) int {
		state = state*1664525 + 1013904223
		return int(state % uint32(n)) //nolint:gosec // G115: n is a small count.
	}
}

func randomCase(seed uint32) (PlanInputs, []Placement, []JudgeInput) {
	next := judgeLCG(seed)
	rooms := []PlanRoom{room("r1", "c1", "A"), room("r2", "c1", "A"), room("r3", "c1", "B"), room("r4", "c2", "B")}
	const slots = 8
	taken := map[string]bool{}
	var spots []Placement
	for n := range 7 {
		r := rooms[next(len(rooms))]
		slot := next(slots)
		cell := fmt.Sprintf("%s@%d", r.ID, slot)
		if taken[cell] {
			continue
		}
		taken[cell] = true
		spots = append(spots, placed(fmt.Sprintf("e%d", n), r.ChallengeID, r.ID, slot))
	}
	judges := []JudgeInput{
		{ID: "m1", Kind: judging.KindMember, ChallengeIDs: []string{"c1", "c2"}},
		{ID: "m2", Kind: judging.KindMember, ChallengeIDs: []string{"c1", "c2"}},
		{ID: "g4", Kind: judging.KindGuest, ChallengeIDs: []string{"c2"}, RoomID: new("r4")},
	}
	plan := PlanInputs{Rooms: rooms, Slots: slots}
	for _, p := range spots {
		plan.Tasks = append(plan.Tasks, PlanTask{EntryID: p.EntryID, ChallengeID: p.ChallengeID, Sponsor: p.ChallengeID == "c2"})
	}
	plan.SameGap = next(2)
	plan.CrossGap = max(1+next(2), plan.SameGap)
	return plan, spots, judges
}

// fewestLeftOut is the fewest presentations any valid assignment leaves without a judge.
func fewestLeftOut(plan PlanInputs, spots []Placement, judges []JudgeInput) int {
	best := len(spots)
	var rows []JudgeAssignment
	var try func(i int)
	try = func(i int) {
		if i == len(spots) {
			best = min(best, len(spots)-len(rows))
			return
		}
		try(i + 1)
		p := spots[i]
		for _, judge := range judges {
			if !judge.MayGrade(p.EntryID, p.ChallengeID, p.RoomID) {
				continue
			}
			rows = append(rows, judgeRow(p.EntryID, p.ChallengeID, judge.ID))
			if ValidateJudgeAssignment(plan, spots, judges, rows).Valid {
				try(i + 1)
			}
			rows = rows[:len(rows)-1]
		}
	}
	try(0)
	return best
}

func TestAssignJudgesAgainstEveryPossibility(t *testing.T) {
	t.Parallel()
	// keeps the rules and leaves out no more than it must
	for seed := uint32(1); seed <= 40; seed++ {
		plan, spots, judges := randomCase(seed)
		result := AssignJudges(plan, spots, judges, nil)
		if problems := ValidateJudgeAssignment(plan, spots, judges, result.Assignment).Problems; len(problems) != 0 {
			t.Errorf("seed %d: %q", seed, problems)
		}
		if want := fewestLeftOut(plan, spots, judges); result.Metrics.Unassigned != want {
			t.Errorf("seed %d: %d left out, the fewest possible is %d", seed, result.Metrics.Unassigned, want)
		}
	}
}

func TestRoomsJudgesCanStaff(t *testing.T) {
	t.Parallel()
	ids := func(rooms []PlanRoom) []string {
		var out []string
		for _, r := range rooms {
			out = append(out, r.ID)
		}
		return out
	}
	staff := func(in PlanInputs, judges []JudgeInput, keepFirst func(a, b PlanRoom) int, extraDrop int) []string {
		return ids(RoomsJudgesCanStaff(in, judges, keepFirst, extraDrop))
	}
	check := func(t *testing.T, got []string, want ...string) {
		t.Helper()
		if !slices.Equal(got, want) {
			t.Errorf("got %q, want %q", got, want)
		}
	}

	t.Run("keeps every room when the members can staff them all", func(t *testing.T) {
		// Five members each sit four slots in five: four at a time.
		check(t, staff(judgesPlan, members(5), nil, 0), "g1", "g2", "g3", "s1")
	})
	t.Run("leaves out extra tables on request, never below what the presentations need", func(t *testing.T) {
		check(t, staff(judgesPlan, members(5), nil, 1), "g1", "g2", "s1")
		// 4 general presentations over 12 slots need one table; sponsors stay.
		check(t, staff(judgesPlan, members(5), nil, 9), "g1", "s1")
	})
	t.Run("leaves out the last general tables the members cannot staff", func(t *testing.T) {
		// Four members: three at a time, so one of the four rooms goes.
		check(t, staff(judgesPlan, members(4), nil, 0), "g1", "g2", "s1")
	})
	t.Run("never leaves out a sponsor room, or a room a guest staffs", func(t *testing.T) {
		check(t, staff(judgesPlan, append(members(3), guest("x", new("g3"), "general")), nil, 0), "g1", "g3", "s1")
		check(t, staff(judgesPlan, members(1), nil, 0), "g1", "s1")
	})
	t.Run("keeps enough tables for every general presentation", func(t *testing.T) {
		// Four general presentations in two slots need two tables.
		short := judgesPlan
		short.Slots = 2
		check(t, staff(short, members(1), nil, 0), "g1", "g2", "s1")
	})
	t.Run("keeps the rooms keepFirst puts first", func(t *testing.T) {
		reverse := func(a, b PlanRoom) int { return -compareRooms(a, b) }
		check(t, staff(judgesPlan, members(4), reverse, 0), "g2", "g3", "s1")
	})
	t.Run("keeps every room before any member judge is added", func(t *testing.T) {
		got := RoomsJudgesCanStaff(judgesPlan, []JudgeInput{guest("x", new("s1"))}, nil, 0)
		if &got[0] != &judgesPlan.Rooms[0] {
			t.Error("want the plan's own rooms")
		}
	})
	t.Run("counts a judge's own run limit", func(t *testing.T) {
		// Four members who rest every other slot staff two rooms at once.
		var resting []JudgeInput
		for _, j := range members(4) {
			j.MaxConsecutive = 1
			resting = append(resting, j)
		}
		check(t, staff(judgesPlan, resting, nil, 0), "g1", "s1")
	})
}
