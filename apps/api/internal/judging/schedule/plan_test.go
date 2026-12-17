// ports: packages/api/src/services/judging/schedule/judge-plan.test.ts
package schedule

import (
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	"github.com/DataScience-GT/query/apps/api/internal/judging"
)

func challenge(id string, over func(*dbq.JudgingChallenge)) dbq.JudgingChallenge {
	c := dbq.JudgingChallenge{ID: id, Mode: judging.ModeScheduled, Label: id}
	if over != nil {
		over(&c)
	}
	return c
}

// General and one sponsor are scheduled; MLH is a group of two unscheduled prizes.
var planChallenges = []dbq.JudgingChallenge{
	challenge("general", func(c *dbq.JudgingChallenge) { c.IsGeneral = true }),
	challenge("acme", nil),
	challenge("mlh", func(c *dbq.JudgingChallenge) { c.IsGroup, c.Mode = true, judging.ModeUnscheduled }),
	challenge("mongo", func(c *dbq.JudgingChallenge) { c.ParentID, c.Mode = new("mlh"), judging.ModeUnscheduled }),
}

var planRoomsFixture = []PlanRoom{room("g1", "general", "ENG"), room("a1", "acme", "HEC")}

var judgeRows = []JudgeRow{
	{ID: "m1", Kind: judging.KindMember, UserID: new("u1"), DisplayName: "Ada"},
	{ID: "gs", Kind: judging.KindGuest, DisplayName: "Grace"},
	{ID: "lost", Kind: judging.KindGuest, DisplayName: "Nobody"},
}

func TestRosterOf(t *testing.T) {
	t.Parallel()
	roster := func(over func(*RosterSource)) Roster {
		source := RosterSource{
			Judges:     judgeRows,
			Seats:      []GuestSeat{{JudgeID: "gs", RoomID: "a1", CreatedAt: at("2027-02-06T12:00:00Z")}},
			Challenges: planChallenges,
			Rooms:      planRoomsFixture,
		}
		if over != nil {
			over(&source)
		}
		return RosterOf(source)
	}
	ids := func(r Roster) []string {
		var out []string
		for _, j := range r.Judges {
			out = append(out, j.ID)
		}
		return out
	}

	t.Run("lets a member grade every scheduled challenge and a guest only their room's", func(t *testing.T) {
		want := []JudgeInput{
			{ID: "gs", Kind: judging.KindGuest, ChallengeIDs: []string{"acme"}, RoomID: new("a1")},
			{ID: "m1", Kind: judging.KindMember, ChallengeIDs: []string{"acme", "general"}},
		}
		if got := roster(nil).Judges; !reflect.DeepEqual(got, want) {
			t.Errorf("got %+v", got)
		}
	})

	t.Run("leaves out a guest with no session, or whose room takes no appointments", func(t *testing.T) {
		if got := ids(roster(func(s *RosterSource) { s.Seats = nil })); !slices.Equal(got, []string{"m1"}) {
			t.Errorf("no session: %v", got)
		}
		got := ids(roster(func(s *RosterSource) {
			s.Seats = []GuestSeat{{JudgeID: "gs", RoomID: "unscheduled-room", CreatedAt: time.Now()}}
		}))
		if !slices.Equal(got, []string{"m1"}) {
			t.Errorf("unscheduled room: %v", got)
		}
	})

	t.Run("seats a guest in the room of their latest session", func(t *testing.T) {
		got := roster(func(s *RosterSource) {
			s.Seats = []GuestSeat{
				{JudgeID: "gs", RoomID: "g1", CreatedAt: at("2027-02-06T09:00:00Z")},
				{JudgeID: "gs", RoomID: "a1", CreatedAt: at("2027-02-06T13:00:00Z")},
				{JudgeID: "gs", RoomID: "g1", CreatedAt: at("2027-02-06T11:00:00Z")},
			}
		})
		i := slices.IndexFunc(got.Judges, func(j JudgeInput) bool { return j.ID == "gs" })
		if i < 0 || *got.Judges[i].RoomID != "a1" || !slices.Equal(got.Judges[i].ChallengeIDs, []string{"acme"}) {
			t.Errorf("got %+v", got.Judges)
		}
	})

	t.Run("names every judge, including those it cannot assign", func(t *testing.T) {
		if got := roster(nil).Names["lost"]; got != "Nobody" {
			t.Errorf("got %q", got)
		}
	})
}

