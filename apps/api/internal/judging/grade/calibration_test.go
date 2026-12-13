// ports: packages/api/src/services/judging/calibration.test.ts
package grade_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"slices"
	"sort"
	"testing"
	"time"

	"github.com/DataScience-GT/query/apps/api/internal/judging/grade"
)

// near fails the test unless got is within tol of want.
func near(t *testing.T, name string, got, want, tol float64) {
	t.Helper()
	if math.IsNaN(got) || math.Abs(got-want) > tol {
		t.Errorf("%s = %v, want %v (tolerance %v)", name, got, want, tol)
	}
}

// rng is the small seeded generator (mulberry32) the calibration tests use, so every
// dataset is the same on every run, here and in TypeScript.
type rng struct{ state uint32 }

func (r *rng) uniform() float64 {
	r.state += 0x6d2b79f5
	t := r.state
	t = (t ^ (t >> 15)) * (t | 1)
	t ^= t + (t^(t>>7))*(t|61)
	return float64(t^(t>>14)) / 4294967296
}

// normal is roughly normal: the sum of four uniforms, centred and scaled to sd 1.
func (r *rng) normal() float64 {
	a, b, c, d := r.uniform(), r.uniform(), r.uniform(), r.uniform()
	return (a + b + c + d - 2) * math.Sqrt(3)
}

func shuffle[T any](r *rng, items []T) []T {
	out := append([]T(nil), items...)
	for i := len(out) - 1; i > 0; i-- {
		j := int(math.Floor(r.uniform() * float64(i+1)))
		out[i], out[j] = out[j], out[i]
	}
	return out
}

var day = time.Date(2027, 2, 6, 10, 0, 0, 0, time.UTC)

func evaluation(id, judgeID string, score float64) grade.Evaluation {
	return grade.Evaluation{
		ID: id, JudgeID: judgeID, ChallengeID: "general", EntryID: "entry-" + id,
		SubmittedAt: day, RatingsComplete: true, Ratings: []float64{score},
	}
}

func clampRating(v float64) float64 { return math.Min(5, math.Max(1, v)) }

// habit is how one judge marks: added to every score, a multiple of the distance from
// 3, points added per grade in grading order, and noise.
type habit struct {
	judgeID       string
	offset, drift float64
	spread, noise float64
}

func judge(id string, tweak ...func(*habit)) habit {
	h := habit{judgeID: id, spread: 1, noise: 0.2}
	for _, f := range tweak {
		f(&h)
	}
	return h
}

func offset(v float64) func(*habit) { return func(h *habit) { h.offset = v } }
func spread(v float64) func(*habit) { return func(h *habit) { h.spread = v } }
func drift(v float64) func(*habit)  { return func(h *habit) { h.drift = v } }
func noise(v float64) func(*habit)  { return func(h *habit) { h.noise = v } }

type poolOptions struct {
	projects    int
	judges      []habit
	seed        uint32
	challengeID string
}

// pool is a pool of projects with a known quality, dealt out at random to judges with
// known habits. It returns the evaluations and each evaluation's true quality.
func pool(o poolOptions) ([]grade.Evaluation, map[string]float64) {
	if o.challengeID == "" {
		o.challengeID = "general"
	}
	random := &rng{state: o.seed}
	quality := make([]float64, o.projects)
	for i := range quality {
		quality[i] = 1.8 + 2.4*random.uniform()
	}
	indexes := make([]int, o.projects)
	for i := range indexes {
		indexes[i] = i
	}
	order := shuffle(random, indexes)

	var evaluations []grade.Evaluation
	truth := map[string]float64{}
	for position, project := range order {
		h := o.judges[position%len(o.judges)]
		turn := position / len(o.judges)
		raw := 3 + h.spread*(quality[project]-3) + h.offset + h.drift*float64(turn) + h.noise*random.normal()
		id := fmt.Sprintf("%s-%s-%d", o.challengeID, h.judgeID, turn)
		truth[id] = quality[project]
		e := evaluation(id, h.judgeID, clampRating(raw))
		e.ChallengeID, e.EntryID = o.challengeID, fmt.Sprintf("project-%d", project)
		e.SubmittedAt = day.Add(time.Duration(turn) * time.Minute)
		evaluations = append(evaluations, e)
	}
	return evaluations, truth
}

