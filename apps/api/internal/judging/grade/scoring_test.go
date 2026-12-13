// ports: packages/api/src/services/judging/scoring.test.ts
// ports: packages/api/src/services/judging/scoring-sql.test.ts (the rule; its SQL is checked in ratingssql_test.go)
package grade_test

import (
	"math"
	"strconv"
	"testing"

	"github.com/DataScience-GT/query/apps/api/internal/judging/grade"
)

func scoreIs(t *testing.T, name string, got grade.ScoreSummary, want *float64, count int) {
	t.Helper()
	switch {
	case want == nil && got.Score != nil, want != nil && got.Score == nil, want != nil && *got.Score != *want, got.Count != count:
		t.Errorf("%s: got %v of %d, want %v of %d", name, deref(got.Score), got.Count, deref(want), count)
	}
}

func deref(p *float64) any {
	if p == nil {
		return nil
	}
	return *p
}

func TestMeanOrNil(t *testing.T) {
	t.Parallel()
	if grade.MeanOrNil(nil) != nil {
		t.Error("nil for no values")
	}
	if *grade.MeanOrNil([]float64{4}) != 4 || *grade.MeanOrNil([]float64{1, 2, 3, 4}) != 2.5 {
		t.Error("the arithmetic mean")
	}
}

func TestHasEveryRating(t *testing.T) {
	t.Parallel()
	// Whether the evaluation rated every rating item.
	for _, c := range []struct {
		ratings, items int
		want           bool
	}{{3, 3, true}, {2, 3, false}, {0, 3, false}, {4, 4, true}, {0, 0, true}} {
		if got := grade.HasEveryRating(c.ratings, c.items); got != c.want {
			t.Errorf("HasEveryRating(%d, %d) = %v", c.ratings, c.items, got)
		}
	}
}

func TestEvaluationScore(t *testing.T) {
	t.Parallel()
	if *grade.EvaluationScore([]float64{5, 4, 3}) != 4 || *grade.EvaluationScore([]float64{1, 2}) != 1.5 {
		t.Error("the mean of the ratings")
	}
	if grade.EvaluationScore(nil) != nil {
		t.Error("nil with no ratings")
	}
}

func scored(challenge string, complete bool, ratings ...float64) grade.Scored {
	return grade.Scored{ChallengeID: challenge, RatingsComplete: complete, Ratings: ratings}
}

var scoredEvals = []grade.Scored{
	scored("general", true, 5, 5, 5), // 5
	scored("general", true, 3, 3, 3), // 3
	scored("general", false, 1, 1),   // short of a rating: ignored
	scored("mongo", true, 4, 2),      // 3
	scored("mongo", true),            // no score
}

func TestScopedScore(t *testing.T) {
	t.Parallel()
	scoreIs(t, "general", grade.ScopedScore(scoredEvals, "general"), ptr(4.0), 2)
	scoreIs(t, "mongo", grade.ScopedScore(scoredEvals, "mongo"), ptr(3.0), 1)
	scoreIs(t, "other", grade.ScopedScore(scoredEvals, "other"), nil, 0)
	scoreIs(t, "short of a rating", grade.ScopedScore([]grade.Scored{scored("general", false, 5)}, "general"), nil, 0)
}

func TestOverallScore(t *testing.T) {
	t.Parallel()
	// Weighs every counted evaluation the same, across challenges: (5 + 3 + 3) / 3.
	scoreIs(t, "overall", grade.OverallScore(scoredEvals), ptr(11.0/3), 3)
	scoreIs(t, "none", grade.OverallScore(nil), nil, 0)
}

func TestWhichEvaluationsCount(t *testing.T) {
	t.Parallel()
	// One with every rating counts, though a written response is missing: an
	// auto-submit at the hard end is not complete in the database, but all its
	// ratings are there.
	scoreIs(t, "every rating", grade.OverallScore([]grade.Scored{scored("general", true, 4, 2)}), ptr(3.0), 1)
	// One short of a rating is left out, even if it was submitted whole.
	scoreIs(t, "short", grade.OverallScore([]grade.Scored{scored("general", false, 4, 2)}), nil, 0)
}

