package schedule

import (
	"cmp"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/DataScience-GT/query/apps/api/internal/jstext"
	"github.com/DataScience-GT/query/apps/api/internal/judging"
)

// The second scheduling stage. Once every presentation has a time and a room, each
// one gets exactly one judge, so every project has a time, a place and a grader. A
// presentation is a project in one root challenge, and that challenge is graded
// once, by one judge.
//
// Table judges (members) handle general judging; a sponsor's judges are other
// people, tied to the sponsor's room, who grade only that sponsor's challenge. A
// judge is in one place per slot, needs the schedule's breaks to walk to another
// room, and takes a rest after a long run of presentations. Judge bias is
// calibrated on the assumption that every judge sees a random sample of projects,
// so after everything is graded the aim is an even load, then each judge spread
// over as many rooms and as much of the day as possible.
//
// Pure and deterministic, written apart from the CP-SAT script on purpose: the
// script's answer is re-checked here (ValidateJudgeAssignment), and a server
// without OR-Tools builds its assignment here (AssignJudges). The search keeps the
// TypeScript's order of play, map iteration order included, so both give the same
// assignment.

// MaxConsecutive is the most slots in a row a judge grades before at least one free
// slot.
const MaxConsecutive = 4

// dayParts is how many equal parts the day is cut into when asking whether a
// judge's presentations are spread across it. cpsat.py cuts it the same way.
const dayParts = 4

// JudgeInput is one judge the assigner may use.
type JudgeInput struct {
	ID string
	// Kind is judging.KindMember or judging.KindGuest.
	Kind string
	// ChallengeIDs are the root challenges this judge may grade.
	ChallengeIDs []string
	// RoomID is the one room a guest grades in; nil for a member, who moves about.
	RoomID *string
	// MaxConsecutive is the most slots in a row; 0 means MaxConsecutive.
	MaxConsecutive int
	// TeamEntryIDs are the projects this judge is on the team of, which the judge
	// desk refuses to let them grade (grade.LoadEntryInChallenge).
	TeamEntryIDs []string
}

// JudgeAssignment is the judge of one presentation.
type JudgeAssignment struct{ EntryID, ChallengeID, JudgeID string }

// JudgeMetrics are lower better, except DayPartsCovered, which counts what the
// judges cover.
type JudgeMetrics struct {
	// Unassigned is presentations with no judge.
	Unassigned int
	// MemberOnSponsor is sponsor presentations graded by a table judge rather than
	// a sponsor's.
	MemberOnSponsor int
	// MaxLoad is the presentations of the busiest judge.
	MaxLoad int
	// LoadSpread is how far apart the judges of one pool are, summed over the pools.
	LoadSpread int
	// Repeats is how often a judge grades in a room they have already graded in.
	Repeats int
	// AvgDistinctRooms is the rooms a judge grades in, averaged over the judges who
	// grade at all.
	AvgDistinctRooms float64
	// DayPartsCovered is the parts of the day a judge grades in, summed over the
	// judges. Higher is better.
	DayPartsCovered int
	// Loads is the presentations per judge, for every judge given.
	Loads map[string]int
}

func (j JudgeInput) runLimit() int {
	if j.MaxConsecutive == 0 {
		return MaxConsecutive
	}
	return j.MaxConsecutive
}

// poolKey: judges with the same challenges and room share a pool. They are
// interchangeable, so only within a pool can the load be evened out.
func (j JudgeInput) poolKey() string {
	room := ""
	if j.RoomID != nil {
		room = *j.RoomID
	}
	return strings.Join(slices.Sorted(slices.Values(j.ChallengeIDs)), ",") + "|" + room
}

// MayGrade says whether the judge may grade a presentation of entryID for
// challengeID held in roomID.
func (j JudgeInput) MayGrade(entryID, challengeID, roomID string) bool {
	if !slices.Contains(j.ChallengeIDs, challengeID) || slices.Contains(j.TeamEntryIDs, entryID) {
		return false
	}
	// A guest grades only in their own room, and with no room grades nowhere.
	if j.RoomID != nil {
		return *j.RoomID == roomID
	}
	return j.Kind != judging.KindGuest
}

