package schedule

import (
	"math"
	"slices"
)

// polish works through the building changes and breaks, which are per project, and
// a project's breaks are just (last slot - first slot) - (presentations - 1): only
// its ends matter. So trading two presentations of one challenge, or moving a
// general one to a free cell, changes two projects at most, and its effect costs a
// handful of operations to measure instead of a full rescore. Trades leave every
// room's occupancy as it was, so sponsor finish, sponsor idle and the finish cannot
// move; moves stay inside the current finish.
//
// It works through a queue of every project; a project that changes goes back on the
// queue along with its trade partner, so later rounds touch only what moved. Fewer
// changes first, then more breaks. It spends at most budget tries.
func polish(m *model, b *board, finish, budget int) {
	// Lower is better. One building change outweighs any difference in spread two
	// projects can make between them.
	weight := 2*m.S + 1
	var visits []int
	changesOf := make([]int, m.E)
	cost := func(e int) int {
		visits = visits[:0]
		for _, t := range m.entryTasks[e] {
			if b.slotOf[t] >= 0 {
				visits = insertBySlot(visits, b.slotOf, t)
			}
		}
		if len(visits) < 2 {
			return 0
		}
		changes := 0
		for i := 1; i < len(visits); i++ {
			if m.roomBuilding[b.roomOf[visits[i-1]]] != m.roomBuilding[b.roomOf[visits[i]]] {
				changes++
			}
		}
		changesOf[e] = changes
		spread := b.slotOf[visits[len(visits)-1]] - b.slotOf[visits[0]]
		return changes*weight - spread
	}

	cached := make([]int, m.E)
	queued := make([]bool, m.E)
	var queue []int
	enqueue := func(e int) {
		if queued[e] || len(m.entryTasks[e]) < 2 {
			return
		}
		queued[e] = true
		queue = append(queue, e)
	}
	for e := range m.E {
		cached[e] = cost(e)
		enqueue(e)
	}

	// A project already at its own fewest possible building changes can only gain
	// breaks, and breaks only grow by moving outside its current span.
	leastChanges := make([]int, m.E)
	for e, tasks := range m.entryTasks {
		leastChanges[e] = fewestBuildings(m, tasks) - 1
	}

	tries := 0
	// attempt tries trading t with whoever sits in (r, s), or moving it there if the
	// cell is free (general presentations only: sponsor rooms keep their occupancy so
	// sponsor idle cannot move). It keeps the change if the two projects' cost drops;
	// true if it did.
	attempt := func(t, e, r, s int) bool {
		u := b.grid[r*m.S+s]
		if u == t {
			return false
		}
		r1, s1 := b.roomOf[t], b.slotOf[t]
		// The trial costs overwrite the cached change counts; a refused change puts
		// them back.
		changesE := changesOf[e]
		if u < 0 {
			if m.taskSponsor[t] {
				return false
			}
			tries++
			b.lift(t)
			if b.fits(t, r, s) {
				b.place(t, r, s)
				if ce := cost(e); ce < cached[e] {
					cached[e] = ce
					return true
				}
				b.lift(t)
			}
			b.place(t, r1, s1)
			changesOf[e] = changesE
			return false
		}
		f := m.taskEntry[u]
		if f == e {
			return false
		}
		tries++
		changesF := changesOf[f]
		before := cached[e] + cached[f]
		b.lift(t)
		b.lift(u)
		if b.fits(t, r, s) {
			b.place(t, r, s)
			if b.fits(u, r1, s1) {
				b.place(u, r1, s1)
				ce, cf := cost(e), cost(f)
				if ce+cf < before {
					cached[e] = ce
					cached[f] = cf
					enqueue(f)
					return true
				}
				b.lift(u)
			}
			b.lift(t)
		}
		b.place(t, r1, s1)
		b.place(u, r, s)
		changesOf[e] = changesE
		changesOf[f] = changesF
		return false
	}

	for head := 0; head < len(queue) && tries < budget; head++ {
		e := queue[head]
		queued[e] = false
		first, last := m.S, -1
		for _, v := range m.entryTasks[e] {
			first = min(first, b.slotOf[v])
			last = max(last, b.slotOf[v])
		}
		tangled := changesOf[e] > leastChanges[e]

		moved := false
		for _, t := range m.entryTasks[e] {
			classes := m.classesOf[m.taskChallenge[t]]
			stop := tries + trialsPerTask
			// try is every room of every class at slot s.
			try := func(s int) {
				for _, rooms := range classes {
					// The same for every room of a class: one check rules it out.
					if !b.spaced(t, m.roomBuilding[rooms[0]], s) {
						continue
					}
					for _, r := range rooms {
						if attempt(t, e, r, s) {
							moved = true
							return
						}
					}
				}
			}
			if tangled {
				// Every cell of the challenge: untangling may need a move inward.
				for s := 0; s < finish && !moved && tries < stop; s++ {
					try(s)
				}
			} else {
				// Outside the span only, furthest first: the biggest gains come first
				// and the first one that helps is taken.
				for k := 0; k < finish && !moved && tries < stop; k++ {
					s := finish - 1 - (k >> 1)
					if k%2 == 0 {
						s = k >> 1
					}
					if s >= first && s <= last {
						continue
					}
					try(s)
				}
			}
			if moved {
				break
			}
		}
		if moved {
			enqueue(e)
		}
	}
}