func ranks(values []float64) []int {
	idx := make([]int, len(values))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(a, b int) bool { return values[idx[a]] < values[idx[b]] })
	out := make([]int, len(values))
	for position, i := range idx {
		out[i] = position
	}
	return out
}

// spearman is the Spearman rank correlation.
func spearman(a, b []float64) float64 {
	ra, rb := ranks(a), ranks(b)
	centre := float64(len(ra)-1) / 2
	var top, sa, sb float64
	for i := range ra {
		x, y := float64(ra[i])-centre, float64(rb[i])-centre
		top += x * y
		sa += x * x
		sb += y * y
	}
	return top / math.Sqrt(sa*sb)
}

func scoreOf(e grade.Evaluation) float64 { return *grade.EvaluationScore(e.Ratings) }

func meanOf(values []float64) float64 {
	sum := 0.0
	for _, v := range values {
		sum += v
	}
	return sum / float64(len(values))
}

func sdOf(values []float64) float64 {
	m := meanOf(values)
	sum := 0.0
	for _, v := range values {
		sum += (v - m) * (v - m)
	}
	return math.Sqrt(sum / float64(len(values)))
}

// slopeOf is the least-squares slope of the values on their position.
func slopeOf(values []float64) float64 {
	centre := float64(len(values)-1) / 2
	m := meanOf(values)
	var along, across float64
	for i, v := range values {
		along += (float64(i) - centre) * (v - m)
		across += (float64(i) - centre) * (float64(i) - centre)
	}
	return along / across
}

func scores(evals []grade.Evaluation) []float64 {
	out := make([]float64, len(evals))
	for i, e := range evals {
		out[i] = scoreOf(e)
	}
	return out
}

func adjustedOf(r grade.Calibration, evals []grade.Evaluation) []float64 {
	out := make([]float64, len(evals))
	for i, e := range evals {
		out[i] = r.Adjusted[e.ID]
	}
	return out
}

func byJudge(evals []grade.Evaluation, judgeID string) []grade.Evaluation {
	return slices.DeleteFunc(slices.Clone(evals), func(e grade.Evaluation) bool { return e.JudgeID != judgeID })
}

func findJudge(r grade.Calibration, judgeID, challengeID string) grade.JudgeCalibration {
	for _, j := range r.Judges {
		if j.JudgeID == judgeID && (challengeID == "" || j.ChallengeID == challengeID) {
			return j
		}
	}
	return grade.JudgeCalibration{JudgeID: "missing"}
}

