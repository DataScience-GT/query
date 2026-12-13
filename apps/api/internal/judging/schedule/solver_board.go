package schedule

import (
	"cmp"
	"math"
	"slices"
)

// board is the working schedule: who is where, both ways round.
type board struct {
	m      *model
	roomOf []int
	slotOf []int
	// grid is room * slots + slot, to the task there or -1.
	grid  []int
	order []int
}

func newBoard(m *model) *board {
	b := &board{m: m, roomOf: make([]int, m.T), slotOf: make([]int, m.T), grid: make([]int, m.R*m.S)}
	for t := range b.roomOf {
		b.roomOf[t], b.slotOf[t] = -1, -1
	}
	for i := range b.grid {
		b.grid[i] = -1
	}
	return b
}

func (b *board) copyFrom(other *board) {
	copy(b.roomOf, other.roomOf)
	copy(b.slotOf, other.slotOf)
	copy(b.grid, other.grid)
}

func (b *board) place(t, r, s int) {
	b.roomOf[t] = r
	b.slotOf[t] = s
	b.grid[r*b.m.S+s] = t
}

func (b *board) lift(t int) {
	r := b.roomOf[t]
	if r < 0 {
		return
	}
	b.grid[r*b.m.S+b.slotOf[t]] = -1
	b.roomOf[t] = -1
	b.slotOf[t] = -1
}

// fits is whether t may present in room r at slot s, given everyone placed.
func (b *board) fits(t, r, s int) bool {
	if b.grid[r*b.m.S+s] != -1 {
		return false
	}
	return b.spaced(t, b.m.roomBuilding[r], s)
}

// spaced is whether t's placed project-mates leave it the breaks it needs at slot s
// in building bld. The same for every room there, free or not.
func (b *board) spaced(t, bld, s int) bool {
	m := b.m
	for _, u := range m.entryTasks[m.taskEntry[t]] {
		if u == t {
			continue
		}
		ru := b.roomOf[u]
		if ru < 0 {
			continue
		}
		gap := m.crossGap
		if m.roomBuilding[ru] == bld {
			gap = m.sameGap
		}
		if abs(s-b.slotOf[u])-1 < gap {
			return false
		}
	}
	return true
}

// score fills in the six goals, unplaced first, lower is better.
func (b *board) score(out *scoreVec) {
	m := b.m
	unplaced, sponsorFinish, finish := 0, 0, 0
	for t := range m.T {
		s := b.slotOf[t]
		if s < 0 {
			unplaced++
			continue
		}
		finish = max(finish, s+1)
		if m.taskSponsor[t] {
			sponsorFinish = max(sponsorFinish, s+1)
		}
	}

	idle := 0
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
		if held > 0 {
			idle += last - first + 1 - held
		}
	}

	changes, lessBreaks := 0, 0
	for _, tasks := range m.entryTasks {
		if len(tasks) < 2 {
			continue
		}
		b.order = b.order[:0]
		for _, t := range tasks {
			if b.slotOf[t] >= 0 {
				b.order = insertBySlot(b.order, b.slotOf, t)
			}
		}
		for i := 1; i < len(b.order); i++ {
			a, c := b.order[i-1], b.order[i]
			if m.roomBuilding[b.roomOf[a]] != m.roomBuilding[b.roomOf[c]] {
				changes++
			}
			lessBreaks -= b.slotOf[c] - b.slotOf[a] - 1
		}
	}

	*out = scoreVec{unplaced, sponsorFinish, idle, finish, changes, lessBreaks}
}

func (b *board) placements(in PlanInputs) []Placement {
	var out []Placement
	for t := range b.m.T {
		if b.roomOf[t] < 0 {
			continue
		}
		task := in.Tasks[t]
		out = append(out, Placement{EntryID: task.EntryID, ChallengeID: task.ChallengeID, RoomID: in.Rooms[b.roomOf[t]].ID, Slot: b.slotOf[t]})
	}
	return out
}

// insertBySlot adds presentation t to list, kept in slot order. Insertion beats a
// sort call for the handful of presentations one project has.
func insertBySlot(list, slotOf []int, t int) []int {
	i := len(list)
	list = append(list, t)
	for i > 0 && slotOf[list[i-1]] > slotOf[t] {
		list[i] = list[i-1]
		i--
	}
	list[i] = t
	return list
}

