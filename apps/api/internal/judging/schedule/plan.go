package schedule

import (
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	"github.com/DataScience-GT/query/apps/api/internal/judging"
	"github.com/DataScience-GT/query/apps/api/internal/judging/grade"
)

// What the router hands the judge assigner and reads back: who can judge, which saved
// appointments are up for assignment, and the numbers the board shows. No database in
// here; the router reads the rows and writes the result.

// JudgeRow is a judge of the edition.
type JudgeRow struct {
	ID, Kind    string
	UserID      *string
	DisplayName string
}

// GuestSeat is a guest's session: the room they scanned in at.
type GuestSeat struct {
	JudgeID, RoomID string
	CreatedAt       time.Time
}

// TeamMember says a judge is on the team behind a project.
type TeamMember struct{ JudgeID, EntryID string }

type Roster struct {
	// Judges can be given presentations: members, and guests with a room. They are in
	// id order.
	Judges []JudgeInput
	// Names is every judge's name, those who cannot be given presentations too.
	Names map[string]string
}

type RosterSource struct {
	Judges []JudgeRow
	// Seats are the sessions that have not been revoked.
	Seats []GuestSeat
	// Teams are the judges who are on a project's team.
	Teams      []TeamMember
	Challenges []dbq.JudgingChallenge
	// Rooms are the rooms that take appointments.
	Rooms []PlanRoom
}

// RosterOf is the judges an edition can assign. A member may grade whatever the judge
// desk lets them see; a guest only their room's challenge (grade.InJudgeScope), and
// only in that room, which is the room of their latest session. A guest with no
// session, or whose room takes no appointments, has nothing to grade.
func RosterOf(source RosterSource) Roster {
	scheduled := slices.Sorted(maps.Keys(ScheduledChallengeIDs(source.Challenges)))
	rooms := make(map[string]PlanRoom, len(source.Rooms))
	for _, room := range source.Rooms {
		rooms[room.ID] = room
	}
	seatOf := map[string]GuestSeat{}
	for _, seat := range source.Seats {
		if current, ok := seatOf[seat.JudgeID]; !ok || seat.CreatedAt.After(current.CreatedAt) {
			seatOf[seat.JudgeID] = seat
		}
	}

	teamsOf := map[string][]string{}
	for _, t := range source.Teams {
		teamsOf[t.JudgeID] = append(teamsOf[t.JudgeID], t.EntryID)
	}

	// Only the scope is read from these principals.
	inScope := func(principal *judging.Principal) []string {
		var ids []string
		for _, id := range scheduled {
			if grade.InJudgeScope(principal, source.Challenges, id) {
				ids = append(ids, id)
			}
		}
		return ids
	}
	var judges []JudgeInput
	names := make(map[string]string, len(source.Judges))
	for _, row := range source.Judges {
		names[row.ID] = row.DisplayName
		if row.Kind == judging.KindMember {
			judges = append(judges, JudgeInput{ID: row.ID, Kind: judging.KindMember, ChallengeIDs: inScope(&judging.Principal{Kind: judging.KindMember}), TeamEntryIDs: teamsOf[row.ID]})
			continue
		}
		room, ok := rooms[seatOf[row.ID].RoomID]
		if !ok {
			continue
		}
		judges = append(judges, JudgeInput{
			ID: row.ID, Kind: judging.KindGuest, RoomID: &room.ID, TeamEntryIDs: teamsOf[row.ID],
			ChallengeIDs: inScope(&judging.Principal{Kind: judging.KindGuest, RoomID: room.ID, RoomChallengeID: room.ChallengeID}),
		})
	}
	slices.SortFunc(judges, func(a, b JudgeInput) int { return strings.Compare(a.ID, b.ID) })
	return Roster{Judges: judges, Names: names}
}

// SavedAppointment is an appointment of the saved schedule.
type SavedAppointment struct {
	ID, EntryID, ChallengeID, RoomID string
	Slot                             int
	AssignedJudgeID                  *string
	// Removed: entered no more, so it needs no judge.
	Removed bool
	// Open: not started, nothing evaluated or drafted, so its judge may be chosen anew.
	Open bool
}

// JudgePlanSource is the saved schedule as the judge assigner reads it.
type JudgePlanSource struct {
	// Rooms is every room, archived ones too; a room with no building counts as its
	// own.
	Rooms               []MoveRoom
	SponsorChallengeIDs map[string]bool
	Grid                Grid
	Appointments        []SavedAppointment
	// JudgeIDs are the judges on the roster: those who can be given presentations.
	JudgeIDs map[string]bool
}

