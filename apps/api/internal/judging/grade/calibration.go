package grade

import (
	"math"
	"slices"
	"strings"
	"time"
)

// Judge calibration. Each project is graded once per challenge, by one judge, so a
// strict, lenient, bunched or drifting judge decides the score of every project
// they happened to grade. This takes that judge out of the score.
//
// It is valid only because the judge queue (QueueOrder) hands each judge a random
// sample of the projects: a random sample is as good as the pool, so a judge whose
// mean, spread or trend differs from the pool's is showing their own habits, not an
// easier or harder set of projects. Hand a judge picked projects and the correction
// below would punish them for it.
//
// A pool is one root challenge: sponsor judges are compared only with the other
// judges of that sponsor's challenge, table judges with table judges, and a judge
// who grades in two challenges gets separate parameters in each. Within a pool, over
// evaluations that hold every rating, with a score s (the mean of its ratings):
//
//	mu       the pool's mean
//	drift    a judge's grades in order (submittedAt, then id), from
//	         MinDriftGrades of them: the slope of s on the centred order
//	         index, shrunk, removed: s' = s - slope * (i - mean i)
//	sd       the pool's population standard deviation of s' with each judge's
//	         own mean taken out (judges with two or more grades)
//	offset   a = shrink * (mean(s') - mu): stricter (below 0) or more lenient
//	spread   b = 1 + shrink * (sd_j(s') / sd - 1), in [0.5, 2]: bunched or wide
//
//	adjusted = clamp(mu + (s' - mu - a) / b, 1, 5)
//
// where shrink = n / (n + K) for a judge with n grades (KA, KB, KD below).

// Pseudo-evaluations: a judge with n grades is trusted n / (n + K) of the way, so one
// with few grades is pulled toward no correction. KA is for the offset, KB for the
// spread, KD for the drift.
//
// KD is far the largest because a trend is the hardest habit to see. Each grade is
// also the quality of the project it happened to be, which varies by about 0.7 of a
// point, so a judge with no drift at all still has a fitted one from first grade to
// last, off by an sd of 0.5 of a point over 20 grades, 0.4 over 30 and 0.3 over 60.
// KD = 10 passed most of that on as correction: the sd of the drift taken off judges
// with none was 0.32 of a point at 30 grades. KD = 150 holds it under 0.1 at every
// size from 20 to 100 grades (0.07 at 30, 0.09 at 60). Both are measured on simulated
// judges in the "drift tuning" tests.
//
// The price is that a real drift is taken out by the same share, n / (n + KD): 17% of
// it at 30 grades, 29% at 60. Half a point of real drift across a day is mostly left
// in. Taking most of it out as well was the aim, and no weight does both: at that size
// a real drift and the one chance invents look alike, so a smaller KD gives the
// invented correction back as fast as the real one (0.15 of a point at KD = 60). Both
// would take some 150 grades from each judge.
const (
	KA = 3
	KB = 6
	KD = 150
	// MinDriftGrades is the fewest grades before a drift is fitted. Below this chance
	// alone moves the fitted drift by half a point or more (0.9 at 6 grades), as much
	// as a real one worth finding, so none is fitted.
	MinDriftGrades = 20
)

const (
	minSpread = 0.5
	maxSpread = 2
	minRating = 1
	maxRating = 5
	// flat is the size below which a standard deviation is float noise, not a spread.
	flat = 1e-9
)

// Evaluation is a submitted evaluation as calibration and placements read it.
type Evaluation struct {
	ID, JudgeID string
	// ChallengeID is the root challenge. It is the pool: nothing is compared across it.
	ChallengeID string
	EntryID     string
	SubmittedAt time.Time
	// RatingsComplete says it holds a rating for every rating item of the rubric;
	// only these count.
	RatingsComplete bool
	// Ratings are the 1 to 5 rating values it holds.
	Ratings []float64
}

// JudgeCalibration is what was learned about one judge in one challenge.
type JudgeCalibration struct {
	JudgeID, ChallengeID string
	// Evaluations is how many counted, scored evaluations the judge has in this
	// challenge.
	Evaluations int
	// Offset is the rating points taken off the judge's scores. Positive: more lenient
	// than the pool.
	Offset float64
	// Spread is what the judge's spread was divided by. Below 1: bunched. Above 1:
	// wider than the pool.
	Spread float64
	// Drift is the points gained (positive) or lost (negative) from the judge's first
	// grade to their last.
	Drift float64
}

// Calibration is the calibrated scores, by evaluation id, and the judges they came
// from, challenge by challenge and judge by judge.
type Calibration struct {
	Adjusted map[string]float64
	Judges   []JudgeCalibration
}

type graded struct {
	id, judgeID, challengeID string
	at                       int64
	score                    float64
}

func mean(values []float64) float64 {
	sum := 0.0
	for _, value := range values {
		sum += value
	}
	return sum / float64(len(values))
}

