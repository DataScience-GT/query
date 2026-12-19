package judging

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	"github.com/DataScience-GT/query/apps/api/internal/jstext"
)

// The organiser's launch checklist: what has to be true before judges take their
// rooms and tables and hackers look up their times. Reads every area's tables
// directly; nothing here writes.

// What a room is.
const (
	KindRoom  = "room"
	KindTable = "table"
)

// What state judging is in.
const (
	StateDraft  = "draft"
	StateOpen   = "open"
	StateClosed = "closed"
)

// ChecklistRoom is a room or table serving a scheduled challenge.
type ChecklistRoom struct {
	Name                 string
	Kind                 string
	HasBuilding, HasLink bool
}

// ScheduledRoot is a top-level scheduled challenge that has projects in it, with
// its rooms.
type ScheduledRoot struct {
	Label string
	Rooms []ChecklistRoom
}

// ChecklistFacts is what the checklist is built from.
type ChecklistFacts struct {
	DevpostEntries, PortalEntries int32
	RatingItems                   int32
	GroupsInitialized             bool
	ScheduledRoots                []ScheduledRoot
	ScheduleSaved                 bool
	State                         string
	ClaimsStarted                 bool
	ItineraryPublished            bool
}

// ChecklistItem is one step. Key is projects, rubric, rooms, schedule, open, claims
// or itinerary, in the order an organiser works through them. Hint is one line:
// what is there, or what to do next.
type ChecklistItem struct {
	Key   string
	Label string
	Done  bool
	Hint  string
}

// StateChangeProblem is why judging cannot move from one state to another, or ""
// when it can. Draft opens once the rubric has a rating to give; open and closed
// swap freely; going back to draft is only for before anyone has scored, drafts
// included.
func StateChangeProblem(from, to string, ratingItems int32, hasEvaluations bool) string {
	if from == to {
		return ""
	}
	switch to {
	case StateOpen:
		if from == StateDraft && ratingItems == 0 {
			return "Add at least one rating question to the rubric before opening judging."
		}
		return ""
	case StateClosed:
		if from == StateDraft {
			return "Judging has not been opened yet, so there is nothing to close."
		}
		return ""
	}
	if hasEvaluations {
		return "Judges have started scoring, so judging cannot go back to draft. Close it instead, or drop evaluations from Resets."
	}
	return ""
}

// RubricLockReason is why the rubric cannot be edited now, or "" when it can.
// Evaluations are stored against its items, so it is fixed from the moment judging
// opens.
func RubricLockReason(state string, scheduleSaved, hasEvaluations bool) string {
	switch {
	case hasEvaluations:
		return "Judges have scored with this rubric. Drop evaluations from Resets to change it."
	case state != StateDraft:
		return "Judging has been opened, so the rubric is fixed. Set judging back to draft to edit it."
	case scheduleSaved:
		return "A schedule is saved. Drop it on the Schedule tab to change the rubric."
	}
	return ""
}

// Steps that only mean something once projects exist. With none imported,
// "nothing needs a room" and "nothing needs claiming" are true of an empty
// edition, and counting them made a new one read as partly ready.
const waitsForProjects = "Waits for projects. Import or promote them first."

func roomsItem(f ChecklistFacts) (done bool, hint string) {
	if f.DevpostEntries+f.PortalEntries == 0 {
		return false, waitsForProjects
	}
	if len(f.ScheduledRoots) == 0 {
		return true, "No scheduled challenge has projects yet, so no room or table is needed."
	}
	for _, root := range f.ScheduledRoots {
		if len(root.Rooms) == 0 {
			return false, fmt.Sprintf("%s has no room or table. Add one on the Rooms tab.", root.Label)
		}
		room := firstRoom(root.Rooms, func(r ChecklistRoom) bool { return !r.HasBuilding })
		if room == nil {
			room = firstRoom(root.Rooms, func(r ChecklistRoom) bool { return !r.HasLink })
		}
		if room != nil {
			if room.HasBuilding {
				return false, fmt.Sprintf("%s has no QR link. Generate one on the Rooms tab.", room.Name)
			}
			return false, fmt.Sprintf("%s has no building. The schedule needs it to plan the walk between presentations.", room.Name)
		}
	}
	var stations, tables int
	for _, root := range f.ScheduledRoots {
		for _, room := range root.Rooms {
			stations++
			if room.Kind == KindTable {
				tables++
			}
		}
	}
	var counted []string
	if rooms := stations - tables; rooms > 0 {
		counted = append(counted, jstext.Plural(rooms, "room", "rooms"))
	}
	if tables > 0 {
		counted = append(counted, jstext.Plural(tables, "table", "tables"))
	}
	return true, fmt.Sprintf("%s across %s, each with a building and a QR link.",
		strings.Join(counted, " and "), jstext.Plural(len(f.ScheduledRoots), "scheduled challenge", "scheduled challenges"))
}

