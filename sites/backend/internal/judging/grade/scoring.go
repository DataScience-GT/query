package grade

import (
	"math"
	"slices"
	"strconv"
)

// Pure scoring for room judging. A judge's evaluation scores the mean of its 1 to 5
// ratings; a project's score in a scope is the mean of those evaluation scores,
// counting evaluations that hold every rating. A written response left empty does
// not stop one counting: a draft submitted at the hard end is often short of a
// response and is the project's only grade. Every evaluation weighs the same,
// whoever wrote it. Placements feed in the calibrated score of each evaluation
// (Calibrate) in place of the raw mean; the judge desk does not.

// Scored is an evaluation as scoring sees it.
type Scored struct {
	ChallengeID string
	// RatingsComplete says it holds a rating for every rating item of the rubric
	// (HasEveryRating). It counts when this is true, whatever was left unwritten.
	RatingsComplete bool
	// Ratings are the 1 to 5 rating values it holds.
	Ratings []float64
	// Adjusted is counted in place of the mean of the ratings when set: the
	// calibrated score.
	Adjusted *float64
}

// ScoreSummary is a score and how many evaluations it is the mean of.
type ScoreSummary struct {
	// Score is nil when no counted evaluation has a rating.
	Score *float64
	Count int
}

// MeanOrNil is the arithmetic mean, nil for no values.
func MeanOrNil(values []float64) *float64 {
	if len(values) == 0 {
		return nil
	}
	sum := 0.0
	for _, value := range values {
		sum += value
	}
	mean := sum / float64(len(values))
	return &mean
}

// EvaluationScore is one evaluation's score: the mean of its ratings, nil with none.
func EvaluationScore(values []float64) *float64 { return MeanOrNil(values) }

// HasEveryRating says whether an evaluation rated every rating item. The rubric is
// fixed once an evaluation exists, and a rating is stored once per item, so counting
// them against the rubric's rating items is enough. Responses are not looked at.
func HasEveryRating(ratings, ratingItems int) bool { return ratings >= ratingItems }

func summarize(evals []Scored) ScoreSummary {
	var scores []float64
	for _, evaluation := range evals {
		if !evaluation.RatingsComplete {
			continue
		}
		score := evaluation.Adjusted
		if score == nil {
			score = EvaluationScore(evaluation.Ratings)
		}
		if score != nil {
			scores = append(scores, *score)
		}
	}
	return ScoreSummary{Score: MeanOrNil(scores), Count: len(scores)}
}

// ScopedScore is a project's score in one challenge, from that project's evaluations.
func ScopedScore(evals []Scored, challengeID string) ScoreSummary {
	var inScope []Scored
	for _, evaluation := range evals {
		if evaluation.ChallengeID == challengeID {
			inScope = append(inScope, evaluation)
		}
	}
	return summarize(inScope)
}

// OverallScore is a project's overall score: every counted evaluation, in any
// challenge.
func OverallScore(evals []Scored) ScoreSummary { return summarize(evals) }

// jsRound is Math.round: halves go up.
func jsRound(x float64) float64 {
	f := math.Floor(x)
	if x-f >= 0.5 {
		f++
	}
	return f
}

// Placements are stored as numeric(4,2), so scores that print the same must tie the
// same; comparing raw floats split 3.333... from 3.333... by rounding noise.
func toHundredths(score float64) float64 { return jsRound(score * 100) }

// Ranked is a row with its rank.
type Ranked[T any] struct {
	Row  T
	Rank int
}

// RankByScore ranks rows by score, highest first. Equal scores share a rank and the
// next rank skips (1, 1, 3). Rows without a score come last and share the rank after
// the scored ones. Ties keep their input order.
func RankByScore[T any](rows []T, score func(T) *float64) []Ranked[T] {
	type keyed struct {
		row  T
		key  float64
		none bool
	}
	ordered := make([]keyed, len(rows))
	for i, row := range rows {
		ordered[i] = keyed{row: row}
		if s := score(row); s != nil {
			ordered[i].key = toHundredths(*s)
		} else {
			ordered[i].none = true
		}
	}
	slices.SortStableFunc(ordered, func(a, b keyed) int {
		switch {
		case a.none != b.none:
			if a.none {
				return 1
			}
			return -1
		case a.key > b.key:
			return -1
		case a.key < b.key:
			return 1
		}
		return 0
	})

	ranked := make([]Ranked[T], len(ordered))
	rank := 0
	for position, item := range ordered {
		if position == 0 || item.none != ordered[position-1].none || item.key != ordered[position-1].key {
			rank = position + 1
		}
		ranked[position] = Ranked[T]{item.row, rank}
	}
	return ranked
}

// RoundScore is a score as the numeric(4,2) column keeps it: to hundredths, the way
// JavaScript's toFixed(2) wrote it, which rounds an exact tie up where Go's formatter
// rounds it to even. Ties are the odd eighths.
func RoundScore(score float64) float64 {
	if eighths := score * 8; eighths == math.Trunc(eighths) && math.Mod(eighths, 2) != 0 {
		score = math.Nextafter(score, math.Inf(1))
	}
	rounded, _ := strconv.ParseFloat(strconv.FormatFloat(score, 'f', 2, 64), 64)
	return rounded
}
