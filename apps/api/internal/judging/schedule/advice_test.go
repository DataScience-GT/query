// ports: packages/api/src/services/judging/schedule/advice.test.ts
package schedule

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/DataScience-GT/query/apps/api/internal/judging"
)

var adviceLabels = map[string]string{"gen": "General", "spon": "Sponsor Alpha"}

func adviceLabel(id string) string {
	if label, ok := adviceLabels[id]; ok {
		return label
	}
	return id
}

func adviceRoom(id, challengeID, name string, table bool, building ...string) AdviceRoom {
	buildingID := "ENG"
	if len(building) > 0 {
		buildingID = building[0]
	}
	return AdviceRoom{PlanRoom: PlanRoom{ID: id, ChallengeID: challengeID, BuildingID: buildingID}, Name: name, Table: table}
}

func adviceTask(entryID, challengeID string) PlanTask {
	return PlanTask{EntryID: entryID, ChallengeID: challengeID, Sponsor: challengeID != "gen"}
}

func adviceSolved(placements ...Placement) PlanResult {
	return PlanResult{OK: true, Placements: placements}
}

func tableJudges(n int) []JudgeInput {
	var out []JudgeInput
	for i := range n {
		out = append(out, JudgeInput{ID: fmt.Sprintf("m%d", i), Kind: judging.KindMember, ChallengeIDs: []string{"gen", "spon", "s0", "s1", "s2", "s3"}})
	}
	return out
}

func planRooms(rooms []AdviceRoom) []PlanRoom {
	var out []PlanRoom
	for _, r := range rooms {
		out = append(out, r.PlanRoom)
	}
	return out
}

func advise(in PlanInputs, result PlanResult, rooms []AdviceRoom, judges []JudgeInput) []Advice {
	return AdviceFor(AdviceSource{Inputs: in, Result: result, Rooms: rooms, Judges: judges, LabelOf: adviceLabel, SlotMinutes: 10})
}

func kinds(advice []Advice) []string {
	var out []string
	for _, a := range advice {
		out = append(out, a.Kind)
	}
	return out
}

func entries(prefix string, n int) []string {
	var out []string
	for i := range n {
		out = append(out, fmt.Sprintf("%s%d", prefix, i))
	}
	return out
}

func TestSlotsNeeded(t *testing.T) {
	t.Parallel()
	// is the larger of a challenge's crowding and a project's own presentations with breaks
	in := PlanInputs{
		Rooms:   []PlanRoom{room("r1", "gen", "ENG"), room("r2", "gen", "ENG")},
		Tasks:   []PlanTask{adviceTask("a", "gen"), adviceTask("b", "gen"), adviceTask("c", "gen"), adviceTask("d", "gen"), adviceTask("e", "gen"), adviceTask("a", "spon")},
		SameGap: 2,
	}
	if got := SlotsNeeded(in); got != 4 {
		t.Errorf("got %d, want 4", got)
	}
	in.SameGap = 0
	if got := SlotsNeeded(in); got != 3 {
		t.Errorf("got %d, want 3", got)
	}
}

// sponsors are s0.., each with presentations[i] projects over 2 rooms, back to back.
func sponsors(presentations ...int) (PlanInputs, []AdviceRoom, PlanResult) {
	in := PlanInputs{Slots: 40, SameGap: 1, CrossGap: 2}
	var rooms []AdviceRoom
	var placements []Placement
	for i, count := range presentations {
		id := fmt.Sprintf("s%d", i)
		adviceLabels[id] = "Sponsor " + strings.ToUpper(id)
		building := "ENG"
		if i%2 == 1 {
			building = "HEC"
		}
		rooms = append(rooms, adviceRoom(id+"a", id, id+" 1", false, building), adviceRoom(id+"b", id, id+" 2", false, building))
		for n := range count {
			entry := fmt.Sprintf("%se%d", id, n)
			in.Tasks = append(in.Tasks, adviceTask(entry, id))
			side := "a"
			if n%2 == 1 {
				side = "b"
			}
			placements = append(placements, placed(entry, id, id+side, n/2))
		}
	}
	in.Rooms = planRooms(rooms)
	return in, rooms, adviceSolved(placements...)
}

