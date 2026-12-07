package schedule

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	"github.com/DataScience-GT/query/sites/backend/internal/judging"
)

// What the solver is given. Only rooms that can host a timed presentation count:
// not archived, in a building (travel time depends on it), and serving a
// top-level challenge judged on the schedule. A task is one project presenting for
// one such challenge.

type PlanRoom struct{ ID, ChallengeID, BuildingID string }

// PlanTask is one project presenting for one challenge. Sponsor is every challenge
// but the general ones; those finish first.
type PlanTask struct {
	EntryID, ChallengeID string
	Sponsor              bool
}

// Plan is the rooms and tasks a solve is about, before the timing gives it a grid.
type Plan struct {
	Rooms []PlanRoom
	Tasks []PlanTask
}

// PlanInputs is a Plan on a grid.
type PlanInputs struct {
	Rooms []PlanRoom
	Tasks []PlanTask
	Slots int
	// SameGap is the empty slots between two presentations in the same building.
	SameGap int
	// CrossGap is the empty slots when the project walks to another building.
	CrossGap int
}

// Placement is one task in one room at one slot.
type Placement struct {
	EntryID, ChallengeID, RoomID string
	Slot                         int
}

// Membership is a judging_entry_challenge row whose entry is not deleted.
type Membership struct{ EntryID, ChallengeID string }

func TaskKey(entryID, challengeID string) string { return entryID + ":" + challengeID }

func (t PlanTask) key() string { return TaskKey(t.EntryID, t.ChallengeID) }

func (p Placement) key() string { return TaskKey(p.EntryID, p.ChallengeID) }

func compareTasks(a, b PlanTask) int {
	return cmp.Or(strings.Compare(a.EntryID, b.EntryID), strings.Compare(a.ChallengeID, b.ChallengeID))
}

func comparePlacements(a, b Placement) int {
	return cmp.Or(strings.Compare(a.EntryID, b.EntryID), strings.Compare(a.ChallengeID, b.ChallengeID))
}

// ScheduledChallengeIDs are the ids of the challenges that get timed appointments:
// top-level and judged on the schedule.
func ScheduledChallengeIDs(challenges []dbq.JudgingChallenge) map[string]bool {
	scheduled := map[string]bool{}
	for _, c := range challenges {
		if c.Mode == judging.ModeScheduled {
			if root := judging.RootOf(challenges, c.ID); root != nil && root.ID == c.ID {
				scheduled[c.ID] = true
			}
		}
	}
	return scheduled
}

// SelectPlan is the rooms and tasks for the solver, sorted by id so its output is
// stable.
func SelectPlan(challenges []dbq.JudgingChallenge, rooms []dbq.JudgingRoom, memberships []Membership) Plan {
	scheduled := ScheduledChallengeIDs(challenges)
	sponsor := map[string]bool{}
	for _, c := range challenges {
		if judging.IsSponsorChallenge(c) {
			sponsor[c.ID] = true
		}
	}

	var plan Plan
	for _, room := range rooms {
		if room.ArchivedAt == nil && room.BuildingID != nil && *room.BuildingID != "" && scheduled[room.ChallengeID] {
			plan.Rooms = append(plan.Rooms, PlanRoom{ID: room.ID, ChallengeID: room.ChallengeID, BuildingID: *room.BuildingID})
		}
	}
	slices.SortStableFunc(plan.Rooms, compareRooms)

	seen := map[string]bool{}
	for _, row := range memberships {
		key := TaskKey(row.EntryID, row.ChallengeID)
		if !scheduled[row.ChallengeID] || seen[key] {
			continue
		}
		seen[key] = true
		plan.Tasks = append(plan.Tasks, PlanTask{EntryID: row.EntryID, ChallengeID: row.ChallengeID, Sponsor: sponsor[row.ChallengeID]})
	}
	slices.SortStableFunc(plan.Tasks, compareTasks)
	return plan
}

func compareRooms(a, b PlanRoom) int { return strings.Compare(a.ID, b.ID) }

// Inputs puts the plan on the timing's grid.
func (p Plan) Inputs(timing Timing) PlanInputs {
	grid := timing.Grid()
	return PlanInputs{Rooms: p.Rooms, Tasks: p.Tasks, Slots: grid.Slots, SameGap: grid.SameGap, CrossGap: grid.CrossGap}
}

// Fingerprint is everything a solve depends on. Two previews with the same
// fingerprint have the same answer, because the solver is deterministic. It
// hashes the JSON the TypeScript wrote, so a fingerprint saved by either side
// matches.
func (p Plan) Fingerprint(timing Timing) string {
	rooms := slices.SortedStableFunc(slices.Values(p.Rooms), compareRooms)
	tasks := slices.SortedStableFunc(slices.Values(p.Tasks), compareTasks)

	var b strings.Builder
	b.WriteString(`{"timing":[`)
	for i, instant := range []time.Time{timing.WindowStart, timing.WindowEnd} {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(quote(instant.UTC().Format("2006-01-02T15:04:05.000Z")))
	}
	for _, minutes := range []int32{timing.SetupMinutes, timing.JudgingMinutes, timing.TeardownMinutes, timing.SameBuildingBreakMinutes, timing.CrossBuildingBreakMinutes} {
		b.WriteByte(',')
		b.WriteString(strconv.Itoa(int(minutes)))
	}
	b.WriteString(`],"rooms":[`)
	for i, r := range rooms {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString("[" + quote(r.ID) + "," + quote(r.ChallengeID) + "," + quote(r.BuildingID) + "]")
	}
	b.WriteString(`],"tasks":[`)
	for i, t := range tasks {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString("[" + quote(t.EntryID) + "," + quote(t.ChallengeID) + "," + strconv.FormatBool(t.Sponsor) + "]")
	}
	b.WriteString(`]}`)
	return sha256Hex(b.String())
}

// CandidateKey binds a save to the exact schedule the organiser reviewed: the
// inputs it came from, whether breaks were shortened, and every placement.
func CandidateKey(fingerprint string, relaxed bool, placements []Placement) string {
	rows := slices.SortedStableFunc(slices.Values(placements), comparePlacements)

	var b strings.Builder
	b.WriteString(`{"fingerprint":` + quote(fingerprint) + `,"relaxed":` + strconv.FormatBool(relaxed) + `,"rows":[`)
	for i, p := range rows {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString("[" + quote(p.EntryID) + "," + quote(p.ChallengeID) + "," + quote(p.RoomID) + "," + strconv.Itoa(p.Slot) + "]")
	}
	b.WriteString(`]}`)
	return sha256Hex(b.String())
}

func sha256Hex(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// quote is a string as JSON.stringify writes it. encoding/json differs: it escapes
// <, > and & and U+2028 and U+2029, which JSON.stringify leaves alone.
func quote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"':
			b.WriteString(`\"`)
		case r == '\\':
			b.WriteString(`\\`)
		case r == '\b':
			b.WriteString(`\b`)
		case r == '\f':
			b.WriteString(`\f`)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case r < 0x20:
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}
