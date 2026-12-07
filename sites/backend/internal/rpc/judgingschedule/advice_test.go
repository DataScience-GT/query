// ports: packages/api/src/.internal-tests/schedule-judges.test.ts (judging.schedule.preview: advice, and suggestTiming)
package judgingschedule_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
)

func TestPreviewComesBackWithAPlanThatFits(t *testing.T) {
	t.Parallel()
	r := backupRig(t)
	if preview := r.mustPreview(t); !preview.Ok {
		t.Errorf("preview = %v", preview)
	}
}

func TestPreviewSaysHowLongAWindowMustBeWhenThePresentationsDoNotFit(t *testing.T) {
	t.Parallel()
	r := backupRig(t)
	// One 10-minute slot: Project 1 presents twice and needs a break between.
	preview, err := r.preview(t, r.admin, timing("16:00", "16:10"))
	if err != nil {
		t.Fatal(err)
	}
	if preview.Ok || len(preview.Advice) == 0 {
		t.Fatalf("preview = %v", preview)
	}
	if a := preview.Advice[0]; a.Kind != "window" || a.Action != nil ||
		a.Message != "The window holds 1 presentation slot per room, and this needs at least 3. Make the window at least 30 minutes long." {
		t.Errorf("advice = %v", a)
	}
}

func TestPreviewOffersToArchiveTablesTheTableJudgesCannotStaff(t *testing.T) {
	t.Parallel()
	r := backupRig(t)
	// One table judge seats one of the two general tables at a time.
	r.exec(`DELETE FROM judging_judge WHERE id = ANY($1)`, []string{r.bea, r.grace, r.nobody})
	third := r.table(54, "Table G3", r.general, one[string](t, r, `SELECT building_id::text FROM judging_room WHERE id = $1`, r.g1))

	preview := r.mustPreview(t)

	var unused *queryv1.JudgingScheduleServiceAdvice
	for _, a := range preview.Advice {
		if a.Kind == "unusedTables" {
			unused = a
		}
	}
	if unused == nil || unused.Action.GetType() != "archiveTables" || !slices.Contains(unused.Action.RoomIds, third) {
		t.Fatalf("advice = %v", preview.Advice)
	}
	if want := "won't be used with 1 table judge"; !strings.Contains(unused.Message, want) {
		t.Errorf("message = %q, want it to contain %q", unused.Message, want)
	}
}

func (r *rig) suggest(t *testing.T) *queryv1.JudgingScheduleServiceSuggestTimingResponse {
	t.Helper()
	return mustCall(t, r.as(r.admin).SuggestTiming, &queryv1.JudgingScheduleServiceSuggestTimingRequest{HackathonId: r.hack})
}

func TestSuggestTimingStartsAtTheNextQuarterHourAtLeast15MinutesAwayWithTheUsualMinutes(t *testing.T) {
	t.Parallel()
	r := backupRig(t)
	r.now = at("15:01")

	got := r.suggest(t).Value.Timing

	if !got.WindowStart.AsTime().Equal(at("15:30")) || got.SetupMinutes != 2 || got.JudgingMinutes != 6 || got.TeardownMinutes != 2 ||
		got.SameBuildingBreakMinutes != 10 || got.CrossBuildingBreakMinutes != 20 {
		t.Errorf("timing = %v", got)
	}
}

func TestSuggestTimingSizesTheWindowToAPlanThatFitsAndCountsWhatItWasBasedOn(t *testing.T) {
	t.Parallel()
	r := backupRig(t)

	suggestion := r.suggest(t).Value

	b := suggestion.Basis
	// Two table judges seat one of the two general tables at a time.
	if b.Projects != 3 || b.Presentations != 4 || b.Rooms != 3 || b.MemberJudges != 2 || suggestion.SpareMinutes < 0 {
		t.Errorf("basis = %v, spare %d", b, suggestion.SpareMinutes)
	}
	// The window it suggests previews as a schedule.
	t0 := suggestion.Timing
	preview, err := r.preview(t, r.admin, &queryv1.JudgingScheduleServiceTiming{WindowStart: t0.WindowStart, WindowEnd: t0.WindowEnd})
	if err != nil || !preview.Ok {
		t.Fatalf("preview = %v, %v", preview, err)
	}
	// The longest a project's own presentations take is 3 slots; a fifth more.
	if length := t0.WindowEnd.AsTime().Sub(t0.WindowStart.AsTime()); length < 30*time.Minute {
		t.Errorf("window = %v", length)
	}
}

func TestSuggestTimingIsNullOnceAScheduleIsSaved(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	if got := r.suggest(t); got.Value != nil {
		t.Errorf("suggestion = %v", got.Value)
	}
}

func TestSuggestTimingIsNullWhenNoProjectIsEntered(t *testing.T) {
	t.Parallel()
	r := backupRig(t)
	r.exec(`DELETE FROM judging_entry_challenge`)
	if got := r.suggest(t); got.Value != nil {
		t.Errorf("suggestion = %v", got.Value)
	}
}
