// ports: packages/api/src/services/judging/schedule/inputs.test.ts
package schedule

import (
	"reflect"
	"regexp"
	"slices"
	"testing"
	"time"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
)

var challenges = []dbq.JudgingChallenge{
	{ID: "general", Mode: "scheduled", IsGeneral: true},
	{ID: "mongo", Mode: "scheduled"},
	{ID: "mlh", Mode: "unscheduled"},
	{ID: "mlh-ai", ParentID: new("mlh"), Mode: "scheduled"},
	{ID: "remote", Mode: "remote"},
}

var sourceRooms = []dbq.JudgingRoom{
	{ID: "r2", ChallengeID: "general", BuildingID: new("eng")},
	{ID: "r1", ChallengeID: "general", BuildingID: new("eng")},
	{ID: "r3", ChallengeID: "general"},
	{ID: "r4", ChallengeID: "mongo", BuildingID: new("hec"), ArchivedAt: new(time.Now())},
	{ID: "r5", ChallengeID: "mlh", BuildingID: new("hec")},
}

var memberships = []Membership{
	{"b", "general"},
	{"a", "mongo"},
	{"a", "general"},
	{"a", "mlh"},
	{"a", "mlh-ai"},
	{"a", "remote"},
}

var planTiming = Timing{
	WindowStart:               at("2027-02-08T14:00:00Z"),
	WindowEnd:                 at("2027-02-08T16:00:00Z"),
	SetupMinutes:              2,
	JudgingMinutes:            6,
	TeardownMinutes:           2,
	SameBuildingBreakMinutes:  10,
	CrossBuildingBreakMinutes: 20,
}

func TestSchedulesOnlyTopLevelChallengesJudgedOnTheSchedule(t *testing.T) {
	t.Parallel()
	got := ScheduledChallengeIDs(challenges)
	if want := map[string]bool{"general": true, "mongo": true}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestKeepsRoomsInServiceWithABuildingSortedByID(t *testing.T) {
	t.Parallel()
	want := []PlanRoom{{"r1", "general", "eng"}, {"r2", "general", "eng"}}
	if got := SelectPlan(challenges, sourceRooms, memberships).Rooms; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestMakesOneTaskPerProjectAndScheduledChallengeSponsorsFlagged(t *testing.T) {
	t.Parallel()
	want := []PlanTask{
		{EntryID: "a", ChallengeID: "general"},
		{EntryID: "a", ChallengeID: "mongo", Sponsor: true},
		{EntryID: "b", ChallengeID: "general"},
	}
	if got := SelectPlan(challenges, sourceRooms, memberships).Tasks; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestCountsAChallengeWhoseParentLinkLoopsAsUnscheduled(t *testing.T) {
	t.Parallel()
	loop := []dbq.JudgingChallenge{
		{ID: "x", ParentID: new("y"), Mode: "scheduled"},
		{ID: "y", ParentID: new("x"), Mode: "scheduled"},
	}
	if got := ScheduledChallengeIDs(loop); len(got) != 0 {
		t.Errorf("got %v", got)
	}
}

func TestSelectPlanDropsADuplicateMembership(t *testing.T) {
	t.Parallel()
	twice := append(slices.Clone(memberships), Membership{"a", "general"}, Membership{"a", "general"})
	if got := SelectPlan(challenges, sourceRooms, twice).Tasks; len(got) != 3 {
		t.Errorf("got %v", got)
	}
}

func TestPutsTheTimingOnTheGrid(t *testing.T) {
	t.Parallel()
	plan := SelectPlan(challenges, sourceRooms, memberships)
	got := plan.Inputs(planTiming)
	if got.Slots != 12 || got.SameGap != 1 || got.CrossGap != 2 {
		t.Errorf("got %+v", got)
	}
}

func TestFingerprintIgnoresInputOrderButNotContent(t *testing.T) {
	t.Parallel()
	plan := SelectPlan(challenges, sourceRooms, memberships)
	shuffled := Plan{Rooms: slices.Clone(plan.Rooms), Tasks: slices.Clone(plan.Tasks)}
	slices.Reverse(shuffled.Rooms)
	slices.Reverse(shuffled.Tasks)
	fingerprint := plan.Fingerprint(planTiming)
	if got := shuffled.Fingerprint(planTiming); got != fingerprint {
		t.Errorf("a reordered plan has fingerprint %s, want %s", got, fingerprint)
	}
	if got := (Plan{Rooms: plan.Rooms, Tasks: plan.Tasks[1:]}).Fingerprint(planTiming); got == fingerprint {
		t.Error("a plan without a task has the same fingerprint")
	}
	longer := planTiming
	longer.CrossBuildingBreakMinutes = 30
	if got := plan.Fingerprint(longer); got == fingerprint {
		t.Error("a longer break has the same fingerprint")
	}
}

func TestCandidateKeyChangesWithAnyPlacementOrTheRelaxedFlag(t *testing.T) {
	t.Parallel()
	fingerprint := SelectPlan(challenges, sourceRooms, memberships).Fingerprint(planTiming)
	placements := []Placement{
		{EntryID: "a", ChallengeID: "general", RoomID: "r1", Slot: 3},
		{EntryID: "b", ChallengeID: "general", RoomID: "r1", Slot: 0},
	}
	key := CandidateKey(fingerprint, false, placements)
	if !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(key) {
		t.Errorf("key = %q", key)
	}
	if got := CandidateKey(fingerprint, false, []Placement{placements[1], placements[0]}); got != key {
		t.Error("the order of placements changed the key")
	}
	if got := CandidateKey(fingerprint, true, placements); got == key {
		t.Error("the relaxed flag did not change the key")
	}
	moved := slices.Clone(placements)
	moved[0].Slot = 4
	if got := CandidateKey(fingerprint, false, moved); got == key {
		t.Error("a moved placement did not change the key")
	}
}

// The strings JSON.stringify writes differently from encoding/json.
func TestQuoteWritesStringsAsJSONStringifyDoes(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"plain":      `"plain"`,
		`a"b\c`:      `"a\"b\\c"`,
		"\b\f\n\r\t": `"\b\f\n\r\t"`,
		"\x01\x1f":   `"\u0001\u001f"`,
		"<a&b>":      `"<a&b>"`,
		"  ":         "\"  \"",
		"café":       "\"café\"",
		"\x7f":       "\"\x7f\"",
	} {
		if got := quote(in); got != want {
			t.Errorf("quote(%q) = %s, want %s", in, got, want)
		}
	}
}