func saved(id string, over func(*SavedAppointment)) SavedAppointment {
	a := SavedAppointment{ID: id, EntryID: "e-" + id, ChallengeID: "general", RoomID: "g1", Open: true}
	if over != nil {
		over(&a)
	}
	return a
}

func TestJudgePlanOf(t *testing.T) {
	t.Parallel()
	plan := func(appointments ...SavedAppointment) JudgePlan {
		return JudgePlanOf(JudgePlanSource{
			Rooms: []MoveRoom{
				{ID: "g1", ChallengeID: "general", BuildingID: new("ENG")},
				{ID: "a1", ChallengeID: "acme", BuildingID: new("HEC")},
				{ID: "old", ChallengeID: "general"},
			},
			SponsorChallengeIDs: map[string]bool{"acme": true},
			Grid:                Grid{Slots: 10, SameGap: 1, CrossGap: 2},
			Appointments:        appointments,
			JudgeIDs:            map[string]bool{"m1": true, "m2": true},
		})
	}
	entryIDs := func(p JudgePlan) []string {
		var out []string
		for _, pl := range p.Placements {
			out = append(out, pl.EntryID)
		}
		return out
	}

	t.Run("plans the appointments that are open or already have a judge", func(t *testing.T) {
		got := plan(
			saved("open", nil),
			saved("kept", func(a *SavedAppointment) { a.Open, a.AssignedJudgeID, a.Slot = false, new("m1"), 3 }),
			saved("under-way", func(a *SavedAppointment) { a.Open, a.Slot = false, 5 }),
			saved("gone", func(a *SavedAppointment) { a.Removed, a.AssignedJudgeID, a.Slot = true, new("m1"), 6 }),
		)
		if want := []string{"e-open", "e-kept"}; !slices.Equal(entryIDs(got), want) || len(got.Inputs.Tasks) != 2 {
			t.Errorf("placements %v, tasks %v", entryIDs(got), got.Inputs.Tasks)
		}
		wantKeep := []JudgeAssignment{{EntryID: "e-kept", ChallengeID: "general", JudgeID: "m1"}}
		if !slices.Equal(got.Keep, wantKeep) || !slices.Equal(got.Current, got.Keep) {
			t.Errorf("keep %v, current %v", got.Keep, got.Current)
		}
	})

	t.Run("marks sponsor challenges and gives a room without a building its own", func(t *testing.T) {
		got := plan(saved("s", func(a *SavedAppointment) { a.ChallengeID, a.RoomID = "acme", "a1" }))
		if !got.Inputs.Tasks[0].Sponsor {
			t.Error("not a sponsor task")
		}
		i := slices.IndexFunc(got.Inputs.Rooms, func(r PlanRoom) bool { return r.ID == "old" })
		if got.Inputs.Rooms[i].BuildingID != "room:old" {
			t.Errorf("building %q", got.Inputs.Rooms[i].BuildingID)
		}
		if got.Inputs.Slots != 10 || got.Inputs.SameGap != 1 || got.Inputs.CrossGap != 2 {
			t.Errorf("grid %+v", got.Inputs)
		}
	})

	t.Run("counts a judge on an open appointment as current, not kept", func(t *testing.T) {
		got := plan(saved("o", func(a *SavedAppointment) { a.AssignedJudgeID = new("m1") }))
		if len(got.Keep) != 0 || len(got.Current) != 1 {
			t.Errorf("keep %v, current %v", got.Keep, got.Current)
		}
	})

	t.Run("drops an appointment under way whose judge has left the roster", func(t *testing.T) {
		// Kept, it would hold a presentation for a judge nobody can plan around, and
		// CP-SAT's answer would be refused for not keeping it.
		got := plan(
			saved("gone-judge", func(a *SavedAppointment) { a.Open, a.AssignedJudgeID, a.Slot = false, new("g9"), 2 }),
			saved("open-gone-judge", func(a *SavedAppointment) { a.AssignedJudgeID, a.Slot = new("g9"), 4 }),
		)
		if want := []string{"e-open-gone-judge"}; !slices.Equal(entryIDs(got), want) || len(got.Keep) != 0 {
			t.Errorf("placements %v, keep %v", entryIDs(got), got.Keep)
		}
	})
}

