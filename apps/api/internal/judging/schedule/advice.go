package schedule

import (
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/DataScience-GT/query/apps/api/internal/jstext"
	"github.com/DataScience-GT/query/apps/api/internal/judging"
)

// What an organiser could change to get a better schedule, worked out from the real
// counts and put in plain words. Pure: the router reads the edition, this only
// counts. At most maxAdvice items, most useful first.

const (
	AdviceJudges       = "judges"
	AdviceSponsorRoom  = "sponsorRoom"
	AdviceUnusedTables = "unusedTables"
	AdviceMoreTables   = "moreTables"
	AdviceWindow       = "window"

	ActionArchiveTables = "archiveTables"
	ActionAddTables     = "addTables"
	ActionAddRooms      = "addRooms"
)

// NewRoom is a room the organiser is advised to add.
type NewRoom struct{ ChallengeID, BuildingID, Name string }

// AdviceAction is something one button can do for the organiser. Type says which
// of the other fields are set:
//
//	archiveTables  RoomIDs
//	addTables      ChallengeID, BuildingID, Count
//	addRooms       Rooms
type AdviceAction struct {
	Type                    string
	RoomIDs                 []string
	ChallengeID, BuildingID string
	Count                   int
	Rooms                   []NewRoom
}

type Advice struct {
	Kind, Message string
	Action        *AdviceAction
}

// AdviceRoom is a room the edition could schedule in, named, with whether it is a
// table.
type AdviceRoom struct {
	PlanRoom
	Name  string
	Table bool
}

const maxAdvice = 4

// tight: past this share of the window, the last presentations leave no slack.
const tight = 0.8

// counts is how often each key appears, and the keys in the order they first do.
type counts struct {
	n    map[string]int
	keys []string
}

func countOf(keys []string) counts {
	c := counts{n: map[string]int{}}
	for _, key := range keys {
		if c.n[key] == 0 {
			c.keys = append(c.keys, key)
		}
		c.n[key]++
	}
	return c
}

func challengeIDsOf(tasks []PlanTask) []string {
	ids := make([]string, len(tasks))
	for i, t := range tasks {
		ids[i] = t.ChallengeID
	}
	return ids
}

func roomChallengeIDs(rooms []PlanRoom) []string {
	ids := make([]string, len(rooms))
	for i, r := range rooms {
		ids[i] = r.ChallengeID
	}
	return ids
}

// SlotsNeeded is the fewest slots the plan needs: no challenge can finish before its
// presentations are spread over its rooms, and no project can finish before its own
// presentations and the breaks between them. Challenges with no room are skipped,
// since more slots do not help them.
func SlotsNeeded(in PlanInputs) int {
	roomsOf := countOf(roomChallengeIDs(in.Rooms))
	needed := 0
	perChallenge := countOf(challengeIDsOf(in.Tasks))
	for _, challengeID := range perChallenge.keys {
		if here := roomsOf.n[challengeID]; here > 0 {
			needed = max(needed, (perChallenge.n[challengeID]+here-1)/here)
		}
	}
	entryIDs := make([]string, len(in.Tasks))
	for i, t := range in.Tasks {
		entryIDs[i] = t.EntryID
	}
	for _, n := range countOf(entryIDs).n {
		needed = max(needed, n+(n-1)*in.SameGap)
	}
	return needed
}

var numbered = regexp.MustCompile(`^(.*?)(\d+)(\D*)$`)

// nextRoomName is a name for one more room beside existing, not used by taken
// (lower case). With no number to count on it is label and one more than the rooms
// there are.
func nextRoomName(existing []string, label string, taken map[string]bool) string {
	var prefix, suffix string
	best, found := 0, false
	for _, name := range existing {
		match := numbered.FindStringSubmatch(name)
		if match == nil {
			continue
		}
		if n, err := strconv.Atoi(match[2]); err == nil && (!found || n > best) {
			prefix, best, suffix, found = match[1], n, match[3], true
		}
	}
	start := len(existing)
	if found {
		start = best
	}
	for n := start + 1; ; n++ {
		name := fmt.Sprintf("%s %d", label, n)
		if found {
			name = prefix + strconv.Itoa(n) + suffix
		}
		if !taken[strings.ToLower(name)] {
			return name
		}
	}
}

// AdviceSource is what AdviceFor counts.
type AdviceSource struct {
	// Inputs is the plan as solved, with the tables the judges can staff.
	Inputs PlanInputs
	Result PlanResult
	// Rooms is every room the edition could schedule in, before any were left out.
	Rooms   []AdviceRoom
	Judges  []JudgeInput
	LabelOf func(challengeID string) string
	// SlotMinutes is the minutes of one slot.
	SlotMinutes int
}

