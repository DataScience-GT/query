// ports: packages/api/src/services/judging/schedule/{slots,inputs,rules,moves,aamogh-cp-solver}.ts, replayed from what the TypeScript produced (testdata/golden.json.gz)
package schedule

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
)

// The golden files hold inputs and what the TypeScript returned for them: seeded
// random events for the solver, broken and sound placements for the rules, move
// requests, timings and plans. Go must give the same, field for field and in the
// same order. SCHEDULE_GOLDEN_FILE replays one other file, the way the differential
// run does with many more cases.

type jsonRoom struct {
	ID          string `json:"id"`
	ChallengeID string `json:"challengeId"`
	BuildingID  string `json:"buildingId"`
}

type jsonTask struct {
	EntryID     string `json:"entryId"`
	ChallengeID string `json:"challengeId"`
	Sponsor     bool   `json:"sponsor"`
}

type jsonPlacement struct {
	EntryID     string `json:"entryId"`
	ChallengeID string `json:"challengeId"`
	RoomID      string `json:"roomId"`
	Slot        int    `json:"slot"`
}

type jsonInputs struct {
	Rooms    []jsonRoom `json:"rooms,omitempty"`
	Tasks    []jsonTask `json:"tasks,omitempty"`
	Slots    int        `json:"slots"`
	SameGap  int        `json:"sameGap"`
	CrossGap int        `json:"crossGap"`
}

type jsonReducedBreak struct {
	EntryID    string `json:"entryId"`
	FromRoomID string `json:"fromRoomId"`
	ToRoomID   string `json:"toRoomId"`
	Gap        int    `json:"gap"`
}

type jsonDiagnostic struct {
	Kind          string `json:"kind"`
	EntryID       string `json:"entryId,omitempty"`
	ChallengeID   string `json:"challengeId,omitempty"`
	Presentations int    `json:"presentations,omitempty"`
	Rooms         int    `json:"rooms,omitempty"`
	Capacity      int    `json:"capacity,omitempty"`
	SlotsNeeded   int    `json:"slotsNeeded,omitempty"`
	Slots         int    `json:"slots,omitempty"`
}

type jsonSolved struct {
	OK            bool               `json:"ok"`
	Relaxed       bool               `json:"relaxed,omitempty"`
	Placements    []jsonPlacement    `json:"placements,omitempty"`
	Score         *[5]int            `json:"score,omitempty"`
	ReducedBreaks []jsonReducedBreak `json:"reducedBreaks,omitempty"`
	Diagnostics   []jsonDiagnostic   `json:"diagnostics,omitempty"`
	Stats         struct {
		LowerBounds []*int `json:"lowerBounds"`
		Proven      []bool `json:"proven"`
	} `json:"stats"`
}

type goldenFile struct {
	Seed   int `json:"seed"`
	Solver []struct {
		Kind   string      `json:"kind"`
		Inputs jsonInputs  `json:"inputs"`
		Result *jsonSolved `json:"result"`
		Error  string      `json:"error"`
	} `json:"solver"`
	Rules []struct {
		Inputs     jsonInputs      `json:"inputs"`
		Placements []jsonPlacement `json:"placements"`
		Strict     jsonValidation  `json:"strict"`
		Relaxed    jsonValidation  `json:"relaxed"`
		Score      [5]int          `json:"score"`
	} `json:"rules"`
	Moves []struct {
		Request struct {
			Slots, SameGap, CrossGap int
			Rooms                    []struct {
				ID          string  `json:"id"`
				ChallengeID string  `json:"challengeId"`
				BuildingID  *string `json:"buildingId"`
			} `json:"rooms"`
			SponsorChallengeIDs []string        `json:"sponsorChallengeIds"`
			Booked              []jsonPlacement `json:"booked"`
			Task                TaskRef         `json:"task"`
			Current             *struct {
				RoomID string `json:"roomId"`
				Slot   int    `json:"slot"`
			} `json:"current"`
			OpenRoomIDs []string `json:"openRoomIds"`
			FromSlot    int      `json:"fromSlot"`
		} `json:"request"`
		Choices []struct {
			RoomID        string `json:"roomId"`
			Slot          int    `json:"slot"`
			ReducedBreaks int    `json:"reducedBreaks"`
			Score         [5]int `json:"score"`
		} `json:"choices"`
	} `json:"moves"`
	Slots []struct {
		Timing      jsonTiming `json:"timing"`
		SlotMinutes int        `json:"slotMinutes"`
		SlotCount   int        `json:"slotCount"`
		Grid        Grid       `json:"grid"`
		Problems    []string   `json:"problems"`
		Starts      []struct {
			Slot     int              `json:"slot"`
			StartsAt int64            `json:"startsAt"`
			Times    map[string]int64 `json:"times"`
		} `json:"starts"`
		Probes []struct {
			At            int64 `json:"at"`
			SlotAt        *int  `json:"slotAt"`
			FirstSlotFrom int   `json:"firstSlotFrom"`
		} `json:"probes"`
	} `json:"slots"`
	Inputs []struct {
		Challenges []struct {
			ID       string  `json:"id"`
			ParentID *string `json:"parentId"`
			Mode     string  `json:"mode"`
			General  bool    `json:"isGeneral"`
		} `json:"challenges"`
		Rooms []struct {
			ID          string  `json:"id"`
			ChallengeID string  `json:"challengeId"`
			BuildingID  *string `json:"buildingId"`
			ArchivedAt  *int64  `json:"archivedAt"`
		} `json:"rooms"`
		Memberships []Membership `json:"memberships"`
		Timing      jsonTiming   `json:"timing"`
		Scheduled   []string     `json:"scheduled"`
		Plan        struct {
			Rooms []jsonRoom `json:"rooms"`
			Tasks []jsonTask `json:"tasks"`
		} `json:"plan"`
		Inputs      jsonInputs      `json:"inputs"`
		Fingerprint string          `json:"fingerprint"`
		Placements  []jsonPlacement `json:"placements"`
		Candidates  []struct {
			Relaxed bool   `json:"relaxed"`
			Key     string `json:"key"`
		} `json:"candidates"`
	} `json:"inputs"`
}

