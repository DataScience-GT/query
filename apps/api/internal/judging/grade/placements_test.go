// ports: packages/api/src/services/judging/placements.test.ts
package grade_test

import (
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	"github.com/DataScience-GT/query/apps/api/internal/judging/grade"
)

// builder numbers the evaluations it makes, so their ids and submission times differ.
type builder struct{ count int }

func (b *builder) evaluation(entryID, challengeID string, ratings ...float64) grade.Evaluation {
	b.count++
	return grade.Evaluation{
		ID: fmt.Sprintf("evaluation-%d", b.count), JudgeID: "judge", EntryID: entryID, ChallengeID: challengeID,
		SubmittedAt: time.Date(2027, 2, 6, 10, 0, b.count, 0, time.UTC), RatingsComplete: true, Ratings: ratings,
	}
}

func (b *builder) by(judgeID string, e grade.Evaluation) grade.Evaluation {
	e.JudgeID = judgeID
	return e
}

func short(e grade.Evaluation) grade.Evaluation {
	e.RatingsComplete = false
	return e
}

func tree(challenges ...[3]string) []dbq.JudgingChallenge {
	out := make([]dbq.JudgingChallenge, len(challenges))
	for i, c := range challenges {
		out[i] = dbq.JudgingChallenge{ID: c[0], Label: c[1]}
		if c[2] != "" {
			out[i].ParentID = new(c[2])
		}
	}
	return out
}

var plainChallenges = tree([3]string{"general", "General", ""}, [3]string{"sponsor", "Sponsor Prize", ""})

func memberships(pairs ...[2]string) []grade.Membership {
	out := make([]grade.Membership, len(pairs))
	for i, p := range pairs {
		out[i] = grade.Membership{EntryID: p[0], ChallengeID: p[1]}
	}
	return out
}

type placed struct {
	entryID   string
	placement int
	score     float64
	count     int
}

func scopeOf(placements []grade.Placement, scope string) []placed {
	var out []placed
	for _, p := range placements {
		if p.Scope == scope {
			out = append(out, placed{p.EntryID, p.Placement, p.Score, p.EvaluationCount})
		}
	}
	return out
}

func samePlaced(t *testing.T, name string, got, want []placed) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("%s: got %v, want %v", name, got, want)
		return
	}
	for i := range want {
		g, w := got[i], want[i]
		if g.entryID != w.entryID || g.placement != w.placement || g.count != w.count {
			t.Errorf("%s: got %v, want %v", name, got, want)
			return
		}
		near(t, name+" "+w.entryID, g.score, w.score, 1e-9)
	}
}

