// ports: packages/api/src/services/judging/queue.test.ts
package grade_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/DataScience-GT/query/apps/api/internal/judging/grade"
)

const queueChallenge = "c0000000-0000-4000-8000-000000000001"

var (
	queueEntries = func() []string {
		out := make([]string, 30)
		for i := range out {
			out[i] = fmt.Sprintf("e%07d-0000-4000-8000-000000000000", i)
		}
		return out
	}()
	queueJudges = func() []string {
		out := make([]string, 40)
		for i := range out {
			out[i] = fmt.Sprintf("j%07d-0000-4000-8000-000000000000", i)
		}
		return out
	}()
)

func open(ids ...string) []grade.Candidate {
	out := make([]grade.Candidate, len(ids))
	for i, id := range ids {
		out[i] = grade.Candidate{EntryID: id, Grading: grade.StateOpen}
	}
	return out
}

// withState gives the first entries of order the states, and leaves the rest open.
func withState(entries, order []string, states ...grade.GradingState) []grade.Candidate {
	out := open(entries...)
	for i, state := range states {
		for j := range out {
			if out[j].EntryID == order[i] {
				out[j].Grading = state
			}
		}
	}
	return out
}

func TestQueueOrder(t *testing.T) {
	t.Parallel()
	judge := queueJudges[0]
	order := grade.QueueOrder(judge, queueChallenge, queueEntries)

	t.Run("is the same every time for a judge", func(t *testing.T) {
		if !slices.Equal(order, grade.QueueOrder(judge, queueChallenge, queueEntries)) {
			t.Error("moved")
		}
	})
	t.Run("does not depend on the order the projects arrive in", func(t *testing.T) {
		reversed := slices.Clone(queueEntries)
		slices.Reverse(reversed)
		if !slices.Equal(grade.QueueOrder(judge, queueChallenge, reversed), order) {
			t.Error("depends on the input order")
		}
	})
	t.Run("holds every project exactly once", func(t *testing.T) {
		if !slices.Equal(slices.Sorted(slices.Values(order)), queueEntries) {
			t.Error("not a permutation")
		}
	})
	t.Run("gives a different judge a different order", func(t *testing.T) {
		if slices.Equal(order, grade.QueueOrder(queueJudges[1], queueChallenge, queueEntries)) {
			t.Error("same order")
		}
	})
	t.Run("gives the same judge a different order in another challenge", func(t *testing.T) {
		if slices.Equal(order, grade.QueueOrder(judge, "c0000000-0000-4000-8000-000000000002", queueEntries)) {
			t.Error("same order")
		}
	})
	t.Run("spreads the first pick across judges", func(t *testing.T) {
		firsts := map[string]int{}
		for _, j := range queueJudges {
			firsts[grade.QueueOrder(j, queueChallenge, queueEntries)[0]]++
		}
		// 40 judges over 30 projects: no one project is everyone's first.
		most := 0
		for _, n := range firsts {
			most = max(most, n)
		}
		if len(firsts) < 15 || most > 6 {
			t.Errorf("%d distinct firsts, up to %d judges on one", len(firsts), most)
		}
	})
	t.Run("rarely sends two judges to the same project first", func(t *testing.T) {
		firsts := make([]string, len(queueJudges))
		for i, j := range queueJudges {
			firsts[i] = grade.QueueOrder(j, queueChallenge, queueEntries)[0]
		}
		pairs, collisions := 0, 0
		for a := range firsts {
			for b := a + 1; b < len(firsts); b++ {
				pairs++
				if firsts[a] == firsts[b] {
					collisions++
				}
			}
		}
		// One in 30 if the order is random.
		if float64(collisions)/float64(pairs) >= 0.1 {
			t.Errorf("%d of %d pairs", collisions, pairs)
		}
	})
	t.Run("puts a project in no fixed place from one judge to the next", func(t *testing.T) {
		places := map[int]bool{}
		for _, j := range queueJudges {
			places[slices.Index(grade.QueueOrder(j, queueChallenge, queueEntries), queueEntries[0])] = true
		}
		if len(places) < 10 {
			t.Errorf("%d places", len(places))
		}
	})
	t.Run("is empty for no projects", func(t *testing.T) {
		if got := grade.QueueOrder(judge, queueChallenge, nil); len(got) != 0 {
			t.Errorf("got %v", got)
		}
	})
	t.Run("matches the TypeScript", func(t *testing.T) {
		for judgeID, want := range golden.QueueOrder {
			if got := grade.QueueOrder(judgeID, golden.QueueChallenge, golden.QueueEntries); !slices.Equal(got, want) {
				t.Errorf("%s:\n got %v\nwant %v", judgeID, got, want)
			}
		}
	})
}