// byHash orders ids by a hash that is the same on every run, so ties break the
// same way each time.
func byHash(a, b string) int {
	return cmp.Or(cmp.Compare(hashOf(a), hashOf(b)), strings.Compare(a, b))
}

type judgeItem struct {
	index                                         int
	key, entryID, challengeID, roomID, buildingID string
	slot, part                                    int
	sponsor                                       bool
}

type preparedJudge struct {
	input JudgeInput
	max   int
	pool  int
}

type judgeContext struct {
	items                     []judgeItem
	judges                    []preparedJudge
	sameGap, crossGap, maxGap int
	itemIndex                 map[string]int
	judgeIndex                map[string]int
	// eligible is the judges who may grade each item, in judge order.
	eligible [][]int
	pools    [][]int
}

func contextOf(in PlanInputs, placements []Placement, judges []JudgeInput) *judgeContext {
	buildings := make(map[string]string, len(in.Rooms))
	for _, r := range in.Rooms {
		buildings[r.ID] = r.BuildingID
	}
	sponsor := make(map[string]bool, len(in.Tasks))
	for _, t := range in.Tasks {
		sponsor[t.key()] = t.Sponsor
	}

	var items []judgeItem
	seen := map[string]bool{}
	for _, p := range placements {
		key := p.key()
		building, known := buildings[p.RoomID]
		if seen[key] || !known {
			continue
		}
		seen[key] = true
		part := min(dayParts-1, max(0, p.Slot*dayParts/max(1, in.Slots)))
		items = append(items, judgeItem{
			key: key, entryID: p.EntryID, challengeID: p.ChallengeID, roomID: p.RoomID,
			buildingID: building, slot: p.Slot, part: part, sponsor: sponsor[key],
		})
	}
	slices.SortFunc(items, func(a, b judgeItem) int { return strings.Compare(a.key, b.key) })
	itemIndex := make(map[string]int, len(items))
	for i := range items {
		items[i].index = i
		itemIndex[items[i].key] = i
	}

	// A judge listed twice counts once, as the last one given. Judges are numbered in
	// id order, the same for any input order.
	var unique []JudgeInput
	at := map[string]int{}
	for _, j := range judges {
		if i, ok := at[j.ID]; ok {
			unique[i] = j
			continue
		}
		at[j.ID] = len(unique)
		unique = append(unique, j)
	}
	slices.SortFunc(unique, func(a, b JudgeInput) int { return strings.Compare(a.ID, b.ID) })

	poolIDs := map[string]int{}
	prepared := make([]preparedJudge, len(unique))
	judgeIndex := make(map[string]int, len(unique))
	for j, input := range unique {
		key := input.poolKey()
		pool, ok := poolIDs[key]
		if !ok {
			pool = len(poolIDs)
			poolIDs[key] = pool
		}
		prepared[j] = preparedJudge{input: input, max: max(1, input.runLimit()), pool: pool}
		judgeIndex[input.ID] = j
	}
	pools := make([][]int, len(poolIDs))
	for j, judge := range prepared {
		pools[judge.pool] = append(pools[judge.pool], j)
	}

	eligible := make([][]int, len(items))
	for i, it := range items {
		for j, judge := range prepared {
			if judge.input.MayGrade(it.entryID, it.challengeID, it.roomID) {
				eligible[i] = append(eligible[i], j)
			}
		}
	}
	return &judgeContext{
		items: items, judges: prepared,
		sameGap: in.SameGap, crossGap: in.CrossGap, maxGap: max(in.SameGap, in.CrossGap),
		itemIndex: itemIndex, judgeIndex: judgeIndex, eligible: eligible, pools: pools,
	}
}