// With every evaluation from one judge, calibration leaves each score as the raw mean.
func TestComputePlacements(t *testing.T) {
	t.Parallel()
	t.Run("ranks overall and per challenge, ties sharing a placing", func(t *testing.T) {
		b := &builder{}
		placements := grade.ComputePlacements(grade.PlacementInput{
			EntryIDs: []string{"a", "b", "c"},
			Memberships: memberships(
				[2]string{"a", "general"}, [2]string{"b", "general"}, [2]string{"c", "general"},
				[2]string{"b", "sponsor"}, [2]string{"c", "sponsor"}),
			Challenges: plainChallenges,
			Evaluations: []grade.Evaluation{
				b.evaluation("a", "general", 4, 4), b.evaluation("b", "general", 5, 3), b.evaluation("c", "general", 3, 3),
				b.evaluation("b", "sponsor", 2, 2), b.evaluation("c", "sponsor", 5, 5),
			},
		})

		// Overall: a 4, b mean(4, 2) = 3, c mean(3, 5) = 4.
		samePlaced(t, "overall", scopeOf(placements, "overall"), []placed{{"a", 1, 4, 1}, {"c", 1, 4, 2}, {"b", 3, 3, 2}})
		samePlaced(t, "general", scopeOf(placements, "general"), []placed{{"a", 1, 4, 1}, {"b", 1, 4, 1}, {"c", 3, 3, 1}})
		samePlaced(t, "sponsor", scopeOf(placements, "sponsor"), []placed{{"c", 1, 5, 1}, {"b", 2, 2, 1}})
		for _, p := range placements {
			if label := map[string]string{"overall": "Overall", "general": "General", "sponsor": "Sponsor Prize"}[p.Scope]; p.ScopeLabel != label {
				t.Errorf("%s is labelled %q", p.Scope, p.ScopeLabel)
			}
		}
	})

	t.Run("ranks a child challenge from its root's evaluations, among the projects entered in it", func(t *testing.T) {
		b := &builder{}
		placements := grade.ComputePlacements(grade.PlacementInput{
			EntryIDs: []string{"a", "b", "c"},
			Memberships: memberships(
				[2]string{"a", "mlh"}, [2]string{"b", "mlh"}, [2]string{"c", "mlh"},
				[2]string{"a", "mlh-hosting"}, [2]string{"c", "mlh-hosting"}),
			Challenges:  tree([3]string{"mlh", "MLH Challenges", ""}, [3]string{"mlh-hosting", "Best Hosting", "mlh"}),
			Evaluations: []grade.Evaluation{b.evaluation("a", "mlh", 3, 3), b.evaluation("b", "mlh", 5, 5), b.evaluation("c", "mlh", 4, 4)},
		})
		// b is not entered in it, so c and a place 1st and 2nd.
		samePlaced(t, "child", scopeOf(placements, "mlh-hosting"), []placed{{"c", 1, 4, 1}, {"a", 2, 3, 1}})
		for _, p := range placements {
			if p.Scope == "mlh-hosting" && p.ScopeLabel != "Best Hosting" {
				t.Errorf("labelled %q", p.ScopeLabel)
			}
		}
		// The group still ranks everyone entered in it.
		if got := scopeOf(placements, "mlh"); len(got) != 3 {
			t.Errorf("group ranks %v", got)
		}
	})

	t.Run("counts evaluations with every rating only and leaves unscored projects out", func(t *testing.T) {
		b := &builder{}
		placements := grade.ComputePlacements(grade.PlacementInput{
			EntryIDs:    []string{"a", "b"},
			Memberships: memberships([2]string{"a", "general"}, [2]string{"b", "general"}),
			Challenges:  plainChallenges,
			Evaluations: []grade.Evaluation{b.evaluation("a", "general", 5), short(b.evaluation("a", "general", 1)), short(b.evaluation("b", "general", 2))},
		})
		samePlaced(t, "overall", scopeOf(placements, "overall"), []placed{{"a", 1, 5, 1}})
		samePlaced(t, "general", scopeOf(placements, "general"), []placed{{"a", 1, 5, 1}})
		if len(placements) != 2 {
			t.Errorf("got %d placements", len(placements))
		}
	})

	t.Run("ignores pulled projects and challenges a project is not in", func(t *testing.T) {
		b := &builder{}
		placements := grade.ComputePlacements(grade.PlacementInput{
			EntryIDs:    []string{"a"},
			Memberships: memberships([2]string{"a", "general"}),
			Challenges:  plainChallenges,
			Evaluations: []grade.Evaluation{
				b.evaluation("a", "general", 3),
				// Scored for a challenge it was since removed from.
				b.evaluation("a", "sponsor", 5),
				// A project no longer in judging.
				b.evaluation("gone", "general", 5),
			},
		})
		samePlaced(t, "overall", scopeOf(placements, "overall"), []placed{{"a", 1, 4, 2}})
		samePlaced(t, "general", scopeOf(placements, "general"), []placed{{"a", 1, 3, 1}})
		if len(placements) != 2 {
			t.Errorf("got %d placements", len(placements))
		}
	})

	t.Run("returns nothing before anyone is scored", func(t *testing.T) {
		got := grade.ComputePlacements(grade.PlacementInput{
			EntryIDs: []string{"a"}, Memberships: memberships([2]string{"a", "general"}), Challenges: plainChallenges,
		})
		if len(got) != 0 {
			t.Errorf("got %v", got)
		}
	})
}

