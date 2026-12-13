// ports: packages/api/src/services/judging/schedule/slots.test.ts
package schedule

import (
	"slices"
	"testing"
	"time"
)

var baseTiming = Timing{
	WindowStart:               at("2027-02-08T14:00:00Z"),
	WindowEnd:                 at("2027-02-08T16:05:00Z"),
	SetupMinutes:              2,
	JudgingMinutes:            6,
	TeardownMinutes:           2,
	SameBuildingBreakMinutes:  10,
	CrossBuildingBreakMinutes: 15,
}

func TestGridCutsTheWindowIntoWholeSlots(t *testing.T) {
	t.Parallel()
	// 125 minutes of 10-minute slots: the last 5 minutes go unused.
	if got := baseTiming.SlotCount(); got != 12 {
		t.Errorf("SlotCount = %d, want 12", got)
	}
}

func TestGridRoundsBreaksUpToWholeSlots(t *testing.T) {
	t.Parallel()
	if got, want := baseTiming.Grid(), (Grid{Slots: 12, SameGap: 1, CrossGap: 2}); got != want {
		t.Errorf("Grid = %+v, want %+v", got, want)
	}
	short := baseTiming
	short.SameBuildingBreakMinutes, short.CrossBuildingBreakMinutes = 0, 1
	if got, want := short.Grid(), (Grid{Slots: 12, SameGap: 0, CrossGap: 1}); got != want {
		t.Errorf("Grid = %+v, want %+v", got, want)
	}
}

func TestGridIsEmptyForAWindowShorterThanASlot(t *testing.T) {
	t.Parallel()
	short := baseTiming
	short.WindowEnd = at("2027-02-08T14:09:00Z")
	if got := short.SlotCount(); got != 0 {
		t.Errorf("SlotCount = %d, want 0", got)
	}
}

func TestGridOfATimingWithNoSlotLengthHasNoSlotsAndNoBreaks(t *testing.T) {
	t.Parallel()
	none := baseTiming
	none.SetupMinutes, none.JudgingMinutes, none.TeardownMinutes = 0, 0, 0
	if got := none.Grid(); got != (Grid{}) {
		t.Errorf("Grid = %+v, want none", got)
	}
	if slot, ok := none.SlotAt(baseTiming.WindowStart); ok {
		t.Errorf("SlotAt = %d, want off the grid", slot)
	}
	if got := none.FirstSlotFrom(at("2027-02-08T15:00:00Z")); got != 0 {
		t.Errorf("FirstSlotFrom = %d, want 0", got)
	}
}

func TestStoresSetupStartSubmissionDeadlineAndEnd(t *testing.T) {
	t.Parallel()
	got := baseTiming.AppointmentTimes(3)
	want := AppointmentTimes{StartsAt: at("2027-02-08T14:30:00Z"), DeadlineAt: at("2027-02-08T14:38:00Z"), EndsAt: at("2027-02-08T14:40:00Z")}
	if !got.StartsAt.Equal(want.StartsAt) || !got.DeadlineAt.Equal(want.DeadlineAt) || !got.EndsAt.Equal(want.EndsAt) {
		t.Errorf("AppointmentTimes = %+v, want %+v", got, want)
	}
}

func TestMapsAStartTimeBackToItsSlot(t *testing.T) {
	t.Parallel()
	if slot, ok := baseTiming.SlotAt(baseTiming.SlotStartsAt(7)); !ok || slot != 7 {
		t.Errorf("SlotAt = %d, %v, want 7", slot, ok)
	}
	for _, off := range []string{
		"2027-02-08T14:05:00Z", // between slots
		"2027-02-08T13:50:00Z", // before the window
		"2027-02-08T16:00:00Z", // slot 12 would end after the window
	} {
		if slot, ok := baseTiming.SlotAt(at(off)); ok {
			t.Errorf("SlotAt(%s) = %d, want off the grid", off, slot)
		}
	}
}

func TestFindsTheFirstSlotThatHasNotStarted(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		now  string
		want int
	}{
		{"2027-02-08T13:00:00Z", 0},
		{"2027-02-08T14:20:00Z", 2},
		{"2027-02-08T14:20:01Z", 3},
	} {
		if got := baseTiming.FirstSlotFrom(at(c.now)); got != c.want {
			t.Errorf("FirstSlotFrom(%s) = %d, want %d", c.now, got, c.want)
		}
	}
}

func TestTimingProblems(t *testing.T) {
	t.Parallel()
	with := func(change func(*Timing)) []string {
		timing := baseTiming
		change(&timing)
		return timing.Problems()
	}
	if got := baseTiming.Problems(); len(got) != 0 {
		t.Errorf("a sensible timing has problems: %q", got)
	}
	if got := with(func(x *Timing) { x.WindowEnd = x.WindowStart }); !slices.Equal(got, []string{"End the judging window after it starts."}) {
		t.Errorf("window that ends before it starts: %q", got)
	}
	got := with(func(x *Timing) { x.WindowEnd = at("2027-02-08T14:05:00Z") })
	if want := "The window is shorter than one 10-minute presentation. Lengthen it or shorten the presentation."; len(got) != 1 || got[0] != want {
		t.Errorf("window shorter than one presentation: %q", got)
	}
	got = with(func(x *Timing) {
		x.SetupMinutes, x.JudgingMinutes, x.TeardownMinutes = 0, 1, 0
		x.WindowEnd = x.WindowStart.Add(time.Duration(MaxSlots+1) * time.Minute)
	})
	if want := "That window holds 1441 presentations per room; the most is 1440. Shorten the window or lengthen the presentation."; len(got) != 1 || got[0] != want {
		t.Errorf("more slots than a room can have: %q", got)
	}
	got = with(func(x *Timing) {
		x.WindowStart = at("2027-02-08T14:00:30Z")
		x.CrossBuildingBreakMinutes = 5
	})
	want := []string{
		"Start and end the judging window on a whole minute.",
		"The break for changing buildings cannot be shorter than the break within one building.",
	}
	if !slices.Equal(got, want) {
		t.Errorf("times off the minute and a short cross break: %q", got)
	}
}