// clash says whether one judge cannot do both presentations: they are at the same
// time, or the walk between two rooms needs more free slots than lie between them.
// Staying in one room needs no walk.
func (c *judgeContext) clash(a, b *judgeItem) bool {
	apart := a.slot - b.slot
	if apart < 0 {
		apart = -apart
	}
	if apart == 0 {
		return true
	}
	if a.roomID == b.roomID {
		return false
	}
	gap := c.crossGap
	if a.buildingID == b.buildingID {
		gap = c.sameGap
	}
	return apart <= gap
}

// slotMap is a judge's presentations by slot. It lists them in the order they were
// first added, as a JavaScript Map does, because the search tries them in that order.
type slotMap struct {
	items map[int]int
	order []int
}

func (m *slotMap) get(slot int) (int, bool) {
	i, ok := m.items[slot]
	return i, ok
}

func (m *slotMap) set(slot, i int) {
	if _, ok := m.items[slot]; !ok {
		m.order = append(m.order, slot)
	}
	m.items[slot] = i
}

func (m *slotMap) delete(slot int) {
	if _, ok := m.items[slot]; !ok {
		return
	}
	delete(m.items, slot)
	m.order = slices.Delete(m.order, slices.Index(m.order, slot), slices.Index(m.order, slot)+1)
}

// values is a copy, so the caller may change the map while it goes through them.
func (m *slotMap) values() []int {
	out := make([]int, len(m.order))
	for k, slot := range m.order {
		out[k] = m.items[slot]
	}
	return out
}

// judgeVector is the score, compared left to right; lower is better.
type judgeVector [6]int

func compareVectors(a, b judgeVector) int { return slices.Compare(a[:], b[:]) }

// judgeState is where the search stands: who grades what, and the counts the score
// needs.
type judgeState struct {
	ctx    *judgeContext
	owner  []int
	slots  []*slotMap
	load   []int
	rooms  []map[string]int
	parts  [][dayParts]int
	counts struct{ unassigned, memberOnSponsor, repeats, covered int }
}

func newState(ctx *judgeContext) *judgeState {
	s := &judgeState{
		ctx:   ctx,
		owner: make([]int, len(ctx.items)),
		slots: make([]*slotMap, len(ctx.judges)),
		load:  make([]int, len(ctx.judges)),
		rooms: make([]map[string]int, len(ctx.judges)),
		parts: make([][dayParts]int, len(ctx.judges)),
	}
	for i := range s.owner {
		s.owner[i] = -1
	}
	for j := range ctx.judges {
		s.slots[j] = &slotMap{items: map[int]int{}}
		s.rooms[j] = map[string]int{}
	}
	s.counts.unassigned = len(ctx.items)
	return s
}

func (s *judgeState) add(i, j int) {
	it := &s.ctx.items[i]
	s.owner[i] = j
	s.slots[j].set(it.slot, i)
	s.load[j]++
	s.counts.unassigned--
	if it.sponsor && s.ctx.judges[j].input.Kind == judging.KindMember {
		s.counts.memberOnSponsor++
	}
	seen := s.rooms[j][it.roomID]
	if seen > 0 {
		s.counts.repeats++
	}
	s.rooms[j][it.roomID] = seen + 1
	if s.parts[j][it.part] == 0 {
		s.counts.covered++
	}
	s.parts[j][it.part]++
}

func (s *judgeState) remove(i int) {
	j := s.owner[i]
	it := &s.ctx.items[i]
	s.owner[i] = -1
	s.slots[j].delete(it.slot)
	s.load[j]--
	s.counts.unassigned++
	if it.sponsor && s.ctx.judges[j].input.Kind == judging.KindMember {
		s.counts.memberOnSponsor--
	}
	if left := s.rooms[j][it.roomID] - 1; left > 0 {
		s.counts.repeats--
		s.rooms[j][it.roomID] = left
	} else {
		delete(s.rooms[j], it.roomID)
	}
	s.parts[j][it.part]--
	if s.parts[j][it.part] == 0 {
		s.counts.covered--
	}
}