// mates prices one presentation at many cells in a row, for the moves below: its
// project-mates are gathered once, in slot order, and each price is then a short
// scan. A price is the project's building changes times weight, minus how far apart
// its first and last presentations are, so lower is better and, with a weight above
// any spread the moves at hand can gain, changes come first and breaks second;
// +Inf where a mate is too close. Every presentation of the project must be placed.
type mates struct {
	m       *model
	b       *board
	weight  float64
	slots   []int
	halls   []int
	count   int
	changes int
}

func newMates(m *model, b *board, weight float64) *mates {
	return &mates{m: m, b: b, weight: weight, slots: make([]int, m.mostTasks), halls: make([]int, m.mostTasks)}
}

// of gathers the project-mates of presentation t.
func (x *mates) of(t int) {
	m, b := x.m, x.b
	n := 0
	for _, u := range m.entryTasks[m.taskEntry[t]] {
		if u == t {
			continue
		}
		s := b.slotOf[u]
		hall := m.roomBuilding[b.roomOf[u]]
		j := n - 1
		for j >= 0 && x.slots[j] > s {
			x.slots[j+1] = x.slots[j]
			x.halls[j+1] = x.halls[j]
			j--
		}
		x.slots[j+1] = s
		x.halls[j+1] = hall
		n++
	}
	changes := 0
	for i := 1; i < n; i++ {
		if x.halls[i] != x.halls[i-1] {
			changes++
		}
	}
	x.count = n
	x.changes = changes
}

// price is the project's price with the presentation at slot s in building bld.
func (x *mates) price(bld, s int) float64 {
	n := x.count
	if n == 0 {
		return 0
	}
	at := 0
	for i := range n {
		gap := abs(s-x.slots[i]) - 1
		need := x.m.crossGap
		if x.halls[i] == bld {
			need = x.m.sameGap
		}
		if gap < need {
			return math.Inf(1)
		}
		if x.slots[i] < s {
			at = i + 1
		}
	}
	changes := x.changes
	if at > 0 && at < n && x.halls[at-1] != x.halls[at] {
		changes--
	}
	if at > 0 && x.halls[at-1] != bld {
		changes++
	}
	if at < n && x.halls[at] != bld {
		changes++
	}
	return float64(changes)*x.weight - float64(max(x.slots[n-1], s)-min(x.slots[0], s))
}