func populationSd(values []float64) float64 {
	centre := mean(values)
	sum := 0.0
	for _, value := range values {
		sum += (value - centre) * (value - centre)
	}
	return math.Sqrt(sum / float64(len(values)))
}

func shrink(n, k int) float64 { return float64(n) / float64(n+k) }

// runs splits a sorted slice into runs that share key.
func runs[T any](items []T, key func(T) string) [][]T {
	var out [][]T
	for i := 0; i < len(items); {
		j := i + 1
		for j < len(items) && key(items[j]) == key(items[i]) {
			j++
		}
		out = append(out, items[i:j])
		i = j
	}
	return out
}

// Calibrate gives every evaluation that holds every rating a calibrated score, and
// says what it learned about each judge. Evaluations short of a rating, and ones with
// no ratings at all, are left out of both. The result does not depend on the order of
// the input.
func Calibrate(evaluations []Evaluation) Calibration {
	var all []graded
	for _, evaluation := range evaluations {
		if !evaluation.RatingsComplete {
			continue
		}
		score := EvaluationScore(evaluation.Ratings)
		if score == nil {
			continue
		}
		all = append(all, graded{evaluation.ID, evaluation.JudgeID, evaluation.ChallengeID, evaluation.SubmittedAt.UnixMilli(), *score})
	}

	// One canonical order, so the sums below add up the same way whatever order the
	// caller listed the evaluations in.
	slices.SortStableFunc(all, func(a, b graded) int {
		if c := strings.Compare(a.challengeID, b.challengeID); c != 0 {
			return c
		}
		if c := strings.Compare(a.judgeID, b.judgeID); c != 0 {
			return c
		}
		if a.at != b.at {
			if a.at < b.at {
				return -1
			}
			return 1
		}
		return strings.Compare(a.id, b.id)
	})

	calibration := Calibration{Adjusted: map[string]float64{}, Judges: []JudgeCalibration{}}
	for _, pool := range runs(all, func(g graded) string { return g.challengeID }) {
		poolScores := make([]float64, len(pool))
		for i, g := range pool {
			poolScores[i] = g.score
		}
		mu := mean(poolScores)

		type judgeGrades struct {
			grades    []graded
			slope     float64
			detrended []float64
		}
		var byJudge []judgeGrades
		for _, grades := range runs(pool, func(g graded) string { return g.judgeID }) {
			n := len(grades)
			scores := make([]float64, n)
			for i, g := range grades {
				scores[i] = g.score
			}
			centre := float64(n-1) / 2

			// Least-squares slope of score on the centred order index.
			slope := 0.0
			if n >= MinDriftGrades {
				average := mean(scores)
				along, across := 0.0, 0.0
				for index, score := range scores {
					along += (float64(index) - centre) * (score - average)
					across += (float64(index) - centre) * (float64(index) - centre)
				}
				slope = along / across * shrink(n, KD)
			}
			detrended := make([]float64, n)
			for index, score := range scores {
				detrended[index] = score - slope*(float64(index)-centre)
			}
			byJudge = append(byJudge, judgeGrades{grades, slope, detrended})
		}

		// What a judge's spread is measured against: the pool's spread once each
		// judge's own mean is taken out. The plain spread of the pool also holds the
		// gaps between judges' means, so beside a lenient judge a strict one with an
		// ordinary spread would look bunched, and both would be stretched. A judge
		// with one grade has no spread of their own and is left out.
		squares, counted := 0.0, 0
		for _, j := range byJudge {
			if len(j.detrended) < 2 {
				continue
			}
			centre := mean(j.detrended)
			for _, value := range j.detrended {
				squares += (value - centre) * (value - centre)
			}
			counted += len(j.detrended)
		}
		sd := 0.0
		if counted > 0 {
			sd = math.Sqrt(squares / float64(counted))
		}

		for _, j := range byJudge {
			n := len(j.grades)
			offset := shrink(n, KA) * (mean(j.detrended) - mu)

			// A judge who gave every project the same score has a spread of 0, which
			// would be a divisor near 0 below. The clamp stops the divisor at 0.5
			// (reached once they have 6 or more grades; with fewer, the shrink keeps it
			// higher), so what is left of their score after the offset is at most
			// doubled. Every project they graded lands on the same value, inside 1 to 5:
			// they said nothing about which project was better.
			spread := 1.0
			if n >= 2 && sd > flat {
				spread = min(max(1+shrink(n, KB)*(populationSd(j.detrended)/sd-1), minSpread), maxSpread)
			}

			for index, grade := range j.grades {
				calibration.Adjusted[grade.id] = min(max(mu+(j.detrended[index]-mu-offset)/spread, minRating), maxRating)
			}
			calibration.Judges = append(calibration.Judges, JudgeCalibration{
				JudgeID: j.grades[0].judgeID, ChallengeID: j.grades[0].challengeID,
				Evaluations: n, Offset: offset, Spread: spread, Drift: j.slope * float64(n-1),
			})
		}
	}
	return calibration
}