// fits says whether judge j could also take it: free in its slot, far enough from
// their other rooms, and not past their run limit. ignore is an item of theirs to
// leave out, as when it is about to be swapped away.
func (s *judgeState) fits(j int, it *judgeItem, ignore int) bool {
	mine := s.slots[j]
	taken := func(slot int) (int, bool) {
		other, ok := mine.get(slot)
		return other, ok && other != ignore
	}
	if _, ok := taken(it.slot); ok {
		return false
	}
	for d := 1; d <= s.ctx.maxGap; d++ {
		for _, slot := range [2]int{it.slot - d, it.slot + d} {
			if other, ok := taken(slot); ok && s.ctx.clash(&s.ctx.items[other], it) {
				return false
			}
		}
	}
	run := 1
	for slot := it.slot - 1; ; slot-- {
		if _, ok := taken(slot); !ok {
			break
		}
		run++
	}
	for slot := it.slot + 1; ; slot++ {
		if _, ok := taken(slot); !ok {
			break
		}
		run++
	}
	return run <= s.ctx.judges[j].max
}

// vector is the score: presentations with no judge, sponsor ones on a table judge,
// the busiest load, the spread, repeated rooms, and minus the parts of the day covered.
func (s *judgeState) vector() judgeVector {
	maxLoad := 0
	for _, load := range s.load {
		maxLoad = max(maxLoad, load)
	}
	return judgeVector{s.counts.unassigned, s.counts.memberOnSponsor, maxLoad, s.spread(), s.counts.repeats, -s.counts.covered}
}

func (s *judgeState) spread() int {
	total := 0
	for _, pool := range s.ctx.pools {
		if len(pool) < 2 {
			continue
		}
		low, high := math.MaxInt, 0
		for _, j := range pool {
			low, high = min(low, s.load[j]), max(high, s.load[j])
		}
		total += high - low
	}
	return total
}

func (s *judgeState) metrics() JudgeMetrics {
	v := s.vector()
	graders, distinct := 0, 0
	loads := make(map[string]int, len(s.ctx.judges))
	for j, judge := range s.ctx.judges {
		loads[judge.input.ID] = s.load[j]
		if s.load[j] == 0 {
			continue
		}
		graders++
		distinct += len(s.rooms[j])
	}
	avg := 0.0
	if graders > 0 {
		avg = float64(distinct) / float64(graders)
	}
	return JudgeMetrics{
		Unassigned: v[0], MemberOnSponsor: v[1], MaxLoad: v[2], LoadSpread: v[3], Repeats: v[4],
		AvgDistinctRooms: avg, DayPartsCovered: s.counts.covered, Loads: loads,
	}
}

// stateOf is a state holding assignment, skipping rows that name nothing known.
func stateOf(ctx *judgeContext, assignment []JudgeAssignment) *judgeState {
	s := newState(ctx)
	for _, row := range assignment {
		i, okItem := ctx.itemIndex[TaskKey(row.EntryID, row.ChallengeID)]
		j, okJudge := ctx.judgeIndex[row.JudgeID]
		if !okItem || !okJudge || s.owner[i] != -1 {
			continue
		}
		s.add(i, j)
	}
	return s
}

// JudgeValidation is the verdict of ValidateJudgeAssignment.
type JudgeValidation struct {
	Valid    bool
	Problems []string
}