// compact: sponsor idle is a room-by-room matter, each sponsor room's presentations
// should run unbroken. This moves sponsor presentations to free cells of their
// challenge before the sponsor finish, each to the cell that cuts the most idle,
// then the most building changes, then adds the most breaks, round after round
// until no move helps or budget trials are spent. A move touches two rooms and one
// project, so a trial costs two row scans and one short itinerary. While the finish
// is still open (settled false), only moves that cut idle are made: spreading
// sponsor presentations out for breaks can leave the general ones no room to finish
// earlier.
func compact(m *model, b *board, sponsorFinish int, settled bool, budget int) {
	// Each room's sponsor presentations: first and last slot, and how many.
	firstOf := make([]int, m.R)
	lastOf := make([]int, m.R)
	heldOf := make([]int, m.R)
	sponsorAt := func(r, s int) bool {
		t := b.grid[r*m.S+s]
		return t >= 0 && m.taskSponsor[t]
	}
	measure := func(r int) {
		firstOf[r], lastOf[r], heldOf[r] = -1, -1, 0
		for s := range m.S {
			if !sponsorAt(r, s) {
				continue
			}
			if firstOf[r] < 0 {
				firstOf[r] = s
			}
			lastOf[r] = s
			heldOf[r]++
		}
	}
	for r := range m.R {
		measure(r)
	}
	idleOf := func(first, last, held int) int {
		if held > 0 {
			return last - first + 1 - held
		}
		return 0
	}
	// idleWith is the same with one more presentation at slot s.
	idleWith := func(first, last, held, s int) int {
		if held > 0 {
			return max(last, s) - min(first, s) - held
		}
		return 0
	}
	mt := newMates(m, b, float64(2*m.S+1))

	tries := 0
	for moved := true; moved && tries < budget; {
		moved = false
		for x := 0; x < m.T && tries < budget; x++ {
			if !m.taskSponsor[x] {
				continue
			}
			r0, s0 := b.roomOf[x], b.slotOf[x]
			idle0 := idleOf(firstOf[r0], lastOf[r0], heldOf[r0])
			// Room r0 without x.
			first0, last0, held0 := firstOf[r0], lastOf[r0], heldOf[r0]-1
			if held0 > 0 && s0 == first0 {
				for first0++; !sponsorAt(r0, first0); {
					first0++
				}
			}
			if held0 > 0 && s0 == last0 {
				for last0--; !sponsorAt(r0, last0); {
					last0--
				}
			}
			idleLeft := idleOf(first0, last0, held0) - idle0
			mt.of(x)
			cost0 := mt.price(m.roomBuilding[r0], s0)
			bestIdle, bestCost := 0, 0.0
			bestRoom, bestSlot := -1, -1
			for _, r := range m.roomsOf[m.taskChallenge[x]] {
				bld := m.roomBuilding[r]
				idleHere := idleOf(firstOf[r], lastOf[r], heldOf[r])
				for s := range sponsorFinish {
					if b.grid[r*m.S+s] != -1 {
						continue
					}
					price := mt.price(bld, s)
					if math.IsInf(price, 1) {
						continue
					}
					tries++
					var idle int
					if r == r0 {
						idle = idleWith(first0, last0, held0, s) - idle0
					} else {
						idle = idleLeft + idleWith(firstOf[r], lastOf[r], heldOf[r], s) - idleHere
					}
					if idle > bestIdle {
						continue
					}
					cost := price - cost0
					if idle < bestIdle || (cost < bestCost && (idle < 0 || settled)) {
						bestIdle, bestCost = idle, cost
						bestRoom, bestSlot = r, s
					}
				}
			}
			if bestRoom < 0 {
				continue
			}
			b.lift(x)
			b.place(x, bestRoom, bestSlot)
			measure(r0)
			measure(bestRoom)
			moved = true
		}

		// A hole no single move fills may still close by sliding everything on one
		// side of it a slot towards it. Each presentation that slides needs only its
		// own project's breaks one slot over, and the room's span shrinks by one
		// either way, so the cheapest slide in the room wins.
		for r := 0; r < m.R && tries < budget; r++ {
			row := r * m.S
			bld := m.roomBuilding[r]
			first, last := -1, -1
			for s := range m.S {
				t := b.grid[row+s]
				if t < 0 {
					continue
				}
				if !m.taskSponsor[t] {
					first = -1
					break
				}
				if first < 0 {
					first = s
				}
				last = s
			}
			if first < 0 {
				continue
			}
			bestCost := math.Inf(1)
			bestFrom, bestTo, bestStep := -1, -1, 0
			for h := first + 1; h < last; h++ {
				if b.grid[row+h] != -1 {
					continue
				}
				for _, step := range [2]int{-1, 1} {
					from, to := first, h-1
					if step < 0 {
						from, to = h+1, last
					}
					cost := 0.0
					for s := from; s <= to && cost < bestCost; s++ {
						t := b.grid[row+s]
						if t < 0 {
							continue
						}
						tries++
						mt.of(t)
						cost += mt.price(bld, s+step) - mt.price(bld, s)
					}
					if cost < bestCost {
						bestCost = cost
						bestFrom, bestTo, bestStep = from, to, step
					}
				}
			}
			if bestStep == 0 {
				continue
			}
			var sliding []int
			for s := bestFrom; s <= bestTo; s++ {
				if t := b.grid[row+s]; t >= 0 {
					sliding = append(sliding, t, s)
				}
			}
			for i := 0; i < len(sliding); i += 2 {
				b.lift(sliding[i])
			}
			for i := 0; i < len(sliding); i += 2 {
				b.place(sliding[i], r, sliding[i+1]+bestStep)
			}
			measure(r)
			moved = true
		}
	}
}

