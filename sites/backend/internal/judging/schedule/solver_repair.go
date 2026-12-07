package schedule

import (
	"cmp"
	"math"
	"slices"
)

// caps are the finishes a repair must beat: no presentation may end past them.
type caps struct{ sponsor, all int }

// repairer is the exact search. Its buffers are sized once for the model and reused
// by every call, because a solve makes thousands of them.
type repairer struct {
	m *model
	b *board
	// values holds the (room, slot) pairs enumerate found; keys their sort keys.
	values, keys []int
	// sizes is how many values each freed task has, kept current as the search places
	// and lifts, so picking the next task is a scan rather than a recount. Placing t
	// at (r, s) changes only its project-mates' values (recounted) and, when it took
	// the last free room of its class at s, costs each other task of its challenge
	// that value.
	sizes, savedSizes []int
	waiting           []bool

	freed     []int
	goal      int
	within    caps
	partial   bool
	nodes     *int
	budgetEnd int
	left      int
	depth     int
}

func newRepairer(m *model, b *board) *repairer {
	return &repairer{
		m: m, b: b,
		values:     make([]int, m.R*m.S*2),
		keys:       make([]int, m.R*m.S),
		sizes:      make([]int, maxFreed),
		savedSizes: make([]int, maxFreed*(maxFreed+1)),
		waiting:    make([]bool, maxFreed),
	}
}

func (p *repairer) capOf(t int) int {
	if p.m.taskSponsor[t] {
		return min(p.within.sponsor, p.within.all)
	}
	return p.within.all
}

// enumerate finds every value for t inside the caps, one room per symmetry class and
// slot, and returns how many.
func (p *repairer) enumerate(t int) int {
	m, b := p.m, p.b
	limit := p.capOf(t)
	count := 0
	for _, rooms := range m.classesOf[m.taskChallenge[t]] {
		bld := m.roomBuilding[rooms[0]]
		for s := range limit {
			for _, r := range rooms {
				if b.grid[r*m.S+s] != -1 {
					continue
				}
				// Rooms in a class differ only by occupancy: the first free one stands
				// for all of them, so either it fits or none does.
				if b.spaced(t, bld, s) {
					p.values[count*2] = r
					p.values[count*2+1] = s
					count++
				}
				break
			}
		}
	}
	return count
}

func (p *repairer) update(t, r, s int) {
	m, b := p.m, p.b
	e := m.taskEntry[t]
	c := m.taskChallenge[t]
	bld := m.roomBuilding[r]
	full := true
	for _, q := range m.classOfRoom[r] {
		if b.grid[q*m.S+s] == -1 {
			full = false
			break
		}
	}
	for i, u := range p.freed {
		if !p.waiting[i] {
			continue
		}
		if m.taskEntry[u] == e {
			p.sizes[i] = p.enumerate(u)
		} else if full && m.taskChallenge[u] == c && s < p.capOf(u) && b.spaced(u, bld, s) {
			p.sizes[i]--
		}
	}
}

func (p *repairer) keyOf(t, r, s int) int {
	m, b := p.m, p.b
	hops := buildingHops(m, b, t, r)
	switch p.goal {
	case goalChanges:
		return hops*m.S + s
	case goalBreaks:
		// Furthest from its project-mates, then earliest.
		return -nearestMate(m, b, t, s)*m.S + s + hops*m.S*m.S
	default:
		return s*4 + hops
	}
}

// repair places every task in freed, each inside the caps, by depth-first search:
// always the task with the fewest values left (and stop at once if one has none),
// trying its best few values in goal order. It gives up after the node budget.
// With partial, a task with no value is skipped rather than failing the search,
// for completing an unfinished schedule.
func (p *repairer) repair(freed []int, goal int, within caps, partial bool, nodes *int) bool {
	p.freed, p.goal, p.within, p.partial, p.nodes = freed, goal, within, partial, nodes
	p.budgetEnd = *nodes + nodesPerTask*len(freed) + 8
	n := len(freed)
	for i, t := range freed {
		p.waiting[i] = true
		p.sizes[i] = p.enumerate(t)
	}
	p.left = n
	p.depth = 0
	return p.search()
}