// ValidateJudgeAssignment checks an assignment against the hard rules. A
// presentation with no judge is not an error here (see JudgeShortfalls); one with
// the wrong judge, or two, is.
func ValidateJudgeAssignment(in PlanInputs, placements []Placement, judges []JudgeInput, assignment []JudgeAssignment) JudgeValidation {
	var problems []string
	seenProblem := map[string]bool{}
	problem := func(format string, args ...any) {
		message := fmt.Sprintf(format, args...)
		if !seenProblem[message] {
			seenProblem[message] = true
			problems = append(problems, message)
		}
	}
	ctx := contextOf(in, placements, judges)
	given := map[string]bool{}
	mine := make([][]int, len(ctx.judges))

	for _, row := range assignment {
		key := TaskKey(row.EntryID, row.ChallengeID)
		i, okItem := ctx.itemIndex[key]
		j, okJudge := ctx.judgeIndex[row.JudgeID]
		if !okItem {
			problem("No such presentation: %s.", key)
			continue
		}
		if !okJudge {
			problem("No such judge: %s.", row.JudgeID)
			continue
		}
		if given[key] {
			problem("%s has more than one judge.", key)
		}
		given[key] = true
		judge := ctx.judges[j].input
		it := &ctx.items[i]
		if !slices.Contains(judge.ChallengeIDs, it.challengeID) {
			problem("Judge %s may not grade %s: wrong challenge.", judge.ID, key)
		} else if slices.Contains(judge.TeamEntryIDs, it.entryID) {
			problem("Judge %s may not grade %s: they are on the team.", judge.ID, key)
		} else if !judge.MayGrade(it.entryID, it.challengeID, it.roomID) {
			problem("Judge %s may not grade %s: wrong room.", judge.ID, key)
		}
		mine[j] = append(mine[j], i)
	}

	for j, judge := range ctx.judges {
		items := make([]*judgeItem, len(mine[j]))
		for k, i := range mine[j] {
			items[k] = &ctx.items[i]
		}
		slices.SortStableFunc(items, func(a, b *judgeItem) int { return a.slot - b.slot })
		for a := range items {
			for b := a + 1; b < len(items); b++ {
				if items[b].slot-items[a].slot > ctx.maxGap {
					break
				}
				if ctx.clash(items[a], items[b]) {
					if items[a].slot == items[b].slot {
						problem("Judge %s is booked twice in slot %d.", judge.input.ID, items[a].slot+1)
					} else {
						problem("Judge %s has too little time between %s and %s.", judge.input.ID, items[a].key, items[b].key)
					}
				}
			}
		}
		run, previous := 0, -2
		for _, it := range items {
			if it.slot == previous {
				continue
			}
			if it.slot == previous+1 {
				run++
			} else {
				run = 1
			}
			previous = it.slot
			if run == judge.max+1 {
				problem("Judge %s grades more than %d slots in a row.", judge.input.ID, judge.max)
			}
		}
	}
	return JudgeValidation{Valid: len(problems) == 0, Problems: problems}
}

// ScoreJudgeAssignment is how even and how mixed an assignment is, and how many
// presentations it leaves out.
func ScoreJudgeAssignment(in PlanInputs, placements []Placement, judges []JudgeInput, assignment []JudgeAssignment) JudgeMetrics {
	return stateOf(contextOf(in, placements, judges), assignment).metrics()
}

// memberSeats is how many member judges can sit at once. A member grades at most
// max slots in every max + 1.
func memberSeats(judges []JudgeInput) int {
	sum := 0.0
	for _, j := range judges {
		if j.Kind == judging.KindMember {
			limit := float64(j.runLimit())
			sum += limit / (limit + 1)
		}
	}
	return int(math.Floor(sum))
}

func guestRoomIDs(judges []JudgeInput) map[string]bool {
	rooms := map[string]bool{}
	for _, j := range judges {
		if j.RoomID != nil {
			rooms[*j.RoomID] = true
		}
	}
	return rooms
}