// JudgePlan is what the assigner takes.
type JudgePlan struct {
	Inputs     PlanInputs
	Placements []Placement
	// Keep is the judges of the appointments that are not open, which stay.
	Keep []JudgeAssignment
	// Current is every judge there is now.
	Current []JudgeAssignment
}

// JudgePlanOf is the appointments still entered that are open or already have a judge.
func JudgePlanOf(source JudgePlanSource) JudgePlan {
	// One that is over or under way with nobody assigned has no judge to find, and one
	// whose judge has left the roster ties up nobody who is still on it.
	var live []SavedAppointment
	for _, a := range source.Appointments {
		if !a.Removed && (a.Open || (a.AssignedJudgeID != nil && source.JudgeIDs[*a.AssignedJudgeID])) {
			live = append(live, a)
		}
	}
	plan := JudgePlan{Inputs: PlanInputs{Slots: source.Grid.Slots, SameGap: source.Grid.SameGap, CrossGap: source.Grid.CrossGap}}
	for _, room := range source.Rooms {
		building := "room:" + room.ID
		if room.BuildingID != nil {
			building = *room.BuildingID
		}
		plan.Inputs.Rooms = append(plan.Inputs.Rooms, PlanRoom{ID: room.ID, ChallengeID: room.ChallengeID, BuildingID: building})
	}
	for _, a := range live {
		plan.Inputs.Tasks = append(plan.Inputs.Tasks, PlanTask{EntryID: a.EntryID, ChallengeID: a.ChallengeID, Sponsor: source.SponsorChallengeIDs[a.ChallengeID]})
		plan.Placements = append(plan.Placements, Placement{EntryID: a.EntryID, ChallengeID: a.ChallengeID, RoomID: a.RoomID, Slot: a.Slot})
		if a.AssignedJudgeID != nil && *a.AssignedJudgeID != "" {
			given := JudgeAssignment{EntryID: a.EntryID, ChallengeID: a.ChallengeID, JudgeID: *a.AssignedJudgeID}
			plan.Current = append(plan.Current, given)
			if !a.Open {
				plan.Keep = append(plan.Keep, given)
			}
		}
	}
	return plan
}

// JudgeChange is the new judge of an appointment, nil where it now has none.
type JudgeChange struct {
	ID              string
	AssignedJudgeID *string
}

// JudgeChanges is what assignment changes on the open appointments: the new judge of
// every one whose judge differs.
func JudgeChanges(appointments []SavedAppointment, assignment []JudgeAssignment) []JudgeChange {
	chosen := make(map[string]string, len(assignment))
	for _, a := range assignment {
		chosen[TaskKey(a.EntryID, a.ChallengeID)] = a.JudgeID
	}
	var changes []JudgeChange
	for _, a := range appointments {
		if !a.Open || a.Removed {
			continue
		}
		var judgeID *string
		if id, ok := chosen[TaskKey(a.EntryID, a.ChallengeID)]; ok {
			judgeID = &id
		}
		if (judgeID == nil) != (a.AssignedJudgeID == nil) || (judgeID != nil && *judgeID != *a.AssignedJudgeID) {
			changes = append(changes, JudgeChange{ID: a.ID, AssignedJudgeID: judgeID})
		}
	}
	return changes
}

// JudgeChoice is a judge who may grade an appointment, and the appointment of theirs
// in the same slot if they are already booked.
type JudgeChoice struct {
	JudgeID    string
	BookedWith *string
}

// JudgeChoices is the judges who may grade appointment, and whether each is free in
// its slot.
func JudgeChoices(roster Roster, appointment SavedAppointment, all []SavedAppointment) []JudgeChoice {
	var choices []JudgeChoice
	for _, judge := range roster.Judges {
		if !judge.MayGrade(appointment.EntryID, appointment.ChallengeID, appointment.RoomID) {
			continue
		}
		choice := JudgeChoice{JudgeID: judge.ID}
		for _, other := range all {
			if other.ID != appointment.ID && !other.Removed && other.AssignedJudgeID != nil && *other.AssignedJudgeID == judge.ID && other.Slot == appointment.Slot {
				choice.BookedWith = &other.ID
				break
			}
		}
		choices = append(choices, choice)
	}
	return choices
}
