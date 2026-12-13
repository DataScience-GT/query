// ports: packages/api/src/services/judging/grading-hold.test.ts
package grade_test

import (
	"maps"
	"testing"
	"time"

	"github.com/DataScience-GT/query/apps/api/internal/judging/grade"
)

var now = at("2026-04-18T15:00:00Z")

func ago(d time.Duration) time.Time   { return now.Add(-d) }
func ahead(d time.Duration) time.Time { return now.Add(d) }

func draft(judgeID string, updatedAt time.Time, deadlineAt *time.Time) grade.Draft {
	return grade.Draft{JudgeID: judgeID, UpdatedAt: updatedAt, DeadlineAt: deadlineAt}
}

func fresh(judgeID string) grade.Draft { return draft(judgeID, now, nil) }

func TestGradingHold(t *testing.T) {
	t.Parallel()
	if grade.GradingHold != 10*time.Minute {
		t.Errorf("is %v, want ten minutes", grade.GradingHold)
	}
}

func TestHolds(t *testing.T) {
	t.Parallel()
	t.Run("holds a project while its draft was saved inside the hold", func(t *testing.T) {
		if !fresh("a").Holds(now) || !draft("a", ago(grade.GradingHold-time.Millisecond), nil).Holds(now) {
			t.Error("should hold")
		}
	})
	t.Run("lets go once the draft has sat for the whole hold", func(t *testing.T) {
		if draft("a", ago(grade.GradingHold), nil).Holds(now) || draft("a", ago(grade.GradingHold*3), nil).Holds(now) {
			t.Error("should not hold")
		}
	})
	t.Run("holds a stale draft until its presentation's deadline", func(t *testing.T) {
		stale := ago(grade.GradingHold * 3)
		for _, c := range []struct {
			deadline time.Time
			want     bool
		}{{ahead(time.Second), true}, {ago(time.Millisecond), false}, {now, false}} {
			if got := draft("a", stale, &c.deadline).Holds(now); got != c.want {
				t.Errorf("deadline %v: got %v", c.deadline.Sub(now), got)
			}
		}
	})
}

func TestStateOf(t *testing.T) {
	t.Parallel()
	staleBy := func(judgeID string) grade.Draft { return draft(judgeID, ago(grade.GradingHold+time.Millisecond), nil) }
	for name, c := range map[string]struct {
		judge      string
		evaluators []string
		drafts     []grade.Draft
		reserved   bool
		want       grade.GradingState
	}{
		"is open when nobody has the project":                                {"me", nil, nil, false, grade.StateOpen},
		"is mine for a judge's own evaluation":                               {"me", []string{"me"}, nil, false, grade.StateMine},
		"is graded once another judge has submitted":                         {"me", []string{"them"}, nil, false, grade.StateGraded},
		"keeps a project mine when old duplicates exist":                     {"me", []string{"them", "me"}, nil, false, grade.StateMine},
		"is graded even if the judge has a draft of their own":               {"me", []string{"them"}, []grade.Draft{fresh("me")}, false, grade.StateGraded},
		"is mine while the judge holds it with a draft":                      {"me", nil, []grade.Draft{fresh("me")}, false, grade.StateMine},
		"is in progress while another judge holds it":                        {"me", nil, []grade.Draft{fresh("them")}, false, grade.StateInProgress},
		"is open past another judge's stale draft":                           {"me", nil, []grade.Draft{staleBy("them")}, false, grade.StateOpen},
		"is open past the judge's own stale draft":                           {"me", nil, []grade.Draft{staleBy("me")}, false, grade.StateOpen},
		"hands the hold to whoever started last (the starter)":               {"me", nil, []grade.Draft{staleBy("them"), fresh("me")}, false, grade.StateMine},
		"hands the hold to whoever started last (the other)":                 {"them", nil, []grade.Draft{staleBy("them"), fresh("me")}, false, grade.StateInProgress},
		"is reserved while a free project is kept back":                      {"me", nil, nil, true, grade.StateReserved},
		"is reserved past another judge's stale draft":                       {"me", nil, []grade.Draft{staleBy("them")}, true, grade.StateReserved},
		"gives way to the assigned judge's draft: in progress, not reserved": {"me", nil, []grade.Draft{fresh("them")}, true, grade.StateInProgress},
		"gives way to a grade":                                               {"me", []string{"them"}, nil, true, grade.StateGraded},
		"gives way to the judge's own grade":                                 {"me", []string{"me"}, nil, true, grade.StateMine},
		"gives way to the judge's own work":                                  {"me", nil, []grade.Draft{fresh("me")}, true, grade.StateMine},
	} {
		if got := grade.StateOf(c.judge, c.evaluators, c.drafts, now, c.reserved); got != c.want {
			t.Errorf("%s: got %s, want %s", name, got, c.want)
		}
	}

	t.Run("is in progress while another judge holds it until a deadline", func(t *testing.T) {
		deadline := ahead(time.Minute)
		held := draft("them", ago(grade.GradingHold*2), &deadline)
		if got := grade.StateOf("me", nil, []grade.Draft{held}, now, false); got != grade.StateInProgress {
			t.Errorf("got %s", got)
		}
	})
}

