package grade

import (
	"slices"

	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	"github.com/DataScience-GT/query/sites/backend/internal/judging"
)

// Turns evaluations into placings: one ranking per challenge and one overall. A
// project's score is the mean of its counted evaluations (Scored), each calibrated
// for its judge's habits first (Calibrate); equal scores share a placing. The raw
// mean is kept beside it. Projects nobody scored are left out rather than listed
// last, since a placing is published and "8th of 8" for a project no judge reached
// would be a claim nobody made.
//
// Judges grade against a challenge's root, so a child challenge (an individual prize
// under a group like "MLH Challenges") is ranked from its root's evaluations, among
// the projects entered in the child.

const (
	// OverallScope is the placement scope for the ranking across every challenge.
	OverallScope = "overall"
	overallLabel = "Overall"
)

// Membership says a project is entered in a challenge.
type Membership struct{ EntryID, ChallengeID string }

// PlacementInput is what to rank.
type PlacementInput struct {
	// EntryIDs are the projects still in judging. Evaluations of anything else are
	// ignored.
	EntryIDs    []string
	Memberships []Membership
	// Challenges is every challenge, in the order rankings should come out. Only ID,
	// Label and ParentID are read.
	Challenges  []dbq.JudgingChallenge
	Evaluations []Evaluation
}

// Placement is one project's place in one scope.
type Placement struct {
	// Scope is OverallScope or a challenge id.
	Scope, ScopeLabel string
	EntryID           string
	Placement         int
	// Score is calibrated for judge bias. This is what ranks.
	Score float64
	// RawScore is the plain mean of the same evaluations.
	RawScore        float64
	EvaluationCount int
}

// ComputePlacements ranks overall and per challenge.
func ComputePlacements(in PlacementInput) []Placement {
	// Sorted so a tie keeps the same order from one compute to the next.
	entryIDs := slices.Clone(in.EntryIDs)
	slices.Sort(entryIDs)
	entryIDs = slices.Compact(entryIDs)
	live := make(map[string]bool, len(entryIDs))
	for _, id := range entryIDs {
		live[id] = true
	}

	// Calibrated once, over every counted evaluation of a live entry, so a judge's
	// habits are learned from all of their grades and not from the slice that fell in
	// one scope.
	var liveEvaluations []Evaluation
	for _, evaluation := range in.Evaluations {
		if live[evaluation.EntryID] {
			liveEvaluations = append(liveEvaluations, evaluation)
		}
	}
	adjusted := Calibrate(liveEvaluations).Adjusted

	evaluationsOf := map[string][]Scored{}
	rawOf := map[string][]Scored{}
	for _, evaluation := range liveEvaluations {
		scored := Scored{ChallengeID: evaluation.ChallengeID, RatingsComplete: evaluation.RatingsComplete, Ratings: evaluation.Ratings}
		rawOf[evaluation.EntryID] = append(rawOf[evaluation.EntryID], scored)
		if score, ok := adjusted[evaluation.ID]; ok {
			scored.Adjusted = &score
		}
		evaluationsOf[evaluation.EntryID] = append(evaluationsOf[evaluation.EntryID], scored)
	}

	type candidate struct {
		entryID  string
		summary  ScoreSummary
		rawScore float64
	}
	rank := func(scope, scopeLabel string, candidates []string, summarize func([]Scored) ScoreSummary) []Placement {
		var scored []candidate
		for _, entryID := range candidates {
			summary := summarize(evaluationsOf[entryID])
			// The same evaluations on their plain ratings.
			raw := summarize(rawOf[entryID]).Score
			if summary.Score != nil && raw != nil {
				scored = append(scored, candidate{entryID, summary, *raw})
			}
		}
		var placements []Placement
		for _, row := range RankByScore(scored, func(c candidate) *float64 { return c.summary.Score }) {
			placements = append(placements, Placement{
				Scope: scope, ScopeLabel: scopeLabel, EntryID: row.Row.entryID, Placement: row.Rank,
				Score: *row.Row.summary.Score, RawScore: row.Row.rawScore, EvaluationCount: row.Row.summary.Count,
			})
		}
		return placements
	}

	placements := rank(OverallScope, overallLabel, entryIDs, OverallScore)
	for _, challenge := range in.Challenges {
		// Evaluations are stored against the root, whichever challenge is ranked.
		evaluated := challenge.ID
		if root := judging.RootOf(in.Challenges, challenge.ID); root != nil {
			evaluated = root.ID
		}
		members := map[string]bool{}
		for _, membership := range in.Memberships {
			if membership.ChallengeID == challenge.ID {
				members[membership.EntryID] = true
			}
		}
		var candidates []string
		for _, id := range entryIDs {
			if members[id] {
				candidates = append(candidates, id)
			}
		}
		placements = append(placements, rank(challenge.ID, challenge.Label, candidates, func(evals []Scored) ScoreSummary {
			return ScopedScore(evals, evaluated)
		})...)
	}
	return placements
}