func (p *repairer) search() bool {
	if p.left == 0 {
		return true
	}
	if *p.nodes > p.budgetEnd {
		return false
	}
	n := len(p.freed)

	// Fail-first: fewest values, counted up to 64 so that big domains tie and go in
	// the order they were freed.
	pick, pickCount := -1, math.MaxInt
	for i := range n {
		if !p.waiting[i] {
			continue
		}
		if count := min(p.sizes[i], 64); count < pickCount {
			pickCount = count
			pick = i
			if count == 0 {
				break
			}
		}
	}
	t := p.freed[pick]
	p.waiting[pick] = false
	p.left--

	if pickCount == 0 {
		if p.partial && p.search() {
			return true
		}
		p.waiting[pick] = true
		p.left++
		return false
	}

	count := p.enumerate(t)
	for i := range count {
		p.keys[i] = p.keyOf(t, p.values[i*2], p.values[i*2+1])
	}
	// Best few by key, kept in order (count is at most a few hundred). The array has
	// room for one past branch, which is where a value pushed off the end lands.
	var chosen [branch + 1]int
	kept := 0
	for i := range count {
		at := kept
		for at > 0 && p.keys[chosen[at-1]] > p.keys[i] {
			at--
		}
		if at < branch {
			copy(chosen[at+1:kept+1], chosen[at:kept])
			chosen[at] = i
			kept = min(kept+1, branch)
		}
	}
	var tries [branch][2]int
	for i := range kept {
		tries[i] = [2]int{p.values[chosen[i]*2], p.values[chosen[i]*2+1]}
	}

	at := p.depth * n
	copy(p.savedSizes[at:at+n], p.sizes[:n])
	p.depth++
	for _, try := range tries[:kept] {
		r, s := try[0], try[1]
		*p.nodes++
		p.b.place(t, r, s)
		p.update(t, r, s)
		if p.search() {
			return true
		}
		p.b.lift(t)
		copy(p.sizes[:n], p.savedSizes[at:at+n])
		if *p.nodes > p.budgetEnd {
			break
		}
	}
	p.depth--
	p.waiting[pick] = true
	p.left++
	return false
}

// neighbourhood picks what to free so that goal has room to improve.
func neighbourhood(m *model, b *board, goal int, score *scoreVec, random func() float64) []int {
	var freed []int
	// Breaks only need small shuffles; a smaller neighbourhood repairs faster.
	most := maxFreed
	if goal == goalBreaks {
		most = maxFreed / 2
	}
	add := func(t int) {
		if t >= 0 && len(freed) < most && !slices.Contains(freed, t) {
			freed = append(freed, t)
		}
	}
	withMates := func(t int) {
		add(t)
		for _, u := range m.entryTasks[m.taskEntry[t]] {
			add(u)
		}
	}
	slotTasks := func(s int, sponsorOnly bool) {
		if s >= m.S {
			return
		}
		for r := range m.R {
			if t := b.grid[r*m.S+s]; t >= 0 && (!sponsorOnly || m.taskSponsor[t]) {
				withMates(t)
			}
		}
	}
	window := func(width, below int) {
		end := max(1, below)
		from := int(random() * float64(max(1, end-width+1)))
		for s := from; s < min(end, from+width); s++ {
			slotTasks(s, false)
		}
	}

	switch goal {
	case goalUnplaced:
		for t := range m.T {
			if b.roomOf[t] < 0 {
				withMates(t)
			}
		}
		window(3, m.S)
	case goalSponsorFinish:
		slotTasks(score[goalSponsorFinish]-1, true)
		window(2+int(random()*3), score[goalSponsorFinish]-1)
	case goalFinish:
		slotTasks(score[goalFinish]-1, false)
		window(2+int(random()*3), score[goalFinish]-1)
	case goalSponsorIdle:
		// A sponsor room with a hole: everything in its busy span.
		var holed []int
		for r := range m.R {
			first, last, held := -1, -1, 0
			for s := range m.S {
				t := b.grid[r*m.S+s]
				if t < 0 || !m.taskSponsor[t] {
					continue
				}
				if first < 0 {
					first = s
				}
				last = s
				held++
			}
			if held > 0 && last-first+1 > held {
				holed = append(holed, r)
			}
		}
		if len(holed) == 0 {
			break
		}
		r := holed[int(random()*float64(len(holed)))]
		for s := range m.S {
			if t := b.grid[r*m.S+s]; t >= 0 && m.taskSponsor[t] {
				withMates(t)
			}
		}
	case goalChanges, goalBreaks:
		var candidates []int
		for e := range m.E {
			tasks := m.entryTasks[e]
			if len(tasks) < 2 {
				continue
			}
			if goal == goalBreaks {
				candidates = append(candidates, e)
				continue
			}
			building := m.roomBuilding[b.roomOf[tasks[0]]]
			if slices.ContainsFunc(tasks, func(t int) bool { return m.roomBuilding[b.roomOf[t]] != building }) {
				candidates = append(candidates, e)
			}
		}
		if goal == goalBreaks {
			// The projects with the least breathing room have the most to gain: draw
			// from the tightest fifth.
			spread := func(e int) int {
				first, last := m.S, -1
				for _, t := range m.entryTasks[e] {
					first = min(first, b.slotOf[t])
					last = max(last, b.slotOf[t])
				}
				return last - first - len(m.entryTasks[e])
			}
			type tight struct{ spread, entry int }
			ranked := make([]tight, len(candidates))
			for i, e := range candidates {
				ranked[i] = tight{spread(e), e}
			}
			slices.SortFunc(ranked, func(x, y tight) int { return cmp.Or(x.spread-y.spread, x.entry-y.entry) })
			candidates = candidates[:0]
			pool := max(4, (len(ranked)+4)/5)
			for _, r := range ranked[:min(pool, len(ranked))] {
				candidates = append(candidates, r.entry)
			}
		}
		for k := 0; k < 4 && len(candidates) > 0; k++ {
			e := candidates[int(random()*float64(len(candidates)))]
			for _, t := range m.entryTasks[e] {
				withMates(t)
			}
		}
		window(2+int(random()*2), score[goalFinish])
	}
	return freed
}
