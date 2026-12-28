package schedule

import "slices"

func patienceFor(goal int) int {
	if goal == goalUnplaced {
		return unplacedPatience
	}
	return patience
}

// nextGoal is the first goal not yet at its bound that the search has not given up on.
func nextGoal(current *scoreVec, bounds []float64, stalled []int) (int, bool) {
	for g := range goals {
		if float64(current[g]) > bounds[g] && stalled[g] < patienceFor(g) {
			return g, true
		}
	}
	return 0, false
}

// improve works the goals in priority order until each is at its bound or out of
// ideas, and returns the best score it saw. The board ends as the best schedule.
func improve(m *model, b *board, bounds []float64, iterations int, seed uint32) scoreVec {
	random := generator(seed)
	best := newBoard(m)
	best.copyFrom(b)
	var current, bestScore, trial, next scoreVec
	b.score(&current)
	bestScore = current

	saved := newBoard(m)
	stalled := make([]int, goals)
	nodes := 0
	// Polishing tries per presentation; trades are cheap, so this is generous.
	polishBudget := 400 * m.T
	// Re-seating work per round: a few hundred cost checks per presentation covers
	// the cells of every class it might move to, many times over.
	reassignBudget := 2000 * m.T
	compacted, polished := false, false
	kicked := 0
	last := &seated{b: newBoard(m), finish: -1}
	exact := newRepairer(m, b)

	// keepIfNoWorse keeps the board if it scores no worse than current, otherwise
	// puts saved back. True if it scored better.
	keepIfNoWorse := func() bool {
		b.score(&trial)
		order := slices.Compare(trial[:], current[:])
		if order > 0 {
			b.copyFrom(saved)
			return false
		}
		current = trial
		if slices.Compare(current[:], bestScore[:]) < 0 {
			bestScore = current
			best.copyFrom(b)
		}
		return order < 0
	}

	// settle makes sponsor moves, then exact re-seating and sponsor moves in turn for
	// as long as the pair helps.
	settle := func() {
		compact(m, b, current[goalSponsorFinish], true, polishBudget)
		b.score(&trial)
		for range settleRounds {
			reassign(m, b, current[goalFinish], reassignBudget, last)
			compact(m, b, current[goalSponsorFinish], true, polishBudget)
			b.score(&next)
			if slices.Compare(next[:], trial[:]) >= 0 {
				break
			}
			trial = next
		}
	}

	for range iterations {
		goal, found := nextGoal(&current, bounds, stalled)
		// Every goal at its bound or out of ideas. An unfinished schedule never gets
		// here: unplaced presentations make everything else meaningless.
		if !found || (goal > goalUnplaced && current[goalUnplaced] > 0) {
			break
		}

		// Once the sponsor finish has settled, sponsor idle gets single moves before
		// any exact repair.
		if goal >= goalSponsorIdle && !compacted {
			compacted = true
			saved.copyFrom(b)
			settled := goal > goalFinish || float64(current[goalFinish]) <= bounds[goalFinish]
			compact(m, b, current[goalSponsorFinish], settled, polishBudget)
			keepIfNoWorse()
			continue
		}

		// Changes and breaks go to the cheap trades first, then to settling.
		if goal >= goalChanges && !polished {
			polished = true
			saved.copyFrom(b)
			polish(m, b, current[goalFinish], polishBudget)
			settle()
			keepIfNoWorse()
			continue
		}
		// After that each round is a kick: the exact repair re-places a neighbourhood
		// any way it can inside the finishes, whatever that does to changes and
		// breaks, and settling from there is kept if it lands no worse than before.
		if goal >= goalChanges {
			kicked++
			if kicked > kickLimit {
				break
			}
		}

		freed := neighbourhood(m, b, goal, &current, random)
		if len(freed) == 0 {
			stalled[goal] = patience
			continue
		}

		saved.copyFrom(b)
		for _, t := range freed {
			b.lift(t)
		}
		within := caps{sponsor: current[goalSponsorFinish], all: current[goalFinish]}
		if goal == goalSponsorFinish {
			within.sponsor = current[goalSponsorFinish] - 1
		} else if within.sponsor == 0 {
			within.sponsor = m.S
		}
		if goal == goalFinish {
			within.all = current[goalFinish] - 1
		} else if current[goalUnplaced] > 0 {
			within.all = m.S
		}
		if goal == goalUnplaced {
			within.sponsor = m.S
		}
		if !exact.repair(freed, goal, within, goal == goalUnplaced, &nodes) {
			b.copyFrom(saved)
			stalled[goal]++
			continue
		}
		if goal >= goalChanges {
			settle()
		}
		if keepIfNoWorse() {
			for g := goal; g < goals; g++ {
				stalled[g] = 0
			}
		} else {
			stalled[goal]++
		}
	}

	b.copyFrom(best)
	// A last polish of the best schedule, which the kicks may have left with trades
	// still open.
	if bestScore[goalUnplaced] == 0 && polished {
		polish(m, b, bestScore[goalFinish], polishBudget)
		b.score(&trial)
		if slices.Compare(trial[:], bestScore[:]) < 0 {
			bestScore = trial
		} else {
			b.copyFrom(best)
		}
	}
	return bestScore
}