func TestComputePlacementsWithJudgeCalibration(t *testing.T) {
	t.Parallel()
	// A strict judge and a lenient one each graded six projects, dealt out at random, so
	// the two sets are alike in quality and the lenient judge's higher marks are the
	// judge's, not the projects'.
	strictScores := []float64{3.0, 3.2, 3.4, 3.6, 3.8, 4.0}
	lenientScores := []float64{3.8, 4.0, 4.2, 4.4, 4.6, 4.8}
	// Marked in a scrambled order, so neither judge looks to be drifting.
	gradingOrder := []int{2, 5, 0, 4, 1, 3}
	twoJudges := func() []grade.Placement {
		b := &builder{}
		var evals []grade.Evaluation
		for _, g := range []struct {
			prefix, judgeID string
			scores          []float64
		}{{"s", "strict", strictScores}, {"l", "lenient", lenientScores}} {
			for _, i := range gradingOrder {
				evals = append(evals, b.by(g.judgeID, b.evaluation(fmt.Sprintf("%s%d", g.prefix, i+1), "general", g.scores[i])))
			}
		}
		var entryIDs []string
		var ms []grade.Membership
		for _, e := range evals {
			entryIDs = append(entryIDs, e.EntryID)
			ms = append(ms, grade.Membership{EntryID: e.EntryID, ChallengeID: "general"})
		}
		return grade.ComputePlacements(grade.PlacementInput{EntryIDs: entryIDs, Memberships: ms, Challenges: plainChallenges, Evaluations: evals})
	}
	overall := func() map[string]grade.Placement {
		out := map[string]grade.Placement{}
		for _, p := range twoJudges() {
			if p.Scope == "overall" {
				out[p.EntryID] = p
			}
		}
		return out
	}

	t.Run("ranks on the calibrated score, so a strict judge's best is not buried", func(t *testing.T) {
		o := overall()
		place := func(id string) int { return o[id].Placement }
		// On raw marks the strict judge's best (4.0) is below the lenient judge's third
		// best (4.4).
		if !(o["s6"].RawScore < o["l4"].RawScore) {
			t.Error("raw marks should put s6 below l4")
		}
		// Calibrated, each of the strict judge's projects beats the lenient judge's
		// project whose raw mark is 0.4 above it.
		for _, pair := range [][2]string{{"s6", "l4"}, {"s5", "l3"}, {"s4", "l2"}, {"s3", "l1"}} {
			if place(pair[0]) >= place(pair[1]) {
				t.Errorf("%s (%d) should place above %s (%d)", pair[0], place(pair[0]), pair[1], place(pair[1]))
			}
		}
		// Within a judge, the order is the judge's own.
		if place("l6") >= place("l5") || place("s2") >= place("s1") {
			t.Error("a judge's own order changed")
		}
	})

	t.Run("keeps the plain mean beside the calibrated score", func(t *testing.T) {
		o := overall()
		near(t, "s6 raw", o["s6"].RawScore, 4.0, 1e-10)
		near(t, "l1 raw", o["l1"].RawScore, 3.8, 1e-10)
		// The strict judge's score moves up, the lenient judge's down.
		if !(o["s6"].Score > 4.0 && o["l6"].Score < 4.8) {
			t.Errorf("s6 %v, l6 %v", o["s6"].Score, o["l6"].Score)
		}
	})

	t.Run("scores a project the same in a challenge as overall when it has one evaluation", func(t *testing.T) {
		var general, all *grade.Placement
		for _, p := range twoJudges() {
			switch {
			case p.Scope == "general" && p.EntryID == "s3":
				general = &p
			case p.Scope == "overall" && p.EntryID == "s3":
				all = &p
			}
		}
		if general == nil || all == nil || general.Score != all.Score || general.RawScore != all.RawScore {
			t.Errorf("general %+v, overall %+v", general, all)
		}
	})

	t.Run("does not let a pulled project's grades move anyone else's score", func(t *testing.T) {
		b := &builder{}
		base := []grade.Evaluation{
			b.by("one", b.evaluation("a", "general", 4)), b.by("one", b.evaluation("b", "general", 3)), b.by("two", b.evaluation("c", "general", 3.5)),
		}
		run := func(extra ...grade.Evaluation) []grade.Placement {
			return grade.ComputePlacements(grade.PlacementInput{
				EntryIDs:    []string{"a", "b", "c"},
				Memberships: memberships([2]string{"a", "general"}, [2]string{"b", "general"}, [2]string{"c", "general"}),
				Challenges:  plainChallenges, Evaluations: append(slices.Clone(base), extra...),
			})
		}
		with := run(b.by("two", b.evaluation("pulled", "general", 5)))
		if !reflect.DeepEqual(with, run()) {
			t.Errorf("a pulled project moved the scores:\n%v\n%v", with, run())
		}
	})

	t.Run("does not compare a sponsor's judges with the table judges", func(t *testing.T) {
		b := &builder{}
		tables := []grade.Evaluation{b.by("t1", b.evaluation("a", "general", 3)), b.by("t2", b.evaluation("b", "general", 4))}
		// The sponsor's two guests both mark high; that must not drag the tables.
		sponsor := []grade.Evaluation{b.by("g1", b.evaluation("c", "sponsor", 5)), b.by("g2", b.evaluation("d", "sponsor", 5))}
		general := func(evals []grade.Evaluation) []placed {
			return scopeOf(grade.ComputePlacements(grade.PlacementInput{
				EntryIDs:    []string{"a", "b", "c", "d"},
				Memberships: memberships([2]string{"a", "general"}, [2]string{"b", "general"}, [2]string{"c", "sponsor"}, [2]string{"d", "sponsor"}),
				Challenges:  plainChallenges, Evaluations: evals,
			}), "general")
		}
		if !reflect.DeepEqual(general(append(slices.Clone(tables), sponsor...)), general(tables)) {
			t.Error("the sponsor's judges moved the tables")
		}
	})
}