func TestAnAdjustedScore(t *testing.T) {
	t.Parallel()
	adjusted := []grade.Scored{
		{ChallengeID: "general", RatingsComplete: true, Ratings: []float64{5, 5}, Adjusted: ptr(4.0)},
		{ChallengeID: "general", RatingsComplete: true, Ratings: []float64{3, 3}, Adjusted: ptr(3.5)},
		// No adjusted score: the mean of its ratings counts.
		scored("general", true, 2, 4),
		// Short of a rating is still left out, adjusted or not.
		{ChallengeID: "general", RatingsComplete: false, Ratings: []float64{1}, Adjusted: ptr(1.0)},
	}
	// Counts in place of the mean of the ratings: (4 + 3.5 + 3) / 3.
	scoreIs(t, "scoped", grade.ScopedScore(adjusted, "general"), ptr(3.5), 3)
	scoreIs(t, "overall", grade.OverallScore(adjusted), ptr(3.5), 3)

	// Leaves evaluations without one on the raw mean: (5 + 3 + 3) / 3.
	raw := []grade.Scored{scored("general", true, 5, 5), scored("general", true, 3, 3), scored("general", true, 2, 4), scored("general", false, 1)}
	scoreIs(t, "raw", grade.OverallScore(raw), ptr(11.0/3), 3)
}

type row struct {
	id    string
	score *float64
	title string
}

func rankIDs(rows []row) [][2]any {
	var out [][2]any
	for _, r := range grade.RankByScore(rows, func(r row) *float64 { return r.score }) {
		out = append(out, [2]any{r.Row.id, r.Rank})
	}
	return out
}

func TestRankByScore(t *testing.T) {
	t.Parallel()
	check := func(name string, rows []row, want [][2]any) {
		t.Helper()
		got := rankIDs(rows)
		if len(got) != len(want) {
			t.Errorf("%s: got %v", name, got)
			return
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("%s: got %v, want %v", name, got, want)
				return
			}
		}
	}

	check("ranks highest first", []row{{"a", ptr(3.0), ""}, {"b", ptr(4.5), ""}, {"c", ptr(1.0), ""}},
		[][2]any{{"b", 1}, {"a", 2}, {"c", 3}})
	check("gives ties the same rank and skips the next", []row{{"a", ptr(4.0), ""}, {"b", ptr(5.0), ""}, {"c", ptr(4.0), ""}, {"d", ptr(2.0), ""}},
		[][2]any{{"b", 1}, {"a", 2}, {"c", 2}, {"d", 4}})
	// Ties scores that round to the same hundredth.
	check("ties scores that round to the same hundredth", []row{{"a", ptr(10.0 / 3), ""}, {"b", ptr((3+3+4)/3.0 + 1e-12), ""}},
		[][2]any{{"a", 1}, {"b", 1}})
	check("puts rows without a score last, sharing a rank", []row{{"a", nil, ""}, {"b", ptr(2.0), ""}, {"c", nil, ""}, {"d", ptr(3.0), ""}},
		[][2]any{{"d", 1}, {"b", 2}, {"a", 3}, {"c", 3}})

	rows := []row{{"a", ptr(1.0), "Alpha"}, {"b", ptr(2.0), "Beta"}}
	ranked := grade.RankByScore(rows, func(r row) *float64 { return r.score })
	if ranked[0].Row.title != "Beta" || ranked[0].Rank != 1 || rows[0].id != "a" {
		t.Errorf("keeps the other fields and does not touch the input: %+v, %+v", ranked, rows)
	}
	if len(grade.RankByScore(nil, func(r row) *float64 { return r.score })) != 0 {
		t.Error("nothing to rank")
	}
}

func TestRoundScore(t *testing.T) {
	t.Parallel()
	// Writes two decimal places for numeric(4,2), the way toFixed(2) did, including
	// where it rounds an exact tie up.
	for _, c := range golden.FormatScore {
		if got := grade.RoundScore(c.Score); got != mustParse(t, c.Text) {
			t.Errorf("RoundScore(%v) = %v, TypeScript wrote %s", c.Score, got, c.Text)
		}
	}
	if grade.RoundScore(10.0/3) != 3.33 || math.IsNaN(grade.RoundScore(4)) {
		t.Error("two decimals")
	}
}

func mustParse(t *testing.T, text string) float64 {
	t.Helper()
	v, err := strconv.ParseFloat(text, 64)
	if err != nil {
		t.Fatal(err)
	}
	return v
}
