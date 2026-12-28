package grade

import (
	"crypto/sha256"
	"encoding/hex"
	"math"
	"slices"
	"strings"
)

// The order a judge is sent through a challenge's projects. Every judge gets their
// own shuffle of the same projects, so judges at one table draw a random sample each
// and rarely reach for the same project at once. The shuffle is a hash, not a random
// draw: it does not move between polls, and a judge who reloads is sent to the same
// project.

// QueueWindowSize is how many open projects at the front of their queue a judge may
// start at an untimed challenge. Calibration depends on each judge's sample being
// random. A small window lets a judge skip a team that is away from its table without
// letting them pick projects.
const QueueWindowSize = 3

// Unlimited is the window of a scheduled challenge, where the schedule already
// decides who sees what.
const Unlimited = math.MaxInt

// Candidate is a project in a judge's queue.
type Candidate struct {
	EntryID string
	Grading GradingState
	// Assigned says it is a presentation assigned to this judge (scheduled
	// challenges only).
	Assigned bool
}

// QueueOrder is entryIDs in the order judgeID is sent through them for the
// challenge: by the hash of judge, project and challenge.
func QueueOrder(judgeID, challengeID string, entryIDs []string) []string {
	type keyed struct{ entryID, key string }
	keys := make([]keyed, len(entryIDs))
	for i, entryID := range entryIDs {
		sum := sha256.Sum256([]byte(judgeID + ":" + entryID + ":" + challengeID))
		keys[i] = keyed{entryID, hex.EncodeToString(sum[:])}
	}
	// Equal hashes can only come from the same project listed twice.
	slices.SortStableFunc(keys, func(a, b keyed) int { return strings.Compare(a.key, b.key) })

	ordered := make([]string, len(keys))
	for i, k := range keys {
		ordered[i] = k.entryID
	}
	return ordered
}

// Window is the open projects a judge is offered: the first window of them in their
// queue order, with the presentations assigned to the judge ahead of the rest (each
// group in that order). A scheduled challenge passes Unlimited.
func Window(judgeID, challengeID string, candidates []Candidate, window int) []string {
	var open []string
	assigned := map[string]bool{}
	for _, candidate := range candidates {
		if candidate.Grading != StateOpen {
			continue
		}
		open = append(open, candidate.EntryID)
		if candidate.Assigned {
			assigned[candidate.EntryID] = true
		}
	}

	ordered := QueueOrder(judgeID, challengeID, open)
	offered := make([]string, 0, len(ordered))
	for _, entryID := range ordered {
		if assigned[entryID] {
			offered = append(offered, entryID)
		}
	}
	for _, entryID := range ordered {
		if !assigned[entryID] {
			offered = append(offered, entryID)
		}
	}
	return offered[:min(window, len(offered))]
}

// Offered is the projects a judge may start: the Window once those they skipped have
// gone to the back of their queue, so teams away from their tables cannot fill it.
// Both the next-project pick and the check on a claim go through it.
func Offered(judgeID, challengeID string, candidates []Candidate, skip []string, window int) []string {
	var kept, passed []string
	for _, entryID := range Window(judgeID, challengeID, candidates, Unlimited) {
		if slices.Contains(skip, entryID) {
			passed = append(passed, entryID)
		} else {
			kept = append(kept, entryID)
		}
	}
	ordered := append(kept, passed...)
	return ordered[:min(window, len(ordered))]
}

// NextToGrade is the next project for the judge to grade: the first of the projects
// their queue offers that they have not skipped, or "" when there is none.
func NextToGrade(judgeID, challengeID string, candidates []Candidate, skip []string, window int) string {
	for _, entryID := range Offered(judgeID, challengeID, candidates, skip, window) {
		if !slices.Contains(skip, entryID) {
			return entryID
		}
	}
	return ""
}