type jsonValidation struct {
	Valid         bool               `json:"valid"`
	Errors        []string           `json:"errors,omitempty"`
	ReducedBreaks []jsonReducedBreak `json:"reducedBreaks,omitempty"`
}

type jsonTiming struct {
	WindowStart, WindowEnd                              int64
	SetupMinutes, JudgingMinutes, TeardownMinutes       int32
	SameBuildingBreakMinutes, CrossBuildingBreakMinutes int32
}

func (j jsonTiming) timing() Timing {
	return Timing{
		WindowStart: time.UnixMilli(j.WindowStart), WindowEnd: time.UnixMilli(j.WindowEnd),
		SetupMinutes: j.SetupMinutes, JudgingMinutes: j.JudgingMinutes, TeardownMinutes: j.TeardownMinutes,
		SameBuildingBreakMinutes: j.SameBuildingBreakMinutes, CrossBuildingBreakMinutes: j.CrossBuildingBreakMinutes,
	}
}

func (j jsonInputs) inputs() PlanInputs {
	in := PlanInputs{Slots: j.Slots, SameGap: j.SameGap, CrossGap: j.CrossGap}
	for _, r := range j.Rooms {
		in.Rooms = append(in.Rooms, PlanRoom(r))
	}
	for _, t := range j.Tasks {
		in.Tasks = append(in.Tasks, PlanTask(t))
	}
	return in
}

func placementsOf(list []jsonPlacement) []Placement {
	var out []Placement
	for _, p := range list {
		out = append(out, Placement(p))
	}
	return out
}

func jsonPlacements(list []Placement) []jsonPlacement {
	var out []jsonPlacement
	for _, p := range list {
		out = append(out, jsonPlacement(p))
	}
	return out
}

func jsonBreaks(list []ReducedBreak) []jsonReducedBreak {
	var out []jsonReducedBreak
	for _, b := range list {
		out = append(out, jsonReducedBreak(b))
	}
	return out
}

func jsonOf(v any) string {
	data, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(data)
}

func goldenFiles(t testing.TB) []string {
	t.Helper()
	if file := os.Getenv("SCHEDULE_GOLDEN_FILE"); file != "" {
		return []string{file}
	}
	return []string{"testdata/golden.json.gz"}
}