// RoomsJudgesCanStaff is the rooms to schedule in when there are fewer table judges
// than rooms to staff. A member judge grades at most max slots in every max + 1, so
// only so many of them can sit at once all day; a room with a guest staffs itself.
// Filling every table at once would leave presentations with no judge, so general
// rooms past what the members can staff are left out, the last first, keeping enough
// for every general presentation. With no member judges yet, every room stays.
// keepFirst orders the rooms to keep, such as by name so Table 1 stays and the last
// tables go; nil orders them by id. extraDrop leaves that many more rooms out, for
// when staffing every seat still leaves presentations with no judge.
func RoomsJudgesCanStaff(in PlanInputs, judges []JudgeInput, keepFirst func(a, b PlanRoom) int, extraDrop int) []PlanRoom {
	if !slices.ContainsFunc(judges, func(j JudgeInput) bool { return j.Kind == judging.KindMember }) {
		return in.Rooms
	}
	if keepFirst == nil {
		keepFirst = compareRooms
	}
	seats := memberSeats(judges)
	guestRooms := guestRoomIDs(judges)
	var unstaffed []PlanRoom
	for _, room := range in.Rooms {
		if !guestRooms[room.ID] {
			unstaffed = append(unstaffed, room)
		}
	}
	excess := len(unstaffed) - seats + extraDrop
	if excess <= 0 {
		return in.Rooms
	}

	general := map[string]bool{}
	presentations := map[string]int{}
	for _, task := range in.Tasks {
		if !task.Sponsor {
			general[task.ChallengeID] = true
		}
		presentations[task.ChallengeID]++
	}
	dropped := map[string]bool{}
	for _, challengeID := range slices.Sorted(maps.Keys(general)) {
		var rooms []PlanRoom
		for _, room := range unstaffed {
			if room.ChallengeID == challengeID {
				rooms = append(rooms, room)
			}
		}
		slices.SortStableFunc(rooms, keepFirst)
		// No slots means no tables are needed to finish in them, and none may go.
		if in.Slots <= 0 {
			continue
		}
		needed := (presentations[challengeID] + in.Slots - 1) / in.Slots
		for i := len(rooms) - 1; i >= needed && excess > 0; i-- {
			dropped[rooms[i].ID] = true
			excess--
		}
	}
	var kept []PlanRoom
	for _, room := range in.Rooms {
		if !dropped[room.ID] {
			kept = append(kept, room)
		}
	}
	return kept
}

// JudgeShortfall is a slot where some presentations of one challenge have no judge.
type JudgeShortfall struct {
	Slot        int
	ChallengeID string
	// Presentations is how many of them there are, and JudgesFree how many of them
	// judges could cover at that time.
	Presentations, JudgesFree int
}

// DescribeShortfall is the shortfall as a sentence; challenge is the challenge's
// label.
func DescribeShortfall(s JudgeShortfall, challenge string) string {
	return fmt.Sprintf("Slot %d: %s in %s, only %s free", s.Slot+1, jstext.Plural(s.Presentations, "presentation", "presentations"), challenge, jstext.Plural(s.JudgesFree, "judge", "judges"))
}

// JudgeShortfalls is each slot and challenge with a presentation that has no judge,
// earliest first. A judge counts as free for a challenge when they may grade it
// there, are not grading another challenge in that slot, and could walk there.
func JudgeShortfalls(in PlanInputs, placements []Placement, judges []JudgeInput, assignment []JudgeAssignment) []JudgeShortfall {
	ctx := contextOf(in, placements, judges)
	state := stateOf(ctx, assignment)

	type group struct {
		slot        int
		challengeID string
	}
	groups := map[group][]int{}
	var order []group
	for _, it := range ctx.items {
		g := group{it.slot, it.challengeID}
		if _, ok := groups[g]; !ok {
			order = append(order, g)
		}
		groups[g] = append(groups[g], it.index)
	}

	var found []JudgeShortfall
	for _, g := range order {
		members := groups[g]
		if !slices.ContainsFunc(members, func(i int) bool { return state.owner[i] == -1 }) {
			continue
		}
		first := &ctx.items[members[0]]
		// Presentations of this group each need a different free judge: match them.
		options := make([][]int, len(members))
		for m, i := range members {
			for _, j := range ctx.eligible[i] {
				held, isHeld := state.slots[j].get(first.slot)
				own := -1
				if isHeld && slices.Contains(members, held) {
					own = held
				}
				if (!isHeld || own != -1) && state.fits(j, &ctx.items[i], own) {
					options[m] = append(options[m], j)
				}
			}
		}
		taker := map[int]int{}
		var place func(m int, tried map[int]bool) bool
		place = func(m int, tried map[int]bool) bool {
			for _, j := range options[m] {
				if tried[j] {
					continue
				}
				tried[j] = true
				holder, held := taker[j]
				if !held || place(holder, tried) {
					taker[j] = m
					return true
				}
			}
			return false
		}
		covered := 0
		for m := range members {
			if place(m, map[int]bool{}) {
				covered++
			}
		}
		found = append(found, JudgeShortfall{Slot: first.slot, ChallengeID: first.challengeID, Presentations: len(members), JudgesFree: covered})
	}
	slices.SortStableFunc(found, func(a, b JudgeShortfall) int {
		return cmp.Or(a.Slot-b.Slot, strings.Compare(a.ChallengeID, b.ChallengeID))
	})
	return found
}

