// Package schedule is the built-in presentation schedule solver and the rules it
// answers to. It ports packages/api/src/services/judging/schedule/{slots,inputs,
// rules,solve,aamogh-cp-solver,moves}.ts. Nothing here reads the clock or a random
// source that is not seeded from the inputs, so the same inputs give the same
// schedule: saving re-solves on the server and compares with what the organiser
// previewed.
package schedule

import (
	"fmt"
	"time"
)

// Slot arithmetic for the presentation schedule. A judging window is cut into
// equal slots of setup + judging + teardown minutes, and every appointment starts
// on a slot boundary. Breaks between one project's presentations are counted in
// whole slots, rounded up, so a 15-minute break on a 10-minute grid leaves two
// empty slots rather than one and a half.

// MaxSlots is the most slots one room can have. It keeps move choices and the
// solver's search bounded however long a window an organiser types.
const MaxSlots = 1440

const minuteMillis = 60_000

// Timing is the columns judging_schedule stores, named the same so a saved row fits.
type Timing struct {
	WindowStart, WindowEnd                              time.Time
	SetupMinutes, JudgingMinutes, TeardownMinutes       int32
	SameBuildingBreakMinutes, CrossBuildingBreakMinutes int32
}

// Grid is what the solver works on: the slot count and both breaks in slots.
type Grid struct{ Slots, SameGap, CrossGap int }

func (t Timing) SlotMinutes() int {
	return int(t.SetupMinutes) + int(t.JudgingMinutes) + int(t.TeardownMinutes)
}

// SlotCount is the whole slots that fit in the window; a partial slot at the end
// is unused.
func (t Timing) SlotCount() int {
	windowMillis := t.WindowEnd.UnixMilli() - t.WindowStart.UnixMilli()
	length := int64(t.SlotMinutes())
	if length <= 0 || windowMillis <= 0 {
		return 0
	}
	return int(windowMillis / (length * minuteMillis))
}

// Grid is the slot count and both breaks in whole slots.
func (t Timing) Grid() Grid {
	length := t.SlotMinutes()
	return Grid{
		Slots:    t.SlotCount(),
		SameGap:  breakSlots(int(t.SameBuildingBreakMinutes), length),
		CrossGap: breakSlots(int(t.CrossBuildingBreakMinutes), length),
	}
}

// breakSlots is the empty slots a break needs between two presentations. A
// timing with no slot length has no grid, so its breaks are 0 rather than a
// division by zero.
func breakSlots(breakMinutes, length int) int {
	if length <= 0 {
		return 0
	}
	slots := breakMinutes / length
	if breakMinutes%length > 0 {
		slots++
	}
	return slots
}

// Problems is what is wrong with a timing, as sentences an organiser can act on.
// It is empty when the timing is usable.
func (t Timing) Problems() []string {
	var problems []string
	onMinute := func(d time.Time) bool { return d.UnixMilli()%minuteMillis == 0 }

	if !onMinute(t.WindowStart) || !onMinute(t.WindowEnd) {
		problems = append(problems, "Start and end the judging window on a whole minute.")
	}
	if t.WindowEnd.UnixMilli() <= t.WindowStart.UnixMilli() {
		problems = append(problems, "End the judging window after it starts.")
	} else if count := t.SlotCount(); count < 1 {
		problems = append(problems, fmt.Sprintf("The window is shorter than one %d-minute presentation. Lengthen it or shorten the presentation.", t.SlotMinutes()))
	} else if count > MaxSlots {
		problems = append(problems, fmt.Sprintf("That window holds %d presentations per room; the most is %d. Shorten the window or lengthen the presentation.", count, MaxSlots))
	}
	if t.CrossBuildingBreakMinutes < t.SameBuildingBreakMinutes {
		problems = append(problems, "The break for changing buildings cannot be shorter than the break within one building.")
	}
	return problems
}

func (t Timing) SlotStartsAt(slot int) time.Time {
	return time.UnixMilli(t.WindowStart.UnixMilli() + int64(slot)*int64(t.SlotMinutes())*minuteMillis).UTC()
}

// SlotAt is the slot an appointment starting at startsAt is in, and false off the
// grid.
func (t Timing) SlotAt(startsAt time.Time) (int, bool) {
	offset := startsAt.UnixMilli() - t.WindowStart.UnixMilli()
	length := int64(t.SlotMinutes()) * minuteMillis
	if length <= 0 || offset < 0 || offset%length != 0 {
		return 0, false
	}
	slot := int(offset / length)
	return slot, slot < t.SlotCount()
}

// FirstSlotFrom is the first slot that starts at or after now.
func (t Timing) FirstSlotFrom(now time.Time) int {
	offset := now.UnixMilli() - t.WindowStart.UnixMilli()
	length := int64(t.SlotMinutes()) * minuteMillis
	if offset <= 0 || length <= 0 {
		return 0
	}
	slot := offset / length
	if offset%length > 0 {
		slot++
	}
	return int(slot)
}

// AppointmentTimes are the three times an appointment row stores: when the room
// starts setting up, when judges must have submitted, and when the room is free
// again.
type AppointmentTimes struct{ StartsAt, DeadlineAt, EndsAt time.Time }

func (t Timing) AppointmentTimes(slot int) AppointmentTimes {
	startsAt := t.SlotStartsAt(slot)
	return AppointmentTimes{
		StartsAt:   startsAt,
		DeadlineAt: startsAt.Add(time.Duration(int64(t.SetupMinutes)+int64(t.JudgingMinutes)) * time.Minute),
		EndsAt:     startsAt.Add(time.Duration(t.SlotMinutes()) * time.Minute),
	}
}