func TestStates(t *testing.T) {
	t.Parallel()
	t.Run("reads each project from its own rows", func(t *testing.T) {
		got := grade.States("me", []string{"mine", "theirs", "held", "free"},
			[]grade.EntryEvaluation{{EntryID: "mine", JudgeID: "me"}, {EntryID: "theirs", JudgeID: "them"}},
			[]grade.EntryDraft{{EntryID: "held", Draft: fresh("them")}}, now, nil)
		want := map[string]grade.GradingState{"mine": grade.StateMine, "theirs": grade.StateGraded, "held": grade.StateInProgress, "free": grade.StateOpen}
		if !maps.Equal(got, want) {
			t.Errorf("got %v", got)
		}
	})

	t.Run("marks the projects kept back for another judge", func(t *testing.T) {
		got := grade.States("me", []string{"kept", "kept-but-held", "free"}, nil,
			[]grade.EntryDraft{{EntryID: "kept-but-held", Draft: fresh("them")}}, now,
			map[string]bool{"kept": true, "kept-but-held": true})
		want := map[string]grade.GradingState{"kept": grade.StateReserved, "kept-but-held": grade.StateInProgress, "free": grade.StateOpen}
		if !maps.Equal(got, want) {
			t.Errorf("got %v", got)
		}
	})

	t.Run("ignores rows for projects it was not asked about", func(t *testing.T) {
		got := grade.States("me", []string{"a"}, []grade.EntryEvaluation{{EntryID: "b", JudgeID: "them"}}, nil, now, nil)
		if len(got) != 1 || got["a"] != grade.StateOpen {
			t.Errorf("got %v", got)
		}
	})
}

func TestRefusal(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		state grade.GradingState
		want  string
	}{
		"names the challenge when another judge graded the project": {grade.StateGraded, "Another judge has already graded this project for Best Use of AI. Each project is graded once."},
		"asks the judge to pick another while one is grading":       {grade.StateInProgress, "Another judge is grading this project right now. Pick another one."},
		"lets a judge write to a project that is theirs":            {grade.StateMine, ""},
		"lets a judge write to a project that is open":              {grade.StateOpen, ""},
		"leaves a reserved project to the timing rules":             {grade.StateReserved, ""},
	} {
		if got := grade.Refusal(c.state, "Best Use of AI"); got != c.want {
			t.Errorf("%s: got %q", name, got)
		}
	}
}

func TestLockKey(t *testing.T) {
	t.Parallel()
	// The same for the same pair and different for another.
	same := grade.LockKey("e1", "c1")
	if same != grade.LockKey("e1", "c1") ||
		grade.LockKey("e1", "c1") == grade.LockKey("e1", "c2") ||
		grade.LockKey("e1", "c1") == grade.LockKey("e2", "c1") ||
		grade.LockKey("e1", "c2") == grade.LockKey("e2", "c1") {
		t.Error("lock keys collide")
	}
	if got := grade.LockKey("e1", "c1"); got != "grading:e1:c1" {
		t.Errorf("got %s", got)
	}
}