// seated is the last schedule on which no challenge could improve, and the buffers
// reassign works in, which it reuses from one call to the next.
type seated struct {
	b      *board
	finish int

	weights, dist                      []float64
	moves, pred, mark, queue           []int
	load, capacity, nodeHall, nodeSlot []int
	inQueue                            []bool
}

// grow is buf with room for n elements and whatever it held before.
func grow[T any](buf []T, n int) []T {
	if cap(buf) < n {
		return make([]T, n)
	}
	return buf[:n]
}

// reassign: within one challenge every presentation belongs to a different project,
// so with the other challenges held still each presentation has a fixed cost in
// each cell, and re-seating the whole challenge is an assignment problem. This
// solves it exactly, one challenge at a time, by cancelling negative cycles over
// (class, slot) cells: one presentation moves to another cell, the one there moves
// on, and so on back to the start or into a free seat, whenever together they make
// fewer building changes or more breaks. Sponsor challenges keep the cells they
// hold, so sponsor idle and the sponsor finish stay as they are; general
// presentations may take any free cell before the finish. Rounds repeat while any
// challenge improves, up to budget units of work.
func reassign(m *model, b *board, finish, budget int, last *seated) {
	// A single move shifts at most one project's spread, by less than S, so one
	// building change outweighs any cycle's worth of spread.
	mt := newMates(m, b, float64(m.S*m.T+1))
	// A challenge's problem is its own cells and its projects' other presentations,
	// so only challenges with a project that has moved since last need solving
	// again, and each move made here dirties its project's.
	dirty := make([]bool, m.C)
	touch := func(t int) {
		for _, u := range m.entryTasks[m.taskEntry[t]] {
			dirty[m.taskChallenge[u]] = true
		}
	}
	if last.finish != finish {
		for c := range dirty {
			dirty[c] = true
		}
	} else {
		for t := range m.T {
			if b.roomOf[t] != last.b.roomOf[t] || b.slotOf[t] != last.b.slotOf[t] {
				touch(t)
			}
		}
	}
	// Round and round the challenges, so each gets a turn before any second.
	nextDirty := func(from int) int {
		for i := range m.C {
			if c := (from + i) % m.C; dirty[c] {
				return c
			}
		}
		return -1
	}

	work := 0
	for c := nextDirty(0); c >= 0 && work < budget; c = nextDirty(c + 1) {
		classes := m.classesOf[c]
		fixed := slices.ContainsFunc(m.challengeTasks[c], func(t int) bool { return m.taskSponsor[t] })
		// Cell (k, s) is node k * finish + s; node K is the pool of free seats.
		K := len(classes) * finish
		N := K + 1
		capacity := grow(last.capacity, K)
		load := grow(last.load, K)
		clear(load)
		nodeHall := grow(last.nodeHall, K)
		nodeSlot := grow(last.nodeSlot, K)
		last.capacity, last.load, last.nodeHall, last.nodeSlot = capacity, load, nodeHall, nodeSlot
		for u := range K {
			for _, r := range classes[u/finish] {
				if b.grid[r*m.S+u%finish] >= 0 {
					load[u]++
				}
			}
			capacity[u] = len(classes[u/finish])
			if fixed {
				capacity[u] = load[u]
			}
			nodeHall[u] = m.roomBuilding[classes[u/finish][0]]
			nodeSlot[u] = u % finish
		}

		// weights[u*N+v] is the cheapest move of one presentation from u to v, and
		// moves[u*N+v] which one it is.
		weights := grow(last.weights, N*N)
		moves := grow(last.moves, N*N)
		last.weights, last.moves = weights, moves
		edgesFrom := func(u int) {
			row := weights[u*N : u*N+N]
			for v := range row {
				row[v] = math.Inf(1)
			}
			if load[u] < capacity[u] {
				weights[u*N+K] = 0
			}
			weights[K*N+u] = math.Inf(1)
			if load[u] > 0 {
				weights[K*N+u] = 0
			}
			s := u % finish
			for _, r := range classes[u/finish] {
				t := b.grid[r*m.S+s]
				if t < 0 {
					continue
				}
				mt.of(t)
				here := mt.price(m.roomBuilding[r], s)
				for v := range K {
					if v == u || capacity[v] == 0 {
						continue
					}
					work++
					if delta := mt.price(nodeHall[v], nodeSlot[v]) - here; delta < weights[u*N+v] {
						weights[u*N+v] = delta
						moves[u*N+v] = t
					}
				}
			}
		}
		for v := range N {
			weights[K*N+v] = math.Inf(1)
		}
		for u := range K {
			edgesFrom(u)
		}

		dist := grow(last.dist, N)
		pred := grow(last.pred, N)
		mark := grow(last.mark, N)
		queue := grow(last.queue, N)
		inQueue := grow(last.inQueue, N)
		last.dist, last.pred, last.mark, last.queue, last.inQueue = dist, pred, mark, queue, inQueue
		var cycle, vacated []int
		solved := false
		for work < budget {
			// Bellman-Ford from every node at once, queue-driven so that only nodes
			// whose distance fell are rescanned. Any cycle among the predecessors is a
			// negative one, so they are checked every few scans (a check costs about one
			// scan); an empty queue means there is none.
			for i := range dist {
				dist[i] = 0
				pred[i] = -1
			}
			head, queued := 0, N
			for u := range N {
				queue[u] = u
				inQueue[u] = true
			}
			x := -1
			for scans := 1; queued > 0 && x < 0; scans++ {
				u := queue[head]
				head++
				if head == N {
					head = 0
				}
				queued--
				inQueue[u] = false
				du := dist[u]
				row := u * N
				for v := range N {
					if w := weights[row+v]; du+w < dist[v] {
						dist[v] = du + w
						pred[v] = u
						if !inQueue[v] {
							queue[(head+queued)%N] = v
							inQueue[v] = true
							queued++
						}
					}
				}
				work += N
				if scans%8 != 0 {
					continue
				}
				for i := range mark {
					mark[i] = -1
				}
				for start := 0; start < N && x < 0; start++ {
					y := start
					for y >= 0 && mark[y] == -1 {
						mark[y] = start
						y = pred[y]
					}
					if y >= 0 && mark[y] == start {
						x = y
					}
				}
			}
			if x < 0 {
				solved = true
				break
			}
			cycle = cycle[:0]
			for y := x; ; {
				cycle = append(cycle, y)
				if y = pred[y]; y == x {
					break
				}
			}

			// Lift everyone moving, then seat each in a cell its predecessor left (a
			// sponsor room keeps its occupancy) or else a free one.
			var moving []int
			for _, v := range cycle {
				u := pred[v]
				if u == K || v == K {
					continue
				}
				moving = append(moving, moves[u*N+v], v)
				load[u]--
				load[v]++
			}
			vacated = vacated[:0]
			for i := 0; i < len(moving); i += 2 {
				t := moving[i]
				vacated = append(vacated, b.roomOf[t]*m.S+b.slotOf[t])
				b.lift(t)
			}
			for i := 0; i < len(moving); i += 2 {
				v := moving[i+1]
				s := v % finish
				rooms := classes[v/finish]
				room := -1
				for j := 0; j < len(rooms) && room < 0; j++ {
					cell := rooms[j]*m.S + s
					if slices.Contains(vacated, cell) && b.grid[cell] == -1 {
						room = rooms[j]
					}
				}
				for j := 0; j < len(rooms) && room < 0; j++ {
					if b.grid[rooms[j]*m.S+s] == -1 {
						room = rooms[j]
					}
				}
				b.place(moving[i], room, s)
			}
			for i := 0; i < len(moving); i += 2 {
				touch(moving[i])
			}
			for _, v := range cycle {
				if v != K {
					edgesFrom(v)
				}
			}
		}
		if solved {
			dirty[c] = false
		}
	}
	if !slices.Contains(dirty, true) {
		last.b.copyFrom(b)
		last.finish = finish
	}
}