func firstRoom(rooms []ChecklistRoom, match func(ChecklistRoom) bool) *ChecklistRoom {
	if i := slices.IndexFunc(rooms, match); i >= 0 {
		return &rooms[i]
	}
	return nil
}

// BuildChecklist is the checklist, in the order an organiser works through it.
func BuildChecklist(f ChecklistFacts) []ChecklistItem {
	total := f.DevpostEntries + f.PortalEntries
	rubricReady := f.RatingItems > 0 && f.GroupsInitialized
	roomsDone, roomsHint := roomsItem(f)

	projectsHint := "Import the Devpost submissions export, or promote portal submissions."
	if total > 0 {
		projectsHint = fmt.Sprintf("%s: %d from Devpost, %d from portal submissions.", jstext.Plural(int(total), "project", "projects"), f.DevpostEntries, f.PortalEntries)
	}

	rubricHint := fmt.Sprintf("%s; starter groups are in place.", jstext.Plural(int(f.RatingItems), "rating question", "rating questions"))
	switch {
	case !f.GroupsInitialized:
		rubricHint = "Create the starter groups on the Challenges tab."
	case f.RatingItems == 0:
		rubricHint = "Add at least one rating question to the rubric."
	}

	scheduleHint := "Preview a schedule on the Schedule tab and save it."
	if f.ScheduleSaved {
		scheduleHint = "Judges and hackers see the saved times."
	}

	openHint := "Open judging when judges are ready to score."
	switch f.State {
	case StateOpen:
		openHint = "Judges can submit and edit evaluations."
	case StateClosed:
		openHint = "Judging is closed. Reopen it to let judges submit again."
	}

	claimsHint := "Email claim links so hackers can find their projects."
	switch {
	case f.ClaimsStarted:
		claimsHint = "Hackers have started claiming their Devpost projects."
	case total == 0:
		claimsHint = waitsForProjects
	case f.DevpostEntries == 0:
		claimsHint = "Every project came from the portal, so hackers are already linked."
	}

	itineraryHint := "Publish the itinerary once the schedule is final."
	if f.ItineraryPublished {
		itineraryHint = "Hackers can see where and when they present."
	}

	return []ChecklistItem{
		{"projects", "Projects imported", total > 0, projectsHint},
		{"rubric", "Rubric and challenge groups ready", rubricReady, rubricHint},
		{"rooms", "Rooms or tables set up for scheduled challenges", roomsDone, roomsHint},
		{"schedule", "Schedule saved", f.ScheduleSaved, scheduleHint},
		{"open", "Judging open", f.State == StateOpen, openHint},
		{"claims", "Claims started", f.ClaimsStarted || (total > 0 && f.DevpostEntries == 0), claimsHint},
		{"itinerary", "Itinerary published", f.ItineraryPublished, itineraryHint},
	}
}

// ReadChecklistFacts gathers the checklist's facts for one edition. It makes the
// edition's config row if there is none.
func ReadChecklistFacts(ctx context.Context, db dbq.DBTX, hackathonID string) (ChecklistFacts, error) {
	config, err := EnsureConfig(ctx, db, hackathonID)
	if err != nil {
		return ChecklistFacts{}, err
	}
	q := dbq.New(db)
	facts := ChecklistFacts{
		GroupsInitialized:  config.GroupsInitializedAt != nil,
		State:              config.State,
		ClaimsStarted:      config.ClaimsStartedAt != nil,
		ItineraryPublished: config.ItineraryPublished,
	}

	counts, err := q.JudgingEntryCountsBySource(ctx, hackathonID)
	if err != nil {
		return facts, err
	}
	for _, c := range counts {
		switch c.Source {
		case "devpost":
			facts.DevpostEntries = c.N
		case "portal":
			facts.PortalEntries = c.N
		}
	}
	if facts.RatingItems, err = q.JudgingRatingItemCount(ctx, hackathonID); err != nil {
		return facts, err
	}
	if facts.ScheduleSaved, err = q.JudgingScheduleSaved(ctx, hackathonID); err != nil {
		return facts, err
	}
	roots, err := q.JudgingScheduledRoots(ctx, hackathonID)
	if err != nil {
		return facts, err
	}
	rooms, err := q.JudgingLiveRooms(ctx, hackathonID)
	if err != nil {
		return facts, err
	}

	slices.SortStableFunc(roots, func(a, b dbq.JudgingScheduledRootsRow) int { return jstext.LocaleCompare(a.Label, b.Label) })
	for _, root := range roots {
		scheduled := ScheduledRoot{Label: root.Label, Rooms: []ChecklistRoom{}}
		for _, room := range rooms {
			if room.ChallengeID == root.ID {
				scheduled.Rooms = append(scheduled.Rooms, ChecklistRoom{room.Name, room.Kind, room.HasBuilding, room.HasLink})
			}
		}
		facts.ScheduledRoots = append(facts.ScheduledRoots, scheduled)
	}
	return facts, nil
}