// AdviceFor is what an organiser could change, at most four items.
func AdviceFor(source AdviceSource) []Advice {
	in, result, judges := source.Inputs, source.Result, source.Judges
	var memberJudges []JudgeInput
	for _, j := range judges {
		if j.Kind == judging.KindMember {
			memberJudges = append(memberJudges, j)
		}
	}
	members := len(memberJudges)
	seats := memberSeats(judges)
	guestRooms := guestRoomIDs(judges)
	unstaffed := 0
	for _, r := range in.Rooms {
		if !guestRooms[r.ID] {
			unstaffed++
		}
	}
	spareSeats := 0
	if members > 0 {
		spareSeats = max(0, seats-unstaffed)
	}

	presentations := countOf(challengeIDsOf(in.Tasks))
	roomsOf := countOf(roomChallengeIDs(in.Rooms))
	generalIDs := map[string]bool{}
	for _, t := range in.Tasks {
		if !t.Sponsor {
			generalIDs[t.ChallengeID] = true
		}
	}
	sortedGeneral := slices.Sorted(maps.Keys(generalIDs))
	var found []Advice

	// Last slot (1-based) each challenge uses in the plan.
	finish := map[string]int{}
	if result.OK {
		for _, p := range result.Placements {
			finish[p.ChallengeID] = max(finish[p.ChallengeID], p.Slot+1)
		}
	}
	// latest is the id that finishes last, "" when none finishes at all.
	latest := func(ids []string) string {
		best := ""
		for _, id := range slices.Sorted(slices.Values(ids)) {
			if finish[id] > finish[best] {
				best = id
			}
		}
		return best
	}
	var sponsorIDs []string
	for _, id := range presentations.keys {
		if !generalIDs[id] {
			sponsorIDs = append(sponsorIDs, id)
		}
	}
	sponsorLast, generalLast := latest(sponsorIDs), latest(sortedGeneral)
	sponsorEnd, generalEnd := finish[sponsorLast], finish[generalLast]

	// The window is too short for what is entered.
	if !result.OK {
		needed := SlotsNeeded(in)
		short := slices.ContainsFunc(result.Diagnostics, func(d PlanDiagnostic) bool {
			return d.Kind == DiagnosticCapacity || d.Kind == DiagnosticOverload
		})
		if short && needed > in.Slots {
			found = append(found, Advice{
				Kind: AdviceWindow,
				Message: fmt.Sprintf("The window holds %s per room, and this needs at least %d. Make the window at least %d minutes long.",
					jstext.Plural(in.Slots, "presentation slot", "presentation slots"), needed, needed*source.SlotMinutes),
			})
		}
	}

	// Presentations that would have no judge.
	if result.OK {
		assignment := AssignJudges(in, result.Placements, judges, nil).Assignment
		missing := len(in.Tasks) - len(assignment)
		if missing > 0 && len(JudgeShortfalls(in, result.Placements, judges, assignment)) > 0 {
			judged := map[string]bool{}
			for _, a := range assignment {
				judged[TaskKey(a.EntryID, a.ChallengeID)] = true
			}
			// A challenge no table judge may grade can never be covered by more of them.
			ungradable := slices.ContainsFunc(in.Tasks, func(t PlanTask) bool {
				return !judged[t.key()] && !slices.ContainsFunc(memberJudges, func(j JudgeInput) bool {
					return slices.Contains(j.ChallengeIDs, t.ChallengeID)
				})
			})
			var slotsOfTables []string
			for _, p := range result.Placements {
				if !guestRooms[p.RoomID] {
					slotsOfTables = append(slotsOfTables, strconv.Itoa(p.Slot))
				}
			}
			busiest := 0
			for _, n := range countOf(slotsOfTables).n {
				busiest = max(busiest, n)
			}
			more := max(1, (busiest*(MaxConsecutive+1)+MaxConsecutive-1)/MaxConsecutive-members)
			message := fmt.Sprintf("%s would have no judge. About %s would cover them.", jstext.Plural(missing, "presentation", "presentations"), jstext.Plural(more, "more table judge", "more table judges"))
			if ungradable {
				message = fmt.Sprintf("%s would have no judge. Check that your judges may grade these challenges.", jstext.Plural(missing, "presentation", "presentations"))
			}
			found = append(found, Advice{Kind: AdviceJudges, Message: message})
		}
	}

	// A general challenge needs more tables, and the judges could staff them.
	crowded := func(id string) bool {
		if result.OK {
			return id == generalLast && generalEnd > sponsorEnd && float64(generalEnd) > float64(in.Slots)*tight
		}
		return slices.ContainsFunc(result.Diagnostics, func(d PlanDiagnostic) bool {
			return d.Kind == DiagnosticCapacity && d.ChallengeID == id && d.Rooms > 0
		})
	}
	if i := slices.IndexFunc(sortedGeneral, crowded); i >= 0 && spareSeats > 0 && in.Slots > 0 {
		needy := sortedGeneral[i]
		have := roomsOf.n[needy]
		comfortable := max(1, int(math.Floor(float64(in.Slots)*tight)))
		want := (presentations.n[needy] + comfortable - 1) / comfortable
		add := min(spareSeats, want-have)
		var mine []AdviceRoom
		for _, r := range source.Rooms {
			if r.ChallengeID == needy {
				mine = append(mine, r)
			}
		}
		spot := slices.IndexFunc(mine, func(r AdviceRoom) bool { return r.Table })
		if spot < 0 && len(mine) > 0 {
			spot = 0
		}
		if add >= 1 && spot >= 0 {
			them := "them"
			if add == 1 {
				them = "it"
			}
			message := fmt.Sprintf("%s does not fit in the window and your judges can staff %s. Add %s so it fits.", source.LabelOf(needy), jstext.Plural(add, "more table", "more tables"), them)
			if result.OK {
				message = fmt.Sprintf("%s decides when judging ends and your judges can staff %s. Adding %s would finish sooner.", source.LabelOf(needy), jstext.Plural(add, "more table", "more tables"), them)
			}
			found = append(found, Advice{
				Kind: AdviceMoreTables, Message: message,
				Action: &AdviceAction{Type: ActionAddTables, ChallengeID: needy, BuildingID: mine[spot].BuildingID, Count: add},
			})
		}
	}

	// Sponsor challenges tie for last to finish, and one more room each would help.
	// The day only ends sooner by as much as the slowest of the rest. General finishes
	// where it does because the solver fits it around the sponsors, so its own floor
	// is what counts, not where it finished.
	var tied []string
	for _, id := range sponsorIDs {
		if finish[id] == sponsorEnd {
			tied = append(tied, id)
		}
	}
	slices.Sort(tied)
	if result.OK && sponsorLast != "" && sponsorEnd >= generalEnd {
		bound := func(id string) int {
			p, r := presentations.n[id], roomsOf.n[id]
			if r > 0 {
				return (p + r) / (r + 1)
			}
			return math.MaxInt
		}
		newEnd := 0
		for id := range generalIDs {
			newEnd = max(newEnd, (presentations.n[id]+max(1, roomsOf.n[id])-1)/max(1, roomsOf.n[id]))
		}
		for _, id := range sponsorIDs {
			if !slices.Contains(tied, id) {
				newEnd = max(newEnd, finish[id])
			}
		}
		for _, id := range tied {
			newEnd = max(newEnd, bound(id))
		}
		saved := sponsorEnd - newEnd
		spots := make([]*AdviceRoom, len(tied))
		everySpot := true
		for i, id := range tied {
			if k := slices.IndexFunc(source.Rooms, func(r AdviceRoom) bool { return r.ChallengeID == id }); k >= 0 {
				spots[i] = &source.Rooms[k]
			} else {
				everySpot = false
			}
		}
		if saved >= 1 && everySpot {
			taken := map[string]map[string]bool{}
			rooms := make([]NewRoom, len(tied))
			for i, id := range tied {
				building := spots[i].BuildingID
				if taken[building] == nil {
					taken[building] = map[string]bool{}
					for _, room := range source.Rooms {
						if room.BuildingID == building {
							taken[building][strings.ToLower(room.Name)] = true
						}
					}
				}
				var existing []string
				for _, r := range source.Rooms {
					if r.ChallengeID == id {
						existing = append(existing, r.Name)
					}
				}
				name := nextRoomName(existing, source.LabelOf(id), taken[building])
				taken[building][strings.ToLower(name)] = true
				rooms[i] = NewRoom{ChallengeID: id, BuildingID: building, Name: name}
			}
			labels := make([]string, len(tied))
			for i, id := range tied {
				labels[i] = source.LabelOf(id)
			}
			var who string
			switch {
			case len(labels) == 1:
				who = labels[0] + " decides"
			case len(labels) > 4:
				who = fmt.Sprintf("%d sponsors decide", len(labels))
			default:
				who = strings.Join(labels[:len(labels)-1], ", ") + " and " + labels[len(labels)-1] + " decide"
			}
			forIt, anotherJudge := "each", "more judges"
			if len(tied) == 1 {
				forIt, anotherJudge = "for it", "another judge"
			}
			needsJudge := ""
			if members > 0 && unstaffed+len(tied) > seats {
				needsJudge = " It would also need " + anotherJudge + "."
			}
			found = append(found, Advice{
				Kind:    AdviceSponsorRoom,
				Message: fmt.Sprintf("%s when judging ends. One more room %s would finish about %d min sooner.%s", who, forIt, saved*source.SlotMinutes, needsJudge),
				Action:  &AdviceAction{Type: ActionAddRooms, Rooms: rooms},
			})
		}
	}

	// Tables the judges cannot staff are not scheduled; hide them.
	used := map[string]bool{}
	for _, room := range in.Rooms {
		used[room.ID] = true
	}
	var unused []string
	for _, room := range source.Rooms {
		if room.Table && !used[room.ID] {
			unused = append(unused, room.ID)
		}
	}
	if len(unused) > 0 {
		found = append(found, Advice{
			Kind:    AdviceUnusedTables,
			Message: fmt.Sprintf("%s won't be used with %s. Archive them so they don't show on the room list.", jstext.Plural(len(unused), "table", "tables"), jstext.Plural(members, "table judge", "table judges")),
			Action:  &AdviceAction{Type: ActionArchiveTables, RoomIDs: unused},
		})
	}

	return found[:min(len(found), maxAdvice)]
}
