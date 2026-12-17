// ports: packages/api/src/services/judging/schedule/rebalance.test.ts
package schedule

import (
	"reflect"
	"slices"
	"testing"
	"time"
)

var (
	rebalanceNow = at("2027-02-06T15:00:00Z")
	rebalanceMin = time.Minute
)

func ago(d time.Duration) time.Time        { return rebalanceNow.Add(-d) }
func ahead(minutes int) time.Time          { return rebalanceNow.Add(time.Duration(minutes) * rebalanceMin) }
func rebalanceMember(id string) JudgeInput { return JudgeInput{ID: id, Kind: "member"} }
func rebalanceGuest(id string) JudgeInput  { return JudgeInput{ID: id, Kind: "guest"} }
func rebalanceJudges() []JudgeInput {
	return []JudgeInput{rebalanceMember("m1"), rebalanceMember("m2"), rebalanceGuest("gs")}
}

func seen(judgeID string, lastSeen time.Duration, leftAt *time.Time) BoardPresence {
	return BoardPresence{JudgeID: judgeID, JoinedAt: ago(120 * rebalanceMin), LastSeenAt: ago(lastSeen), LeftAt: leftAt}
}

func due(assignedJudgeID *string, startsAt time.Time, open bool, status string) Booking {
	return Booking{AssignedJudgeID: assignedJudgeID, StartsAt: startsAt, Open: open, Status: status}
}

func future(assignedJudgeID *string, startsAt time.Time) Booking {
	return due(assignedJudgeID, startsAt, true, "future")
}

// Judging is under way unless a test says otherwise: something began an hour ago.
var started = due(nil, ahead(-60), false, "complete")