func TestCalibrate(t *testing.T) {
	t.Parallel()
	t.Run("uses the documented pseudo-evaluation counts", func(t *testing.T) {
		if grade.KA != 3 || grade.KB != 6 || grade.KD != 150 || grade.MinDriftGrades != 20 {
			t.Error("constants moved")
		}
	})

	t.Run("returns nothing for no evaluations", func(t *testing.T) {
		result := grade.Calibrate(nil)
		if len(result.Adjusted) != 0 || len(result.Judges) != 0 {
			t.Errorf("got %+v", result)
		}
	})

	t.Run("leaves one evaluation as it is", func(t *testing.T) {
		result := grade.Calibrate([]grade.Evaluation{evaluation("only", "judge", 4.25)})
		near(t, "adjusted", result.Adjusted["only"], 4.25, 1e-10)
		want := grade.JudgeCalibration{JudgeID: "judge", ChallengeID: "general", Evaluations: 1, Spread: 1}
		if len(result.Judges) != 1 || result.Judges[0] != want {
			t.Errorf("got %+v, want %+v", result.Judges, want)
		}
	})

	t.Run("scores an evaluation as the mean of its ratings", func(t *testing.T) {
		e := evaluation("a", "judge", 0)
		e.Ratings = []float64{4, 5, 3, 4}
		near(t, "adjusted", grade.Calibrate([]grade.Evaluation{e}).Adjusted["a"], 4, 1e-10)
	})

	t.Run("ignores evaluations short of a rating and ones with no ratings", func(t *testing.T) {
		short := evaluation("short", "judge", 1)
		short.RatingsComplete = false
		blank := evaluation("blank", "judge", 0)
		blank.Ratings = nil
		result := grade.Calibrate([]grade.Evaluation{evaluation("done", "judge", 4), short, blank})
		if keys := slices.Collect(maps.Keys(result.Adjusted)); !slices.Equal(keys, []string{"done"}) {
			t.Errorf("adjusted %v", keys)
		}
		if len(result.Judges) != 1 || result.Judges[0].Evaluations != 1 {
			t.Errorf("judges %+v", result.Judges)
		}
	})

	t.Run("does not correct the offset of the only judge in a pool", func(t *testing.T) {
		evals, _ := pool(poolOptions{projects: 30, judges: []habit{judge("alone", offset(0.9))}, seed: 5})
		result := grade.Calibrate(evals)
		// Nobody to compare them with: no offset and no spread.
		near(t, "offset", result.Judges[0].Offset, 0, 1e-10)
		near(t, "spread", result.Judges[0].Spread, 1, 1e-10)
		for _, e := range evals {
			near(t, e.ID, result.Adjusted[e.ID], scoreOf(e), 0.5)
		}
	})

	t.Run("matches the model on a small pool worked by hand", func(t *testing.T) {
		// Pool scores 2, 4, 4, 5: mu = 3.75. Taking each judge's mean out leaves
		// -1, 1 and -0.5, 0.5, so the sd a judge is measured against is sqrt(2.5 / 4),
		// not the plain pool sd of sqrt(1.1875).
		mu := 3.75
		sd := math.Sqrt(2.5 / 4)
		// Judge a has 2 and 4: n = 2, so no drift. Mean 3, population sd 1.
		offset := 2.0 / (2 + grade.KA) * (3 - mu)
		spread := 1 + 2.0/(2+grade.KB)*(1/sd-1)
		a1, a2 := evaluation("a1", "a", 2), evaluation("a2", "a", 4)
		a2.SubmittedAt = day.Add(time.Minute)
		b1, b2 := evaluation("b1", "b", 4), evaluation("b2", "b", 5)
		b2.SubmittedAt = day.Add(time.Minute)
		result := grade.Calibrate([]grade.Evaluation{a1, a2, b1, b2})
		near(t, "a1", result.Adjusted["a1"], mu+(2-mu-offset)/spread, 1e-10)
		near(t, "a2", result.Adjusted["a2"], mu+(4-mu-offset)/spread, 1e-10)
		a := findJudge(result, "a", "")
		near(t, "offset", a.Offset, offset, 1e-10)
		near(t, "spread", a.Spread, spread, 1e-10)
		if a.Drift != 0 {
			t.Errorf("drift %v", a.Drift)
		}
	})

	t.Run("strict and lenient judges", func(t *testing.T) {
		evals, truth := pool(poolOptions{projects: 80, judges: []habit{judge("strict", offset(-0.8)), judge("lenient", offset(0.8))}, seed: 11})
		result := grade.Calibrate(evals)
		quality := make([]float64, len(evals))
		for i, e := range evals {
			quality[i] = truth[e.ID]
		}

		raw := spearman(quality, scores(evals))
		adjusted := spearman(quality, adjustedOf(result, evals))
		if !(raw < 0.65 && adjusted > 0.9 && adjusted-raw > 0.25) {
			t.Errorf("rank correlation: raw %.3f, adjusted %.3f", raw, adjusted)
		}

		moves := make([]float64, len(evals))
		for i, e := range evals {
			moves[i] = math.Abs(result.Adjusted[e.ID] - scoreOf(e))
		}
		if average := meanOf(moves); average <= 0.6 || average >= 1 {
			t.Errorf("average move %.3f should be roughly the size of the bias", average)
		}

		strict, lenient := findJudge(result, "strict", ""), findJudge(result, "lenient", "")
		if !(strict.Offset < -0.5 && lenient.Offset > 0.5 && strict.Evaluations == 40) {
			t.Errorf("strict %+v, lenient %+v", strict, lenient)
		}

		// Both mark with an ordinary spread. The pool's plain spread also holds the gap
		// between their means; measured against that, both would look bunched and every
		// score would be stretched.
		for _, j := range result.Judges {
			if j.Spread <= 0.9 || j.Spread >= 1.1 {
				t.Errorf("%s spread %.3f", j.JudgeID, j.Spread)
			}
		}
		if sdOf(adjustedOf(result, evals)) >= sdOf(quality)*1.15 {
			t.Error("scores were stretched")
		}

		// The two judges' average scores come together.
		mean := func(judgeID string, adjusted bool) float64 {
			mine := byJudge(evals, judgeID)
			if adjusted {
				return meanOf(adjustedOf(result, mine))
			}
			return meanOf(scores(mine))
		}
		if mean("lenient", false)-mean("strict", false) <= 1.3 || math.Abs(mean("lenient", true)-mean("strict", true)) >= 0.2 {
			t.Error("judges' averages did not come together")
		}
	})

	t.Run("a bunched judge", func(t *testing.T) {
		evals, _ := pool(poolOptions{projects: 80, judges: []habit{judge("bunched", spread(0.3)), judge("normal")}, seed: 23})
		result := grade.Calibrate(evals)

		// Is stretched toward the pool's spread.
		bunched := byJudge(evals, "bunched")
		before, after := sdOf(scores(bunched)), sdOf(adjustedOf(result, bunched))
		if findJudge(result, "bunched", "").Spread >= 0.7 || after <= before*1.4 {
			t.Errorf("bunched sd %.3f -> %.3f, spread %.3f", before, after, findJudge(result, "bunched", "").Spread)
		}

		// Leaves the normal judge's spread close to where it was.
		normal := byJudge(evals, "normal")
		before, after = sdOf(scores(normal)), sdOf(adjustedOf(result, normal))
		if math.Abs(after-before) >= before*0.3 {
			t.Errorf("normal sd %.3f -> %.3f", before, after)
		}
	})

	t.Run("a drifting judge", func(t *testing.T) {
		evals, _ := pool(poolOptions{projects: 90, judges: []habit{judge("tiring", drift(-0.05)), judge("steady")}, seed: 31})
		result := grade.Calibrate(evals)
		mine := byJudge(evals, "tiring")
		slices.SortStableFunc(mine, func(a, b grade.Evaluation) int { return a.SubmittedAt.Compare(b.SubmittedAt) })
		grades := len(mine)
		// What shrink leaves of a fitted trend with this many grades.
		trusted := float64(grades) / float64(grades+grade.KD)

		// Is detrended in grading order, by the shrunk trend.
		before, after := slopeOf(scores(mine)), slopeOf(adjustedOf(result, mine))
		if !(before < -0.04 && math.Abs(after) < math.Abs(before) && after*before > 0) {
			t.Errorf("slope %.4f -> %.4f", before, after)
		}
		// Only the trusted share of the trend is taken out (spread and offset rescale
		// what is left, so this is not exact).
		if math.Abs(after) <= math.Abs(before)*(1-trusted)*0.7 {
			t.Errorf("too much of the trend was taken out: %.4f -> %.4f", before, after)
		}

		// Reports a drift that is negative for a judge who got harsher: the fitted
		// drift over the whole day, times the share trusted.
		tiring, steady := findJudge(result, "tiring", ""), findJudge(result, "steady", "")
		near(t, "drift", tiring.Drift, slopeOf(scores(mine))*float64(grades-1)*trusted, 1e-9)
		if tiring.Drift >= -0.3 || math.Abs(steady.Drift) >= 0.3 {
			t.Errorf("tiring %.3f, steady %.3f", tiring.Drift, steady.Drift)
		}
	})

	t.Run("breaks a tie in submission time by id when ordering a judge's grades", func(t *testing.T) {
		// Twenty grades at one instant, so the ids alone say which came first.
		id := func(n int) string { return fmt.Sprintf("g%02d", n) }
		driftFor := func(idOf func(int) string) float64 {
			evals := make([]grade.Evaluation, grade.MinDriftGrades)
			for position := range evals {
				evals[position] = evaluation(idOf(position), "judge", 1+4*float64(position)/float64(grade.MinDriftGrades-1))
			}
			return grade.Calibrate(evals).Judges[0].Drift
		}
		climbing := driftFor(id)
		falling := driftFor(func(p int) string { return id(grade.MinDriftGrades - 1 - p) })
		if climbing <= 0 || falling >= 0 {
			t.Errorf("climbing %v, falling %v", climbing, falling)
		}
	})

	t.Run("barely corrects a judge with a single grade", func(t *testing.T) {
		evals, _ := pool(poolOptions{projects: 40, judges: []habit{judge("a"), judge("b", offset(0.3))}, seed: 41})
		once := evaluation("once", "visitor", 4.9)
		all := append(slices.Clone(evals), once)
		result := grade.Calibrate(all)
		visitor := findJudge(result, "visitor", "")
		if visitor.Evaluations != 1 || visitor.Spread != 1 || visitor.Drift != 0 {
			t.Errorf("visitor %+v", visitor)
		}

		// One grade is mostly the project, not the judge: the pull toward the pool is
		// 1 / (1 + KA) of the distance, a quarter.
		mu := meanOf(scores(all))
		near(t, "offset", visitor.Offset, (4.9-mu)/(1+grade.KA), 1e-10)
		if moved := math.Abs(4.9 - result.Adjusted["once"]); moved >= math.Abs(4.9-mu)*0.3 {
			t.Errorf("moved %.3f", moved)
		}
	})

	t.Run("leaves unbiased judges almost where they were", func(t *testing.T) {
		evals, _ := pool(poolOptions{projects: 90, judges: []habit{judge("a"), judge("b"), judge("c")}, seed: 53})
		result := grade.Calibrate(evals)
		moves := make([]float64, len(evals))
		for i, e := range evals {
			moves[i] = math.Abs(result.Adjusted[e.ID] - scoreOf(e))
		}
		// Chance alone gives each judge's thirty projects a slightly different mean, so
		// some movement is expected; a biased judge moves several times as far.
		if meanOf(moves) >= 0.2 || slices.Max(moves) >= 0.6 {
			t.Errorf("moves: mean %.3f, max %.3f", meanOf(moves), slices.Max(moves))
		}
		if spearman(scores(evals), adjustedOf(result, evals)) <= 0.95 {
			t.Error("order changed")
		}
		for _, j := range result.Judges {
			if math.Abs(j.Offset) >= 0.2 || j.Spread <= 0.8 || j.Spread >= 1.25 {
				t.Errorf("%+v", j)
			}
		}
	})

	t.Run("pools", func(t *testing.T) {
		table, _ := pool(poolOptions{projects: 40, judges: []habit{judge("t1"), judge("t2", offset(0.5))}, seed: 61, challengeID: "general"})
		// A sponsor whose guests are harsh, and one guest who also judges at the tables.
		sponsor, _ := pool(poolOptions{projects: 20, judges: []habit{judge("g1", offset(-1)), judge("t1", offset(-1))}, seed: 67, challengeID: "sponsor"})

		t.Run("never mix: a pool calibrates the same alone or beside another", func(t *testing.T) {
			together := grade.Calibrate(append(slices.Clone(table), sponsor...))
			for _, alone := range [][]grade.Evaluation{table, sponsor} {
				aloneResult := grade.Calibrate(alone)
				for _, e := range alone {
					if together.Adjusted[e.ID] != aloneResult.Adjusted[e.ID] {
						t.Fatalf("%s: %v beside the other pool, %v alone", e.ID, together.Adjusted[e.ID], aloneResult.Adjusted[e.ID])
					}
				}
			}
		})

		t.Run("give a judge in two challenges separate parameters in each", func(t *testing.T) {
			together := grade.Calibrate(append(slices.Clone(table), sponsor...))
			general, other := findJudge(together, "t1", "general"), findJudge(together, "t1", "sponsor")
			if general.ChallengeID != "general" || other.ChallengeID != "sponsor" || general.Evaluations != 20 || other.Evaluations != 10 {
				t.Fatalf("general %+v, sponsor %+v", general, other)
			}
			// Stricter than the lenient t2 at the tables; as harsh as the sponsor's own
			// guest, so near level there (ten grades each leave some chance in it).
			if general.Offset >= -0.1 || math.Abs(other.Offset) >= 0.25 || other.Offset-general.Offset <= 0.2 {
				t.Errorf("general offset %.3f, sponsor offset %.3f", general.Offset, other.Offset)
			}
		})
	})

	t.Run("keeps every output between 1 and 5", func(t *testing.T) {
		random := &rng{state: 71}
		var extreme []grade.Evaluation
		for i := range 60 {
			// A judge who only ever gives 5s next to one who only gives 1s and 2s, and
			// one who swings between the ends.
			judgeID := []string{"high", "low", "swing"}[i%3]
			score := 5.0
			switch judgeID {
			case "low":
				score = 1 + math.Floor(random.uniform()*2)
			case "swing":
				if random.uniform() < 0.5 {
					score = 1
				}
			}
			e := evaluation(fmt.Sprintf("x-%d", i), judgeID, score)
			e.SubmittedAt = day.Add(time.Duration(i) * time.Minute)
			extreme = append(extreme, e)
		}
		result := grade.Calibrate(extreme)
		if len(result.Adjusted) != 60 {
			t.Errorf("%d adjusted", len(result.Adjusted))
		}
		for id, v := range result.Adjusted {
			if v < 1 || v > 5 {
				t.Errorf("%s = %v", id, v)
			}
		}
		for _, j := range result.Judges {
			if j.Spread < 0.5 || j.Spread > 2 {
				t.Errorf("%s spread %v", j.JudgeID, j.Spread)
			}
		}
	})

	t.Run("a judge who gives every project the same score", func(t *testing.T) {
		evals, _ := pool(poolOptions{projects: 40, judges: []habit{judge("varied"), judge("flat", spread(0), noise(0))}, seed: 83})
		flat := byJudge(evals, "flat")
		result := grade.Calibrate(evals)

		// Is clamped at a spread of 0.5 and given one sane score throughout.
		distinct := map[float64]bool{}
		for _, e := range flat {
			distinct[scoreOf(e)] = true
		}
		j := findJudge(result, "flat", "")
		if len(distinct) != 1 || j.Spread != 0.5 {
			t.Errorf("%d distinct scores, spread %v", len(distinct), j.Spread)
		}
		near(t, "drift", j.Drift, 0, 1e-10)
		first := result.Adjusted[flat[0].ID]
		for _, e := range flat {
			v := result.Adjusted[e.ID]
			if math.IsNaN(v) || v < 1 || v > 5 {
				t.Errorf("%s = %v", e.ID, v)
			}
			near(t, e.ID, v, first, 1e-10)
		}

		// Does not disturb the other judge.
		for _, e := range byJudge(evals, "varied") {
			v := result.Adjusted[e.ID]
			if math.IsNaN(v) || math.Abs(v-scoreOf(e)) >= 0.5 {
				t.Errorf("%s = %v, was %v", e.ID, v, scoreOf(e))
			}
		}
	})

	t.Run("copes with a pool where every score is the same", func(t *testing.T) {
		var evals []grade.Evaluation
		for i, id := range []string{"a", "b", "c", "d"} {
			e := evaluation(id, []string{"y", "x"}[i%2], 3.5)
			e.SubmittedAt = day.Add(time.Duration(i) * time.Minute)
			evals = append(evals, e)
		}
		result := grade.Calibrate(evals)
		for _, v := range result.Adjusted {
			near(t, "adjusted", v, 3.5, 1e-10)
		}
		for _, j := range result.Judges {
			if j.Spread != 1 {
				t.Errorf("spread %v", j.Spread)
			}
			near(t, "offset", j.Offset, 0, 1e-10)
		}
	})

	t.Run("handles projects with several evaluations, as older data has", func(t *testing.T) {
		evals, _ := pool(poolOptions{projects: 30, judges: []habit{judge("a", offset(-0.6)), judge("b", offset(0.6)), judge("c")}, seed: 97})
		// Every judge also graded the first ten projects.
		all := slices.Clone(evals)
		for _, first := range evals[:10] {
			for _, judgeID := range []string{"a", "b", "c"} {
				if judgeID == first.JudgeID {
					continue
				}
				again := evaluation("again-"+first.ID+"-"+judgeID, judgeID, scoreOf(first))
				again.EntryID, again.SubmittedAt = first.EntryID, day.Add(time.Hour)
				all = append(all, again)
			}
		}
		result := grade.Calibrate(all)
		entries := map[string]bool{}
		for _, e := range all {
			entries[e.EntryID] = true
		}
		if len(result.Adjusted) != len(all) || len(entries) != 30 {
			t.Errorf("%d adjusted of %d, %d entries", len(result.Adjusted), len(all), len(entries))
		}
		for id, v := range result.Adjusted {
			if v < 1 || v > 5 {
				t.Errorf("%s = %v", id, v)
			}
		}
	})

	t.Run("gives the same answer whatever order the evaluations come in", func(t *testing.T) {
		evals, _ := pool(poolOptions{projects: 60, judges: []habit{judge("strict", offset(-0.7), drift(-0.03)), judge("lenient", offset(0.7), spread(0.6)), judge("plain")}, seed: 101})
		other, _ := pool(poolOptions{projects: 20, judges: []habit{judge("plain", offset(0.4)), judge("guest")}, seed: 103, challengeID: "sponsor"})
		all := append(slices.Clone(evals), other...)

		forward := grade.Calibrate(all)
		reversed := grade.Calibrate(func() []grade.Evaluation { r := slices.Clone(all); slices.Reverse(r); return r }())
		shuffled := grade.Calibrate(shuffle(&rng{state: 7}, all))
		for _, result := range []grade.Calibration{shuffled, reversed} {
			if !slices.Equal(result.Judges, forward.Judges) || !maps.Equal(result.Adjusted, forward.Adjusted) {
				t.Error("the answer depends on the input order")
			}
		}
	})

	t.Run("does not change its input", func(t *testing.T) {
		evals, _ := pool(poolOptions{projects: 12, judges: []habit{judge("a"), judge("b")}, seed: 107})
		before, _ := json.Marshal(evals)
		grade.Calibrate(evals)
		if after, _ := json.Marshal(evals); string(after) != string(before) {
			t.Error("input changed")
		}
	})
}