func TestComputePlacementsMatchesTheTypeScript(t *testing.T) {
	t.Parallel()
	b := &builder{}
	var evals []grade.Evaluation
	for _, g := range []struct {
		prefix, judgeID string
		scores          []float64
	}{{"s", "strict", []float64{3.0, 3.2, 3.4, 3.6, 3.8, 4.0}}, {"l", "lenient", []float64{3.8, 4.0, 4.2, 4.4, 4.6, 4.8}}} {
		for _, i := range []int{2, 5, 0, 4, 1, 3} {
			evals = append(evals, b.by(g.judgeID, b.evaluation(fmt.Sprintf("%s%d", g.prefix, i+1), "general", g.scores[i])))
		}
	}
	var twoJudgesEntries []string
	var twoJudgesMemberships []grade.Membership
	for _, e := range evals {
		twoJudgesEntries = append(twoJudgesEntries, e.EntryID)
		twoJudgesMemberships = append(twoJudgesMemberships, grade.Membership{EntryID: e.EntryID, ChallengeID: "general"})
	}

	mixed := []grade.Evaluation{
		b.by("m1", b.evaluation("a", "mlh", 3, 3)), b.by("m2", b.evaluation("b", "mlh", 5, 5)),
		b.by("m1", b.evaluation("c", "mlh", 4, 4)), b.by("m2", b.evaluation("d", "mlh", 2, 3)),
		b.by("t1", b.evaluation("a", "general", 4, 5)), b.by("t2", b.evaluation("b", "general", 2, 2)),
		b.by("t1", b.evaluation("c", "general", 3, 4)), b.by("g1", b.evaluation("e", "sponsor", 5, 4)),
		b.by("g2", b.evaluation("c", "sponsor", 4, 4)), b.by("t2", short(b.evaluation("d", "general", 3))),
	}

	for name, in := range map[string]grade.PlacementInput{
		"twoJudges": {EntryIDs: twoJudgesEntries, Memberships: twoJudgesMemberships, Challenges: plainChallenges, Evaluations: evals},
		"mixed": {
			EntryIDs: []string{"a", "b", "c", "d", "e", "f"},
			Memberships: memberships(
				[2]string{"a", "mlh"}, [2]string{"b", "mlh"}, [2]string{"c", "mlh"}, [2]string{"d", "mlh"},
				[2]string{"a", "mlh-hosting"}, [2]string{"c", "mlh-hosting"}, [2]string{"d", "mlh-hosting"},
				[2]string{"a", "general"}, [2]string{"b", "general"}, [2]string{"c", "general"}, [2]string{"d", "general"},
				[2]string{"e", "sponsor"}, [2]string{"c", "sponsor"}),
			Challenges: tree([3]string{"general", "General", ""}, [3]string{"mlh", "MLH Challenges", ""},
				[3]string{"mlh-hosting", "Best Hosting", "mlh"}, [3]string{"sponsor", "Sponsor Prize", ""}),
			Evaluations: mixed,
		},
	} {
		t.Run(name, func(t *testing.T) {
			got, want := grade.ComputePlacements(in), golden.Placements[name]
			if len(got) != len(want) {
				t.Fatalf("%d placements, want %d", len(got), len(want))
			}
			for i, w := range want {
				g := got[i]
				if g.Scope != w.Scope || g.ScopeLabel != w.ScopeLabel || g.EntryID != w.EntryID || g.Placement != w.Placement || g.EvaluationCount != w.EvaluationCount {
					t.Fatalf("placement %d: %+v, want %+v", i, g, w)
				}
				near(t, fmt.Sprintf("placement %d score", i), g.Score, w.Score, 1e-12)
				near(t, fmt.Sprintf("placement %d raw score", i), g.RawScore, w.RawScore, 1e-12)
			}
		})
	}
}