func TestNextToGrade(t *testing.T) {
	t.Parallel()
	judge := queueJudges[0]
	order := grade.QueueOrder(judge, queueChallenge, queueEntries)

	t.Run("is the judge's first project in their own order", func(t *testing.T) {
		if got := grade.NextToGrade(judge, queueChallenge, open(queueEntries...), nil, grade.QueueWindowSize); got != order[0] {
			t.Errorf("got %s", got)
		}
	})
	t.Run("passes over projects that are not open", func(t *testing.T) {
		candidates := withState(queueEntries, order, grade.StateGraded, grade.StateInProgress, grade.StateMine)
		if got := grade.NextToGrade(judge, queueChallenge, candidates, nil, grade.QueueWindowSize); got != order[3] {
			t.Errorf("got %s, want %s", got, order[3])
		}
	})
	t.Run("never returns a project that is not open", func(t *testing.T) {
		candidates := make([]grade.Candidate, len(queueEntries))
		for i, id := range queueEntries {
			candidates[i] = grade.Candidate{EntryID: id, Grading: []grade.GradingState{grade.StateGraded, grade.StateInProgress, grade.StateMine}[i%3]}
		}
		if got := grade.NextToGrade(judge, queueChallenge, candidates, nil, grade.QueueWindowSize); got != "" {
			t.Errorf("got %s", got)
		}
	})
	t.Run("is nothing when there is nothing to grade", func(t *testing.T) {
		if got := grade.NextToGrade(judge, queueChallenge, nil, nil, grade.QueueWindowSize); got != "" {
			t.Errorf("got %s", got)
		}
	})
	t.Run("only picks from the projects it is given", func(t *testing.T) {
		scope := queueEntries[:3]
		picked := map[string]bool{}
		for _, j := range queueJudges {
			got := grade.NextToGrade(j, queueChallenge, open(scope...), nil, grade.QueueWindowSize)
			if !slices.Contains(scope, got) {
				t.Fatalf("%s is outside the scope", got)
			}
			picked[got] = true
		}
		if len(picked) < 2 {
			t.Error("everyone was sent to one project")
		}
	})
}

func TestWindow(t *testing.T) {
	t.Parallel()
	judge := queueJudges[0]
	order := grade.QueueOrder(judge, queueChallenge, queueEntries)

	t.Run("is the first few open projects in the judge's order", func(t *testing.T) {
		if grade.QueueWindowSize != 3 {
			t.Errorf("window is %d", grade.QueueWindowSize)
		}
		if got := grade.Window(judge, queueChallenge, open(queueEntries...), grade.QueueWindowSize); !slices.Equal(got, order[:3]) {
			t.Errorf("got %v", got)
		}
	})
	t.Run("counts only open projects, so held and graded ones do not use it up", func(t *testing.T) {
		candidates := withState(queueEntries, order, grade.StateGraded, grade.StateInProgress, grade.StateMine)
		if got := grade.Window(judge, queueChallenge, candidates, grade.QueueWindowSize); !slices.Equal(got, order[3:6]) {
			t.Errorf("got %v", got)
		}
	})
	t.Run("is shorter when fewer projects are open", func(t *testing.T) {
		if got := grade.Window(judge, queueChallenge, open(queueEntries[:2]...), grade.QueueWindowSize); len(got) != 2 {
			t.Errorf("got %v", got)
		}
		if got := grade.Window(judge, queueChallenge, nil, grade.QueueWindowSize); len(got) != 0 {
			t.Errorf("got %v", got)
		}
	})
	t.Run("is every open project when the window is unlimited", func(t *testing.T) {
		if got := grade.Window(judge, queueChallenge, open(queueEntries...), grade.Unlimited); !slices.Equal(got, order) {
			t.Errorf("got %v", got)
		}
	})
	t.Run("differs from judge to judge, so each draws their own sample", func(t *testing.T) {
		windows := map[string]bool{}
		for _, j := range queueJudges {
			windows[fmt.Sprint(grade.Window(j, queueChallenge, open(queueEntries...), grade.QueueWindowSize))] = true
		}
		if len(windows) <= 30 {
			t.Errorf("%d distinct windows", len(windows))
		}
	})
}