// day builds simulated days: pools of 80 judges who each grade grades projects in
// turn, three pools per size, so every number is over 240 judges and the same on every
// run. Project quality varies by about 0.7 of a point and a judge adds 0.2 of noise.
// reported is the drift Calibrate removes from each judge; raw is the unshrunk
// least-squares drift from first grade to last, taken from the same scores.
func simulatedDay(grades int, driftTotal float64) (reported, raw []float64) {
	for _, seed := range []uint32{1, 2, 3} {
		judges := make([]habit, 80)
		for i := range judges {
			judges[i] = judge(fmt.Sprintf("j%d", i), drift(driftTotal/float64(grades-1)))
		}
		evals, _ := pool(poolOptions{projects: 80 * grades, judges: judges, seed: uint32(1000*grades) + seed}) //nolint:gosec // G115: small seeds
		slices.SortStableFunc(evals, func(a, b grade.Evaluation) int { return a.SubmittedAt.Compare(b.SubmittedAt) })
		perJudge := map[string][]float64{}
		for _, e := range evals {
			perJudge[e.JudgeID] = append(perJudge[e.JudgeID], scoreOf(e))
		}
		for _, j := range grade.Calibrate(evals).Judges {
			reported = append(reported, j.Drift)
			raw = append(raw, slopeOf(perJudge[j.JudgeID])*float64(grades-1))
		}
	}
	return reported, raw
}