func absentIDs(presence []BoardPresence, appointments ...Booking) []string {
	if appointments == nil {
		appointments = []Booking{started}
	}
	var ids []string
	for id := range AbsentJudgeIDs(rebalanceJudges(), presence, appointments, rebalanceNow) {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

func TestAbsentJudgeIDs(t *testing.T) {
	t.Parallel()
	check := func(t *testing.T, got []string, want ...string) {
		t.Helper()
		if !slices.Equal(got, want) {
			t.Errorf("got %q, want %q", got, want)
		}
	}

	t.Run("keeps a judge who left a room and joined another on the way", func(t *testing.T) {
		check(t, absentIDs([]BoardPresence{seen("m1", 3*rebalanceMin, new(ago(2*rebalanceMin))), seen("m1", 10*time.Second, nil), seen("m2", 0, nil)}))
		// Still walking: left two minutes ago, nothing joined yet.
		check(t, absentIDs([]BoardPresence{seen("m1", 3*rebalanceMin, new(ago(2*rebalanceMin)))}))
	})

	t.Run("counts a judge who left more than five minutes ago and joined nothing", func(t *testing.T) {
		check(t, absentIDs([]BoardPresence{seen("m1", 8*rebalanceMin, new(ago(LeftGrace+time.Millisecond)))}), "m1")
		check(t, absentIDs([]BoardPresence{seen("m1", 8*rebalanceMin, new(ago(6*rebalanceMin))), seen("m2", 0, nil)}), "m1")
	})

	t.Run("counts a judge quiet for more than ten minutes, not one quiet for nine", func(t *testing.T) {
		check(t, absentIDs([]BoardPresence{seen("m1", 9*rebalanceMin, nil)}))
		check(t, absentIDs([]BoardPresence{seen("m1", QuietAfter, nil), seen("m2", 11*rebalanceMin, nil)}), "m2")
	})

	t.Run("counts a judge who missed a presentation and was not seen since it began", func(t *testing.T) {
		missed := due(new("m1"), ago(20*rebalanceMin), false, "missed")
		// No presence at all.
		check(t, absentIDs(nil, started, missed), "m1")
		// Seen only before it began.
		before := seen("m1", 0, nil)
		before.JoinedAt, before.LastSeenAt = ago(90*rebalanceMin), ago(40*rebalanceMin)
		check(t, absentIDs([]BoardPresence{before}, started, missed), "m1")
	})

	t.Run("keeps a judge who missed a presentation but was seen after it began", func(t *testing.T) {
		missed := due(new("m1"), ago(20*rebalanceMin), false, "missed")
		check(t, absentIDs([]BoardPresence{seen("m1", 5*rebalanceMin, nil)}, started, missed))
	})

	t.Run("keeps a judge nobody has seen before judging starts", func(t *testing.T) {
		check(t, absentIDs(nil, future(new("m1"), ahead(5)), future(new("m2"), ahead(8))))
	})

	t.Run("counts a judge never seen once judging is under way and theirs is near", func(t *testing.T) {
		check(t, absentIDs(nil, started, future(new("m1"), ahead(8)), future(new("m2"), ahead(11))), "m1")
	})

	t.Run("keeps a judge never seen while nothing of theirs is near", func(t *testing.T) {
		check(t, absentIDs(nil, started, future(new("m1"), ahead(60)), future(nil, ahead(1))))
	})

	t.Run("leaves guests alone, however quiet", func(t *testing.T) {
		check(t, absentIDs([]BoardPresence{seen("gs", 600*rebalanceMin, new(ago(60*rebalanceMin)))}, started, future(new("gs"), ahead(1))))
	})
}

func TestReceiverIDs(t *testing.T) {
	t.Parallel()
	receivers := func(presence []BoardPresence, absent ...string) []string {
		gone := map[string]bool{}
		for _, id := range absent {
			gone[id] = true
		}
		var ids []string
		for id := range ReceiverIDs(rebalanceJudges(), presence, gone, rebalanceNow) {
			ids = append(ids, id)
		}
		slices.Sort(ids)
		return ids
	}

	t.Run("lets a member with a room open or seen lately take work, and guests always", func(t *testing.T) {
		if got := receivers([]BoardPresence{seen("m1", 0, nil), seen("m2", 9*rebalanceMin, nil)}); !slices.Equal(got, []string{"gs", "m1", "m2"}) {
			t.Errorf("got %v", got)
		}
	})
	t.Run("does not let a member who never arrived take work", func(t *testing.T) {
		if got := receivers([]BoardPresence{seen("m1", 0, nil)}); !slices.Equal(got, []string{"gs", "m1"}) {
			t.Errorf("got %v", got)
		}
	})
	t.Run("does not let an absent member take work", func(t *testing.T) {
		if got := receivers([]BoardPresence{seen("m1", 0, nil), seen("m2", 0, nil)}, "m2"); !slices.Equal(got, []string{"gs", "m1"}) {
			t.Errorf("got %v", got)
		}
	})
	t.Run("lets a member who walked off and is not yet absent take work", func(t *testing.T) {
		if got := receivers([]BoardPresence{seen("m1", 2*rebalanceMin, new(ago(rebalanceMin)))}); !slices.Equal(got, []string{"gs", "m1"}) {
			t.Errorf("got %v", got)
		}
	})
}

func savedAt5(id string, assignedJudgeID *string, over func(*SavedAppointment)) SavedAppointment {
	a := SavedAppointment{ID: id, EntryID: "e-" + id, ChallengeID: "general", RoomID: "g1", Slot: 5, AssignedJudgeID: assignedJudgeID, Open: true}
	if over != nil {
		over(&a)
	}
	return a
}

func TestRebalancePlan(t *testing.T) {
	t.Parallel()
	t.Run("frees open appointments of judges who are gone, and ones with no judge", func(t *testing.T) {
		plan := RebalancePlan([]SavedAppointment{
			savedAt5("a", new("m1"), nil), savedAt5("b", new("m2"), nil), savedAt5("c", nil, nil), savedAt5("d", new("lost"), nil),
		}, map[string]bool{"m2": true})
		var ids []string
		for _, a := range plan.Free {
			ids = append(ids, a.ID)
		}
		if !slices.Equal(ids, []string{"a", "c", "d"}) {
			t.Errorf("got %v", ids)
		}
	})

	t.Run("keeps the open appointments of judges who are here", func(t *testing.T) {
		plan := RebalancePlan([]SavedAppointment{savedAt5("a", new("m1"), nil), savedAt5("b", new("m2"), nil)}, map[string]bool{"m2": true})
		if want := []JudgeAssignment{{EntryID: "e-b", ChallengeID: "general", JudgeID: "m2"}}; !slices.Equal(plan.Keep, want) {
			t.Errorf("got %v", plan.Keep)
		}
	})

	t.Run("ignores appointments that are not open or are removed", func(t *testing.T) {
		plan := RebalancePlan([]SavedAppointment{
			savedAt5("a", new("m1"), func(a *SavedAppointment) { a.Open = false }),
			savedAt5("b", nil, func(a *SavedAppointment) { a.Open = false }),
			savedAt5("c", new("m1"), func(a *SavedAppointment) { a.Removed = true }),
		}, map[string]bool{})
		if !reflect.DeepEqual(plan, Rebalance{}) {
			t.Errorf("got %+v", plan)
		}
	})
}