func TestPresentationsAssignedToTheJudge(t *testing.T) {
	t.Parallel()
	judge := queueJudges[0]
	order := grade.QueueOrder(judge, queueChallenge, queueEntries)
	// The judge's own come first, whatever place their queue gives them.
	mine := []string{order[7], order[3]}
	assign := func(over map[string]grade.Candidate) []grade.Candidate {
		out := open(queueEntries...)
		for i := range out {
			if slices.Contains(mine, out[i].EntryID) {
				out[i].Assigned = true
			}
			if c, ok := over[out[i].EntryID]; ok {
				out[i] = c
			}
		}
		return out
	}
	candidates := assign(nil)

	t.Run("leads the window, each group in the judge's own order", func(t *testing.T) {
		got := grade.Window(judge, queueChallenge, candidates, grade.Unlimited)[:4]
		if want := []string{order[3], order[7], order[0], order[1]}; !slices.Equal(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	})
	t.Run("is what the judge is sent to next, ahead of the rest of the queue", func(t *testing.T) {
		if got := grade.NextToGrade(judge, queueChallenge, candidates, nil, grade.Unlimited); got != order[3] {
			t.Errorf("got %s", got)
		}
	})
	t.Run("passes over a skipped one, then the other, then the rest", func(t *testing.T) {
		next := func(skip ...string) string {
			return grade.NextToGrade(judge, queueChallenge, candidates, skip, grade.Unlimited)
		}
		if next(order[3]) != order[7] || next(order[3], order[7]) != order[0] {
			t.Error("skips are not honoured")
		}
	})
	t.Run("does not offer one that is not open", func(t *testing.T) {
		taken := assign(map[string]grade.Candidate{order[3]: {EntryID: order[3], Grading: grade.StateGraded, Assigned: true}})
		if got := grade.NextToGrade(judge, queueChallenge, taken, nil, grade.Unlimited); got != order[7] {
			t.Errorf("got %s", got)
		}
	})
	t.Run("changes nothing for projects with no assignment", func(t *testing.T) {
		if got := grade.Window(judge, queueChallenge, open(queueEntries...), grade.QueueWindowSize); !slices.Equal(got, order[:3]) {
			t.Errorf("got %v", got)
		}
	})
}

func TestNextToGradeWithSkips(t *testing.T) {
	t.Parallel()
	judge := queueJudges[0]
	order := grade.QueueOrder(judge, queueChallenge, queueEntries)
	next := func(window int, skip ...string) string {
		return grade.NextToGrade(judge, queueChallenge, open(queueEntries...), skip, window)
	}

	if next(grade.QueueWindowSize, order[0]) != order[1] || next(grade.QueueWindowSize, order[0], order[1]) != order[2] {
		t.Error("a skipped project is not passed over to the next one in the window")
	}
	if got := next(grade.QueueWindowSize, order[:grade.QueueWindowSize]...); got != order[grade.QueueWindowSize] {
		t.Errorf("the window does not slide past three skipped projects, got %s", got)
	}
	if got := next(grade.QueueWindowSize, queueEntries...); got != "" {
		t.Errorf("every project skipped, got %s", got)
	}
	if next(grade.QueueWindowSize, order[10]) != order[0] {
		t.Error("a skipped project outside the window changes the pick")
	}
	if got := next(grade.Unlimited, order[:5]...); got != order[5] {
		t.Errorf("an unlimited window reaches order[5], got %s", got)
	}
}