func TestAdviceFor(t *testing.T) {
	t.Parallel()
	t.Run("has nothing to say about a plan that fits", func(t *testing.T) {
		rooms := []AdviceRoom{adviceRoom("g1", "gen", "Table 1", true)}
		in := PlanInputs{Rooms: planRooms(rooms), Tasks: []PlanTask{adviceTask("a", "gen"), adviceTask("b", "gen")}, Slots: 10, SameGap: 1, CrossGap: 2}
		result := adviceSolved(placed("a", "gen", "g1", 0), placed("b", "gen", "g1", 1))
		if got := advise(in, result, rooms, tableJudges(2)); len(got) != 0 {
			t.Errorf("got %+v", got)
		}
	})

	t.Run("says how many presentations lack a judge and how many more judges cover them", func(t *testing.T) {
		var rooms []AdviceRoom
		var placements []Placement
		in := PlanInputs{Slots: 10, SameGap: 1, CrossGap: 2}
		for i, e := range []string{"a", "b", "c", "d"} {
			id := fmt.Sprintf("g%d", i+1)
			rooms = append(rooms, adviceRoom(id, "gen", fmt.Sprintf("Table %d", i+1), true))
			in.Tasks = append(in.Tasks, adviceTask(e, "gen"))
			placements = append(placements, placed(e, "gen", id, 0))
		}
		in.Rooms = planRooms(rooms)
		want := []Advice{{Kind: AdviceJudges, Message: "3 presentations would have no judge. About 4 more table judges would cover them."}}
		if got := advise(in, adviceSolved(placements...), rooms, tableJudges(1)); !reflect.DeepEqual(got, want) {
			t.Errorf("got %+v", got)
		}
	})

	t.Run("does not count a room with a seated guest against the table judges", func(t *testing.T) {
		rooms := []AdviceRoom{adviceRoom("g1", "gen", "Table 1", true), adviceRoom("g2", "gen", "Table 2", true)}
		in := PlanInputs{Rooms: planRooms(rooms), Tasks: []PlanTask{adviceTask("a", "gen"), adviceTask("b", "gen")}, Slots: 10, SameGap: 1, CrossGap: 2}
		result := adviceSolved(placed("a", "gen", "g1", 0), placed("b", "gen", "g2", 0))
		guest := JudgeInput{ID: "guest", Kind: judging.KindGuest, ChallengeIDs: []string{"gen"}, RoomID: ptr("g2")}
		if got := advise(in, result, rooms, append(tableJudges(1), guest)); len(got) != 0 {
			t.Errorf("got %+v", got)
		}
	})

	t.Run("offers one more room when a sponsor challenge finishes last", func(t *testing.T) {
		rooms := []AdviceRoom{
			adviceRoom("g1", "gen", "Table 1", true), adviceRoom("g2", "gen", "Table 2", true),
			adviceRoom("s1", "spon", "Alpha 1", false), adviceRoom("x", "gen", "Alpha 2", false, "HEC"),
		}
		in := PlanInputs{Rooms: planRooms(rooms[:3]), Slots: 20, SameGap: 1, CrossGap: 2}
		in.Tasks = []PlanTask{adviceTask("a", "gen"), adviceTask("b", "gen")}
		placements := []Placement{placed("a", "gen", "g1", 0), placed("b", "gen", "g2", 0)}
		for i, e := range []string{"a", "b", "c", "d"} {
			in.Tasks = append(in.Tasks, adviceTask(e, "spon"))
			placements = append(placements, placed(e, "spon", "s1", i))
		}
		result := adviceSolved(placements...)
		// "Alpha 2" is taken, but in another building, so it is free here.
		want := []Advice{{
			Kind:    AdviceSponsorRoom,
			Message: "Sponsor Alpha decides when judging ends. One more room for it would finish about 20 min sooner.",
			Action:  &AdviceAction{Type: ActionAddRooms, Rooms: []NewRoom{{ChallengeID: "spon", BuildingID: "ENG", Name: "Alpha 2"}}},
		}}
		if got := advise(in, result, rooms, tableJudges(10)); !reflect.DeepEqual(got, want) {
			t.Errorf("got %+v", got[0].Action)
		}
		// Taken in the same building: the next number.
		rooms[3] = adviceRoom("x", "gen", "alpha 2", false)
		got := advise(in, result, rooms, tableJudges(10))
		if len(got) == 0 || got[0].Action.Rooms[0].Name != "Alpha 3" {
			t.Errorf("got %+v", got)
		}
	})

	t.Run("counts every sponsor tied for last, so one room each is advised together", func(t *testing.T) {
		// 4 sponsors of 30 over 2 rooms all finish at slot 15; with 3 rooms, 10.
		in, rooms, result := sponsors(30, 30, 30, 30)
		got := advise(in, result, rooms, tableJudges(20))
		if len(got) == 0 || got[0].Kind != AdviceSponsorRoom {
			t.Fatalf("got %+v", got)
		}
		if want := "Sponsor S0, Sponsor S1, Sponsor S2 and Sponsor S3 decide when judging ends. One more room each would finish about 50 min sooner."; got[0].Message != want {
			t.Errorf("message %q", got[0].Message)
		}
		wantRooms := []NewRoom{
			{ChallengeID: "s0", BuildingID: "ENG", Name: "s0 3"}, {ChallengeID: "s1", BuildingID: "HEC", Name: "s1 3"},
			{ChallengeID: "s2", BuildingID: "ENG", Name: "s2 3"}, {ChallengeID: "s3", BuildingID: "HEC", Name: "s3 3"},
		}
		if got[0].Action.Type != ActionAddRooms || !slices.Equal(got[0].Action.Rooms, wantRooms) {
			t.Errorf("action %+v", got[0].Action)
		}
	})

	t.Run("caps the saving at the slowest sponsor that is not tied", func(t *testing.T) {
		// Two tie at 15; the third finishes at 13. Tied ones could reach 10, but the day
		// only ends at 13: 2 slots sooner.
		in, rooms, result := sponsors(30, 30, 26)
		got := advise(in, result, rooms, tableJudges(20))
		want := "Sponsor S0 and Sponsor S1 decide when judging ends. One more room each would finish about 20 min sooner."
		if len(got) == 0 || got[0].Message != want || len(got[0].Action.Rooms) != 2 {
			t.Fatalf("got %+v", got)
		}
	})

	t.Run("judges the sponsors against General's own floor, not where the solver put it", func(t *testing.T) {
		// General needs 24 / 4 = 6 slots alone, but the solver left one of its
		// presentations at slot 15, level with the sponsors.
		in, rooms, result := sponsors(30, 30)
		var general []AdviceRoom
		for i := range 4 {
			general = append(general, adviceRoom(fmt.Sprintf("g%d", i+1), "gen", fmt.Sprintf("Table %d", i+1), true))
		}
		withGeneral := in
		withGeneral.Rooms = append(slices.Clone(in.Rooms), planRooms(general)...)
		placements := slices.Clone(result.Placements)
		for i, e := range entries("e", 24) {
			withGeneral.Tasks = append(withGeneral.Tasks, adviceTask(e, "gen"))
			slot := i / 4
			if i == 0 {
				slot = 14
			}
			placements = append(placements, placed(e, "gen", fmt.Sprintf("g%d", i%4+1), slot))
		}
		var found *Advice
		for _, a := range advise(withGeneral, adviceSolved(placements...), append(slices.Clone(rooms), general...), tableJudges(30)) {
			if a.Kind == AdviceSponsorRoom {
				found = &a
			}
		}
		want := "Sponsor S0 and Sponsor S1 decide when judging ends. One more room each would finish about 50 min sooner."
		if found == nil || found.Message != want {
			t.Errorf("got %+v", found)
		}
	})

	t.Run("only asks about the judges' scope when a challenge has no judge who may grade it", func(t *testing.T) {
		rooms := []AdviceRoom{adviceRoom("s1", "spon", "Hall 1", false)}
		in := PlanInputs{Rooms: planRooms(rooms), Tasks: []PlanTask{adviceTask("a", "spon")}, Slots: 20, SameGap: 1, CrossGap: 2}
		result := adviceSolved(placed("a", "spon", "s1", 0))
		only := tableJudges(1)
		only[0].ChallengeIDs = []string{"gen"}
		got := advise(in, result, rooms, only)
		if want := "1 presentation would have no judge. Check that your judges may grade these challenges."; len(got) == 0 || got[0].Message != want {
			t.Errorf("got %+v", got)
		}
		if got := advise(in, result, rooms, tableJudges(1)); len(got) != 0 {
			t.Errorf("got %+v", got)
		}
	})

	t.Run("gives no sponsor advice when a room each saves nothing", func(t *testing.T) {
		// One sponsor of 2 projects is already one slot: no room helps.
		in, rooms, result := sponsors(2)
		if got := advise(in, result, rooms, tableJudges(20)); len(got) != 0 {
			t.Errorf("got %+v", got)
		}
	})

	t.Run("says more judges when several new rooms outrun the table judges", func(t *testing.T) {
		in, rooms, result := sponsors(30, 30)
		for _, a := range advise(in, result, rooms, tableJudges(5)) {
			if a.Kind == AdviceSponsorRoom {
				if !strings.Contains(a.Message, "It would also need more judges.") {
					t.Errorf("message %q", a.Message)
				}
				return
			}
		}
		t.Error("no sponsorRoom advice")
	})

	t.Run("names a room after the challenge when its rooms carry no number, and warns when no judge could staff it", func(t *testing.T) {
		rooms := []AdviceRoom{adviceRoom("s1", "spon", "Main hall", false)}
		in := PlanInputs{Rooms: planRooms(rooms), Tasks: []PlanTask{adviceTask("a", "spon"), adviceTask("b", "spon")}, Slots: 20, SameGap: 1, CrossGap: 2}
		result := adviceSolved(placed("a", "spon", "s1", 0), placed("b", "spon", "s1", 1))
		got := advise(in, result, rooms, tableJudges(1))
		if len(got) == 0 || got[0].Kind != AdviceSponsorRoom || got[0].Action.Rooms[0].Name != "Sponsor Alpha 2" ||
			!strings.Contains(got[0].Message, "It would also need another judge.") {
			t.Errorf("got %+v", got)
		}
	})

	t.Run("offers to archive the tables left out, and only tables", func(t *testing.T) {
		all := []AdviceRoom{
			adviceRoom("g1", "gen", "Table 1", true), adviceRoom("g2", "gen", "Table 2", true),
			adviceRoom("g3", "gen", "Table 3", true), adviceRoom("g4", "gen", "Stage", false),
		}
		in := PlanInputs{Rooms: planRooms(all[:1]), Tasks: []PlanTask{adviceTask("a", "gen")}, Slots: 10, SameGap: 1, CrossGap: 2}
		want := []Advice{{
			Kind:    AdviceUnusedTables,
			Message: "2 tables won't be used with 1 table judge. Archive them so they don't show on the room list.",
			Action:  &AdviceAction{Type: ActionArchiveTables, RoomIDs: []string{"g2", "g3"}},
		}}
		if got := advise(in, adviceSolved(placed("a", "gen", "g1", 0)), all, tableJudges(1)); !reflect.DeepEqual(got, want) {
			t.Errorf("got %+v", got)
		}
	})

	t.Run("offers more tables when general judging fills the window and spare judges exist", func(t *testing.T) {
		rooms := []AdviceRoom{adviceRoom("g1", "gen", "Table 1", true), adviceRoom("g2", "gen", "Table 2", true)}
		in := PlanInputs{Rooms: planRooms(rooms), Slots: 6, SameGap: 1, CrossGap: 2}
		var placements []Placement
		for i, e := range entries("e", 10) {
			in.Tasks = append(in.Tasks, adviceTask(e, "gen"))
			placements = append(placements, placed(e, "gen", fmt.Sprintf("g%d", i%2+1), i/2))
		}
		// 10 judges seat 8 and 2 tables are in use, so 6 are spare; 10 presentations in
		// 4 comfortable slots take 3 tables, so 1 more.
		want := []Advice{{
			Kind:    AdviceMoreTables,
			Message: "General decides when judging ends and your judges can staff 1 more table. Adding it would finish sooner.",
			Action:  &AdviceAction{Type: ActionAddTables, ChallengeID: "gen", BuildingID: "ENG", Count: 1},
		}}
		if got := advise(in, adviceSolved(placements...), rooms, tableJudges(10)); !reflect.DeepEqual(got, want) {
			t.Errorf("got %+v", got)
		}
	})

	t.Run("offers more tables, and a longer window, when general judging does not fit", func(t *testing.T) {
		rooms := []AdviceRoom{adviceRoom("g1", "gen", "Table 1", true)}
		in := PlanInputs{Rooms: planRooms(rooms), Tasks: []PlanTask{adviceTask("a", "gen"), adviceTask("b", "gen"), adviceTask("c", "gen"), adviceTask("d", "gen")}, Slots: 2}
		result := PlanResult{Diagnostics: []PlanDiagnostic{{Kind: DiagnosticCapacity, ChallengeID: "gen", Presentations: 4, Rooms: 1, Capacity: 2}}}
		got := advise(in, result, rooms, tableJudges(5))
		if !slices.Equal(kinds(got), []string{AdviceWindow, AdviceMoreTables}) {
			t.Fatalf("got %+v", got)
		}
		if want := "The window holds 2 presentation slots per room, and this needs at least 4. Make the window at least 40 minutes long."; got[0].Message != want {
			t.Errorf("message %q", got[0].Message)
		}
		if got[1].Action.Type != ActionAddTables || got[1].Action.Count != 3 {
			t.Errorf("action %+v", got[1].Action)
		}
	})

	t.Run("gives no window advice when the window is long enough", func(t *testing.T) {
		rooms := []AdviceRoom{adviceRoom("g1", "gen", "Table 1", true)}
		in := PlanInputs{Rooms: planRooms(rooms), Tasks: []PlanTask{adviceTask("a", "gen")}, Slots: 5}
		result := PlanResult{Diagnostics: []PlanDiagnostic{{Kind: DiagnosticUnplaced, EntryID: "a", ChallengeID: "gen"}}}
		if got := advise(in, result, rooms, tableJudges(1)); len(got) != 0 {
			t.Errorf("got %+v", got)
		}
	})

	t.Run("keeps at most four, the window first", func(t *testing.T) {
		rooms := []AdviceRoom{adviceRoom("g1", "gen", "Table 1", true)}
		in := PlanInputs{Rooms: planRooms(rooms), Tasks: []PlanTask{adviceTask("a", "gen"), adviceTask("b", "gen")}, Slots: 1}
		result := PlanResult{Diagnostics: []PlanDiagnostic{{Kind: DiagnosticCapacity, ChallengeID: "gen", Presentations: 2, Rooms: 1, Capacity: 1}}}
		all := append(slices.Clone(rooms), adviceRoom("x", "gen", "x", true), adviceRoom("y", "gen", "y", true), adviceRoom("z", "gen", "z", true))
		got := advise(in, result, all, tableJudges(5))
		if len(got) > 4 || got[0].Kind != AdviceWindow {
			t.Errorf("got %+v", got)
		}
	})
}