func lexCompare(a, b *scoreVec) int {
	for i := range a {
		if a[i] != b[i] {
			return a[i] - b[i]
		}
	}
	return 0
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// sweep is the first schedule: walk the grid slot by slot; every free room takes
// the waiting presentation that is hardest to place (most presentations for its
// project, then the one keeping its project in one building), sponsor
// presentations in a first pass so sponsor judging packs at the start.
func sweep(m *model, b *board) {
	priority := func(t int) int { return len(m.entryTasks[m.taskEntry[t]]) }
	for _, sponsorPass := range []bool{true, false} {
		waiting := make([][]int, m.C)
		for t := range m.T {
			if b.roomOf[t] < 0 && m.taskSponsor[t] == sponsorPass {
				waiting[m.taskChallenge[t]] = append(waiting[m.taskChallenge[t]], t)
			}
		}
		for _, list := range waiting {
			slices.SortFunc(list, func(x, y int) int { return cmp.Or(priority(y)-priority(x), x-y) })
		}

		for s := range m.S {
			for r := range m.R {
				c := m.roomChallenge[r]
				list := waiting[c]
				if len(list) == 0 || b.grid[r*m.S+s] != -1 {
					continue
				}
				pick, pickHops := -1, math.MaxInt
				for i, t := range list {
					if !b.fits(t, r, s) {
						continue
					}
					if hops := buildingHops(m, b, t, r); hops < pickHops {
						pick, pickHops = i, hops
						if hops == 0 {
							break
						}
					}
				}
				if pick < 0 {
					continue
				}
				b.place(list[pick], r, s)
				waiting[c] = slices.Delete(list, pick, pick+1)
			}
		}
	}
}

// buildingHops is how many of t's placed project-mates are in another building than
// room r.
func buildingHops(m *model, b *board, t, r int) int {
	hops := 0
	for _, u := range m.entryTasks[m.taskEntry[t]] {
		if u == t || b.roomOf[u] < 0 {
			continue
		}
		if m.roomBuilding[b.roomOf[u]] != m.roomBuilding[r] {
			hops++
		}
	}
	return hops
}

// nearestMate is the nearest placed project-mate, in slots; S when there is none.
func nearestMate(m *model, b *board, t, s int) int {
	nearest := m.S
	for _, u := range m.entryTasks[m.taskEntry[t]] {
		if u == t || b.slotOf[u] < 0 {
			continue
		}
		nearest = min(nearest, abs(s-b.slotOf[u]))
	}
	return nearest
}

// complete finishes a schedule the repair could not, by min-conflicts search. A
// waiting presentation takes the cell where it displaces the least: the cell's
// occupant and any project-mates it would now be too close to, each counted at its
// weight. Whoever it displaces waits instead and may not retake the cell it lost
// for a while. Every move adds one to the weight of everyone still waiting, so the
// hardest presentation goes next, the ones that are hard to seat become expensive
// to displace, and the search does not circle. It gives up after about budget
// cells looked at, leaving the board as it found it. True if everything is placed.
func complete(m *model, b *board, random func() float64, budget int) bool {
	start := newBoard(m)
	start.copyFrom(b)
	weight := make([]float64, m.T)
	for t := range weight {
		weight[t] = 1
	}
	lostCell := make([]int, m.T)
	for t := range lostCell {
		lostCell[t] = -1
	}
	lostUntil := make([]int, m.T)
	var waiting []int
	for t := range m.T {
		if b.roomOf[t] < 0 {
			waiting = append(waiting, t)
		}
	}
	var displaced []int
	// clashes appends the project-mates of t too close to slot s in building bld to
	// out, and returns their total weight.
	clashes := func(t, bld, s int, out *[]int) float64 {
		cost := 0.0
		for _, u := range m.entryTasks[m.taskEntry[t]] {
			ru := b.roomOf[u]
			if u == t || ru < 0 {
				continue
			}
			gap := m.crossGap
			if m.roomBuilding[ru] == bld {
				gap = m.sameGap
			}
			if abs(s-b.slotOf[u])-1 >= gap {
				continue
			}
			cost += weight[u]
			if out != nil {
				*out = append(*out, u)
			}
		}
		return cost
	}

	work := 0
	for step := 0; len(waiting) > 0 && work < budget; step++ {
		pick := 0
		for i := 1; i < len(waiting); i++ {
			if weight[waiting[i]] > weight[waiting[pick]] {
				pick = i
			}
		}
		t := waiting[pick]

		// The cheapest cell, ties broken at random.
		bestCost := math.Inf(1)
		bestCell := -1
		ties := 0
		for _, rooms := range m.classesOf[m.taskChallenge[t]] {
			bld := m.roomBuilding[rooms[0]]
			for s := range m.S {
				work++
				cost := clashes(t, bld, s, nil)
				if cost > bestCost {
					continue
				}
				for _, r := range rooms {
					cell := r*m.S + s
					if cell == lostCell[t] && step < lostUntil[t] {
						continue
					}
					u := b.grid[cell]
					total := cost
					if u >= 0 {
						total += weight[u]
					}
					if total < bestCost {
						bestCost = total
						bestCell = cell
						ties = 1
					} else if total == bestCost {
						draw := random()
						ties++
						if draw*float64(ties) < 1 {
							bestCell = cell
						}
					}
					// Free rooms of a class are alike: the first stands for the rest.
					if u < 0 {
						break
					}
				}
			}
		}
		if bestCell < 0 {
			break
		}

		r := bestCell / m.S
		s := bestCell % m.S
		displaced = displaced[:0]
		if b.grid[bestCell] >= 0 {
			displaced = append(displaced, b.grid[bestCell])
		}
		clashes(t, m.roomBuilding[r], s, &displaced)
		waiting[pick] = waiting[len(waiting)-1]
		waiting = waiting[:len(waiting)-1]
		for _, u := range displaced {
			lostCell[u] = b.roomOf[u]*m.S + b.slotOf[u]
			lostUntil[u] = step + tenure + int(random()*tenure)
			b.lift(u)
			waiting = append(waiting, u)
		}
		b.place(t, r, s)
		for _, u := range waiting {
			weight[u]++
		}
	}
	if len(waiting) == 0 {
		return true
	}
	b.copyFrom(start)
	return false
}