func TestJudgeChanges(t *testing.T) {
	t.Parallel()
	// lists the open appointments whose judge differs, null where nobody is left
	appointments := []SavedAppointment{
		saved("same", func(a *SavedAppointment) { a.AssignedJudgeID = new("m1") }),
		saved("new", nil),
		saved("moved", func(a *SavedAppointment) { a.AssignedJudgeID = new("m1") }),
		saved("dropped", func(a *SavedAppointment) { a.AssignedJudgeID = new("m1") }),
		saved("closed", func(a *SavedAppointment) { a.Open, a.AssignedJudgeID = false, new("m1") }),
	}
	got := JudgeChanges(appointments, []JudgeAssignment{
		{EntryID: "e-same", ChallengeID: "general", JudgeID: "m1"},
		{EntryID: "e-new", ChallengeID: "general", JudgeID: "m2"},
		{EntryID: "e-moved", ChallengeID: "general", JudgeID: "m2"},
		{EntryID: "e-closed", ChallengeID: "general", JudgeID: "m2"},
	})
	want := []JudgeChange{{ID: "new", AssignedJudgeID: new("m2")}, {ID: "moved", AssignedJudgeID: new("m2")}, {ID: "dropped"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v", got)
	}
}

func TestJudgeChoices(t *testing.T) {
	t.Parallel()
	roster := RosterOf(RosterSource{
		Judges:     judgeRows,
		Seats:      []GuestSeat{{JudgeID: "gs", RoomID: "a1", CreatedAt: time.Now()}},
		Challenges: planChallenges,
		Rooms:      planRoomsFixture,
	})

	t.Run("offers the judges who may grade the appointment there, and marks the booked", func(t *testing.T) {
		target := saved("t", func(a *SavedAppointment) { a.Slot = 2 })
		all := []SavedAppointment{target, saved("other", func(a *SavedAppointment) {
			a.RoomID, a.ChallengeID, a.Slot, a.AssignedJudgeID = "a1", "acme", 2, new("m1")
		})}
		if got, want := JudgeChoices(roster, target, all), []JudgeChoice{{JudgeID: "m1", BookedWith: new("other")}}; !reflect.DeepEqual(got, want) {
			t.Errorf("got %+v", got)
		}
		// Free once their other appointment is at another time.
		all[1].Slot = 4
		if got, want := JudgeChoices(roster, target, all), []JudgeChoice{{JudgeID: "m1"}}; !reflect.DeepEqual(got, want) {
			t.Errorf("got %+v", got)
		}
	})

	t.Run("offers a guest only their own room", func(t *testing.T) {
		sponsor := saved("s", func(a *SavedAppointment) { a.ChallengeID, a.RoomID = "acme", "a1" })
		var ids []string
		for _, c := range JudgeChoices(roster, sponsor, []SavedAppointment{sponsor}) {
			ids = append(ids, c.JudgeID)
		}
		if !slices.Equal(ids, []string{"gs", "m1"}) {
			t.Errorf("got %v", ids)
		}
	})

	t.Run("ignores a booking for a project no longer entered", func(t *testing.T) {
		target := saved("t", func(a *SavedAppointment) { a.Slot = 2 })
		gone := saved("g", func(a *SavedAppointment) {
			a.Removed, a.Slot, a.AssignedJudgeID, a.RoomID, a.ChallengeID = true, 2, new("m1"), "a1", "acme"
		})
		if got := JudgeChoices(roster, target, []SavedAppointment{target, gone}); got[0].BookedWith != nil {
			t.Errorf("got %+v", got[0])
		}
	})
}