func loadGolden(t testing.TB, file string) goldenFile {
	t.Helper()
	data, err := os.ReadFile(file) //nolint:gosec // G304: the path is a constant, or the differential run's.
	if err != nil {
		t.Fatal(err)
	}
	if strings.HasSuffix(file, ".gz") {
		zr, err := gzip.NewReader(bytes.NewReader(data))
		if err == nil {
			data, err = io.ReadAll(zr)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	var g goldenFile
	if err := json.Unmarshal(data, &g); err != nil {
		t.Fatalf("%s: %v", file, err)
	}
	return g
}

func TestGoldenSolver(t *testing.T) {
	t.Parallel()
	for _, file := range goldenFiles(t) {
		for i, c := range loadGolden(t, file).Solver {
			result, err := AamoghCPSolver(c.Inputs.inputs())
			if c.Error != "" {
				if err == nil || err.Error() != c.Error {
					t.Errorf("%s solver %d (%s): error %v, want %q", file, i, c.Kind, err, c.Error)
				}
				continue
			}
			if err != nil {
				t.Errorf("%s solver %d (%s): %v", file, i, c.Kind, err)
				continue
			}
			got := jsonSolved{OK: result.OK, Relaxed: result.Relaxed, Placements: jsonPlacements(result.Placements), ReducedBreaks: jsonBreaks(result.ReducedBreaks)}
			if result.OK {
				got.Score = (*[5]int)(&result.Score)
			}
			for _, d := range result.Diagnostics {
				got.Diagnostics = append(got.Diagnostics, jsonDiagnostic(d))
			}
			got.Stats.LowerBounds = result.Stats.LowerBounds[:]
			got.Stats.Proven = result.Stats.Proven[:]
			if g, w := jsonOf(got), jsonOf(c.Result); g != w {
				t.Errorf("%s solver %d (%s) differs\n got %.600s\nwant %.600s", file, i, c.Kind, g, w)
			}
		}
	}
}

func TestGoldenRules(t *testing.T) {
	t.Parallel()
	for _, file := range goldenFiles(t) {
		for i, c := range loadGolden(t, file).Rules {
			in, placements := c.Inputs.inputs(), placementsOf(c.Placements)
			for _, relaxed := range []bool{false, true} {
				got := ValidateSchedule(in, placements, relaxed)
				want := c.Strict
				if relaxed {
					want = c.Relaxed
				}
				if g, w := jsonOf(jsonValidation{got.Valid, got.Errors, jsonBreaks(got.ReducedBreaks)}), jsonOf(want); g != w {
					t.Errorf("%s rules %d relaxed=%v\n got %s\nwant %s", file, i, relaxed, g, w)
				}
			}
			if got := ScoreSchedule(in, placements); got != PlanScore(c.Score) {
				t.Errorf("%s rules %d score %v, want %v", file, i, got, c.Score)
			}
		}
	}
}

func TestGoldenMoves(t *testing.T) {
	t.Parallel()
	for _, file := range goldenFiles(t) {
		for i, c := range loadGolden(t, file).Moves {
			req := MoveRequest{
				Grid:                Grid{Slots: c.Request.Slots, SameGap: c.Request.SameGap, CrossGap: c.Request.CrossGap},
				SponsorChallengeIDs: map[string]bool{},
				Booked:              placementsOf(c.Request.Booked),
				Task:                c.Request.Task,
				OpenRoomIDs:         c.Request.OpenRoomIDs,
				FromSlot:            c.Request.FromSlot,
			}
			for _, r := range c.Request.Rooms {
				req.Rooms = append(req.Rooms, MoveRoom{ID: r.ID, ChallengeID: r.ChallengeID, BuildingID: r.BuildingID})
			}
			for _, id := range c.Request.SponsorChallengeIDs {
				req.SponsorChallengeIDs[id] = true
			}
			if cur := c.Request.Current; cur != nil {
				req.Current = &Seat{RoomID: cur.RoomID, Slot: cur.Slot}
			}
			got := MoveChoices(req)
			if len(got) != len(c.Choices) {
				t.Errorf("%s moves %d: %d choices, want %d", file, i, len(got), len(c.Choices))
				continue
			}
			for k, want := range c.Choices {
				if g := got[k]; g.RoomID != want.RoomID || g.Slot != want.Slot || g.ReducedBreaks != want.ReducedBreaks || g.Score != PlanScore(want.Score) {
					t.Errorf("%s moves %d choice %d: got %+v, want %+v", file, i, k, g, want)
					break
				}
			}
		}
	}
}

func TestGoldenSlots(t *testing.T) {
	t.Parallel()
	for _, file := range goldenFiles(t) {
		for i, c := range loadGolden(t, file).Slots {
			timing := c.Timing.timing()
			if got := timing.SlotMinutes(); got != c.SlotMinutes {
				t.Errorf("%s slots %d: SlotMinutes %d, want %d", file, i, got, c.SlotMinutes)
			}
			if got := timing.SlotCount(); got != c.SlotCount {
				t.Errorf("%s slots %d: SlotCount %d, want %d", file, i, got, c.SlotCount)
			}
			if got := timing.Grid(); got != c.Grid {
				t.Errorf("%s slots %d: Grid %+v, want %+v", file, i, got, c.Grid)
			}
			if got := timing.Problems(); !slices.Equal(got, c.Problems) {
				t.Errorf("%s slots %d: Problems %q, want %q", file, i, got, c.Problems)
			}
			for _, s := range c.Starts {
				times := timing.AppointmentTimes(s.Slot)
				got := map[string]int64{"startsAt": times.StartsAt.UnixMilli(), "deadlineAt": times.DeadlineAt.UnixMilli(), "endsAt": times.EndsAt.UnixMilli()}
				if got["startsAt"] != s.StartsAt || jsonOf(got) != jsonOf(s.Times) || timing.SlotStartsAt(s.Slot).UnixMilli() != s.StartsAt {
					t.Errorf("%s slots %d slot %d: %v, want %d %v", file, i, s.Slot, got, s.StartsAt, s.Times)
				}
			}
			for _, p := range c.Probes {
				at := time.UnixMilli(p.At)
				slot, ok := timing.SlotAt(at)
				if ok != (p.SlotAt != nil) || (ok && slot != *p.SlotAt) {
					t.Errorf("%s slots %d: SlotAt(%d) = %d, %v, want %v", file, i, p.At, slot, ok, p.SlotAt)
				}
				if got := timing.FirstSlotFrom(at); got != p.FirstSlotFrom {
					t.Errorf("%s slots %d: FirstSlotFrom(%d) = %d, want %d", file, i, p.At, got, p.FirstSlotFrom)
				}
			}
		}
	}
}

func TestGoldenInputs(t *testing.T) {
	t.Parallel()
	for _, file := range goldenFiles(t) {
		for i, c := range loadGolden(t, file).Inputs {
			var challenges []dbq.JudgingChallenge
			for _, ch := range c.Challenges {
				challenges = append(challenges, dbq.JudgingChallenge{ID: ch.ID, ParentID: ch.ParentID, Mode: ch.Mode, IsGeneral: ch.General})
			}
			var rooms []dbq.JudgingRoom
			for _, r := range c.Rooms {
				room := dbq.JudgingRoom{ID: r.ID, ChallengeID: r.ChallengeID, BuildingID: r.BuildingID}
				if r.ArchivedAt != nil {
					archived := time.UnixMilli(*r.ArchivedAt)
					room.ArchivedAt = &archived
				}
				rooms = append(rooms, room)
			}
			timing := c.Timing.timing()

			scheduled := ScheduledChallengeIDs(challenges)
			if len(scheduled) != len(c.Scheduled) {
				t.Errorf("%s inputs %d: scheduled %v, want %v", file, i, scheduled, c.Scheduled)
			}
			for _, id := range c.Scheduled {
				if !scheduled[id] {
					t.Errorf("%s inputs %d: %q is not scheduled", file, i, id)
				}
			}

			plan := SelectPlan(challenges, rooms, c.Memberships)
			got := jsonInputs{}
			for _, r := range plan.Rooms {
				got.Rooms = append(got.Rooms, jsonRoom(r))
			}
			for _, tk := range plan.Tasks {
				got.Tasks = append(got.Tasks, jsonTask(tk))
			}
			want := jsonInputs{Rooms: c.Plan.Rooms, Tasks: c.Plan.Tasks}
			if jsonOf(got) != jsonOf(want) {
				t.Errorf("%s inputs %d: plan\n got %s\nwant %s", file, i, jsonOf(got), jsonOf(want))
			}
			if g, w := jsonOf(plan.Inputs(timing)), jsonOf(c.Inputs.inputs()); g != w {
				t.Errorf("%s inputs %d: grid %s, want %s", file, i, g, w)
			}

			fingerprint := plan.Fingerprint(timing)
			if fingerprint != c.Fingerprint {
				t.Errorf("%s inputs %d: fingerprint %s, want %s", file, i, fingerprint, c.Fingerprint)
			}
			for _, k := range c.Candidates {
				if key := CandidateKey(fingerprint, k.Relaxed, placementsOf(c.Placements)); key != k.Key {
					t.Errorf("%s inputs %d: candidate key (relaxed %v) %s, want %s", file, i, k.Relaxed, key, k.Key)
				}
			}
		}
	}
}

// BenchmarkSolver times the solver on the TypeScript tests' fixtures, the same
// inputs the TypeScript bench runs, and on the seeded cases as a group.
func BenchmarkSolver(b *testing.B) {
	golden := loadGolden(b, goldenFiles(b)[0])
	small, random := []PlanInputs{}, []PlanInputs{}
	for _, c := range golden.Solver {
		in := c.Inputs.inputs()
		switch {
		case c.Kind == "aamogh small":
			small = append(small, in)
		case strings.HasPrefix(c.Kind, "aamogh ") || strings.HasPrefix(c.Kind, "solve ") || strings.HasPrefix(c.Kind, "example"):
			b.Run(c.Kind, func(b *testing.B) { solveAll(b, in) })
		default:
			random = append(random, in)
		}
	}
	b.Run("aamogh small x40", func(b *testing.B) { solveAll(b, small...) })
	b.Run("seeded cases", func(b *testing.B) { solveAll(b, random...) })
}

func solveAll(b *testing.B, inputs ...PlanInputs) {
	for range b.N {
		for _, in := range inputs {
			if _, err := AamoghCPSolver(in); err != nil {
				b.Fatal(err)
			}
		}
	}
}