// JudgeAssignmentResult is every presentation that has a judge, the kept ones
// included, and how good that is.
type JudgeAssignmentResult struct {
	Assignment []JudgeAssignment
	Metrics    JudgeMetrics
}

const (
	// maxEvaluations is the moves and swaps tried, and maxDisplacements the blocking
	// items moved out of the way, before the search stops, however large the event.
	maxEvaluations   = 50_000
	maxDisplacements = 100_000
	maxPasses        = 12
)

// AssignJudges assigns a judge to every presentation it can: a greedy pass, each
// presentation to the judge that leaves the score best, from three orders of going
// through them, then a bounded local search on the best of the three that moves,
// swaps and displaces. The same inputs give the same answer, whatever order they
// come in: ties break on a hash of the ids. keep is assignments that stay as they
// are, and count towards loads and breaks.
func AssignJudges(in PlanInputs, placements []Placement, judges []JudgeInput, keep []JudgeAssignment) JudgeAssignmentResult {
	ctx := contextOf(in, placements, judges)
	start := stateOf(ctx, keep)
	locked := make([]bool, len(ctx.items))
	var free []*judgeItem
	for i := range ctx.items {
		if start.owner[i] != -1 {
			locked[i] = true
		} else {
			free = append(free, &ctx.items[i])
		}
	}

	// Judges to try for an item, in a fixed order that does not favour the first by id.
	orders := make([][]int, len(ctx.items))
	rank := make([]uint32, len(ctx.judges))
	for j, judge := range ctx.judges {
		rank[j] = hashOf(judge.input.ID)
	}
	for i, eligible := range ctx.eligible {
		orders[i] = slices.SortedFunc(slices.Values(eligible), func(a, b int) int {
			return cmp.Or(cmp.Compare(rank[a], rank[b]), a-b)
		})
	}

	// bestJudge is the judge for it that leaves the score best, or -1. With stay, one
	// who was in this room the slot before comes first: staying costs a judge no
	// break, where moving on spends one.
	bestJudge := func(s *judgeState, it *judgeItem, skip int, stay bool) int {
		best, bestMoves := -1, 0
		var bestVector judgeVector
		for _, j := range orders[it.index] {
			if j == skip || !s.fits(j, it, -1) {
				continue
			}
			moves := 0
			if stay {
				before, ok := s.slots[j].get(it.slot - 1)
				if !ok || ctx.items[before].roomID != it.roomID {
					moves = 1
				}
			}
			s.add(it.index, j)
			v := s.vector()
			s.remove(it.index)
			if best == -1 || cmp.Or(moves-bestMoves, compareVectors(v, bestVector)) < 0 {
				best, bestMoves, bestVector = j, moves, v
			}
		}
		return best
	}

	// Three starting points, the best of them is improved below: most constrained
	// first, which is what a short supply of judges needs; and through the day in
	// order, with or without judges staying where they are, which is what a long run
	// of crowded slots needs.
	construct := func(less func(a, b *judgeItem) int, stay bool) *judgeState {
		s := stateOf(ctx, keep)
		for _, it := range slices.SortedStableFunc(slices.Values(free), less) {
			if j := bestJudge(s, it, -1, stay); j != -1 {
				s.add(it.index, j)
			}
		}
		return s
	}
	inOrder := func(a, b *judgeItem) int { return cmp.Or(a.slot-b.slot, byHash(a.key, b.key)) }
	tightFirst := func(a, b *judgeItem) int {
		return cmp.Or(len(ctx.eligible[a.index])-len(ctx.eligible[b.index]), inOrder(a, b))
	}
	state := construct(tightFirst, false)
	for _, next := range []*judgeState{construct(inOrder, true), construct(inOrder, false)} {
		if compareVectors(next.vector(), state.vector()) < 0 {
			state = next
		}
	}

	evaluations, displacements := 0, 0

	// tryMove moves i to judge to if that scores better than current, and says so.
	tryMove := func(i, to int, current judgeVector) bool {
		from := state.owner[i]
		evaluations++
		state.remove(i)
		state.add(i, to)
		if compareVectors(state.vector(), current) < 0 {
			return true
		}
		state.remove(i)
		state.add(i, from)
		return false
	}

	// trySwap swaps the judges of i and q if that scores better than current, and
	// says so.
	trySwap := func(i, q int, current judgeVector) bool {
		a, b := state.owner[i], state.owner[q]
		evaluations++
		state.remove(i)
		state.remove(q)
		if state.fits(b, &ctx.items[i], -1) && state.fits(a, &ctx.items[q], -1) {
			state.add(i, b)
			state.add(q, a)
			if compareVectors(state.vector(), current) < 0 {
				return true
			}
			state.remove(i)
			state.remove(q)
		}
		state.add(i, a)
		state.add(q, b)
		return false
	}

	// displace gives it a judge, moving blocking items of that judge to other judges,
	// depth moves deep. It changes nothing if it cannot.
	var displace func(it *judgeItem, depth int) bool
	displace = func(it *judgeItem, depth int) bool {
		if direct := bestJudge(state, it, -1, false); direct != -1 {
			state.add(it.index, direct)
			return true
		}
		if depth == 0 {
			return false
		}
		for _, j := range orders[it.index] {
			reach := max(ctx.maxGap, ctx.judges[j].max)
			for _, q := range state.slots[j].values() {
				apart := ctx.items[q].slot - it.slot
				if locked[q] || max(apart, -apart) > reach {
					continue
				}
				if displacements >= maxDisplacements {
					return false
				}
				displacements++
				state.remove(q)
				if state.fits(j, it, -1) {
					state.add(it.index, j)
					if displace(&ctx.items[q], depth-1) {
						return true
					}
					state.remove(it.index)
				}
				state.add(q, j)
			}
		}
		return false
	}

	for pass := 0; pass < maxPasses && evaluations < maxEvaluations; pass++ {
		improved := false

		// A presentation with no judge: clear its way by sending an item that blocks a
		// judge to somebody else, who may in turn send one on.
		for _, it := range free {
			if state.owner[it.index] != -1 {
				continue
			}
			if displacements >= maxDisplacements {
				break
			}
			if displace(it, 4) {
				improved = true
			}
		}

		// A presentation that scores better with another judge, alone or swapped with
		// one of theirs.
		for _, it := range free {
			from := state.owner[it.index]
			if from == -1 {
				continue
			}
			current := state.vector()
			for _, to := range orders[it.index] {
				if evaluations >= maxEvaluations {
					break
				}
				if to == from {
					continue
				}
				if _, taken := state.slots[to].get(it.slot); !taken && state.fits(to, it, -1) && tryMove(it.index, to, current) {
					improved = true
					break
				}
				swapped := false
				for _, q := range state.slots[to].values() {
					if evaluations >= maxEvaluations {
						break
					}
					if locked[q] || !slices.Contains(ctx.eligible[q], from) {
						continue
					}
					if trySwap(it.index, q, current) {
						improved, swapped = true, true
						break
					}
				}
				if swapped {
					break
				}
			}
		}
		if !improved {
			break
		}
	}

	var assignment []JudgeAssignment
	for _, it := range ctx.items {
		if j := state.owner[it.index]; j != -1 {
			assignment = append(assignment, JudgeAssignment{EntryID: it.entryID, ChallengeID: it.challengeID, JudgeID: ctx.judges[j].input.ID})
		}
	}
	return JudgeAssignmentResult{Assignment: assignment, Metrics: state.metrics()}
}