func TestDriftTuning(t *testing.T) {
	t.Parallel()
	// From the shortest day that is fitted to the longest there is.
	for _, grades := range []int{grade.MinDriftGrades, 30, 45, 60, 100} {
		t.Run(fmt.Sprintf("invents under 0.1 of a point of drift for a judge with none, at %d grades", grades), func(t *testing.T) {
			reported, raw := simulatedDay(grades, 0)
			if sd := sdOf(reported); sd >= 0.1 {
				t.Errorf("sd of invented drift %.3f", sd)
			}
			// The same judges under the old KD = 10, which the review measured at about 0.33.
			old := make([]float64, len(raw))
			for i, d := range raw {
				old[i] = d * float64(grades) / float64(grades+10)
			}
			if sd := sdOf(old); sd <= 0.2 {
				t.Errorf("sd under the old weight %.3f", sd)
			}
		})

		t.Run(fmt.Sprintf("takes out the share n / (n + KD) of a real drift, at %d grades", grades), func(t *testing.T) {
			for _, real := range []float64{0.5, 1} {
				reported, raw := simulatedDay(grades, real)
				// The fit itself is unbiased: the raw drifts average the real one.
				if math.Abs(meanOf(raw)-real) >= 0.1 {
					t.Errorf("raw drifts average %.3f for %.1f", meanOf(raw), real)
				}
				removed := meanOf(reported) / real
				if want := float64(grades) / float64(grades+grade.KD); math.Abs(removed-want) >= 0.07 {
					t.Errorf("removed %.3f of a drift of %.1f, want %.3f", removed, real, want)
				}
			}
		})
	}

	t.Run("does not fit a drift below the fewest grades", func(t *testing.T) {
		grades := grade.MinDriftGrades - 1
		judges := make([]habit, 20)
		for i := range judges {
			judges[i] = judge(fmt.Sprintf("j%d", i), drift(-3/float64(grades-1)))
		}
		evals, _ := pool(poolOptions{projects: 20 * grades, judges: judges, seed: 7})
		result := grade.Calibrate(evals)
		for _, j := range result.Judges {
			if j.Drift != 0 {
				t.Fatalf("%s drift %v", j.JudgeID, j.Drift)
			}
		}
		// Nothing detrended: with one habit shared by every judge, the offset and spread
		// are the only other corrections, and they are about 0 here.
		moved := make([]float64, len(evals))
		for i, e := range evals {
			moved[i] = math.Abs(result.Adjusted[e.ID] - scoreOf(e))
		}
		if meanOf(moved) >= 0.25 {
			t.Errorf("moved %.3f", meanOf(moved))
		}
	})
}

func goldenPools() map[string][]grade.Evaluation {
	pools := map[string]poolOptions{
		"strictLenient": {projects: 80, judges: []habit{judge("strict", offset(-0.8)), judge("lenient", offset(0.8))}, seed: 11},
		"bunched":       {projects: 80, judges: []habit{judge("bunched", spread(0.3)), judge("normal")}, seed: 23},
		"drifting":      {projects: 90, judges: []habit{judge("tiring", drift(-0.05)), judge("steady")}, seed: 31},
		"flat":          {projects: 40, judges: []habit{judge("varied"), judge("flat", spread(0), noise(0))}, seed: 83},
	}
	out := map[string][]grade.Evaluation{}
	for name, o := range pools {
		out[name], _ = pool(o)
	}
	table, _ := pool(poolOptions{projects: 60, judges: []habit{judge("strict", offset(-0.7), drift(-0.03)), judge("lenient", offset(0.7), spread(0.6)), judge("plain")}, seed: 101})
	sponsor, _ := pool(poolOptions{projects: 20, judges: []habit{judge("plain", offset(0.4)), judge("guest")}, seed: 103, challengeID: "sponsor"})
	out["twoPools"] = append(table, sponsor...)
	judges := make([]habit, 12)
	for i := range judges {
		judges[i] = judge(fmt.Sprintf("j%d", i), drift(0.5/24))
	}
	out["longDay"], _ = pool(poolOptions{projects: 12 * 25, judges: judges, seed: 1000*25 + 1})
	return out
}

func TestCalibrateMatchesTheTypeScript(t *testing.T) {
	t.Parallel()
	for name, evals := range goldenPools() {
		t.Run(name, func(t *testing.T) {
			want := golden.Calibrate[name]
			got := grade.Calibrate(evals)
			if len(got.Adjusted) != len(want.Adjusted) || len(got.Judges) != len(want.Judges) {
				t.Fatalf("%d adjusted and %d judges, want %d and %d", len(got.Adjusted), len(got.Judges), len(want.Adjusted), len(want.Judges))
			}
			for id, v := range want.Adjusted {
				near(t, id, got.Adjusted[id], v, 1e-12)
			}
			for i, j := range want.Judges {
				g := got.Judges[i]
				if g.JudgeID != j.JudgeID || g.ChallengeID != j.ChallengeID || g.Evaluations != j.Evaluations {
					t.Fatalf("judge %d: %+v, want %+v", i, g, j)
				}
				near(t, j.JudgeID+" offset", g.Offset, j.Offset, 1e-12)
				near(t, j.JudgeID+" spread", g.Spread, j.Spread, 1e-12)
				near(t, j.JudgeID+" drift", g.Drift, j.Drift, 1e-12)
			}
		})
	}
}
