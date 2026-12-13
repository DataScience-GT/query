// ports: packages/api/src/services/judging/schedule/judge-progress.test.ts
package schedule

import (
	"testing"
	"time"

	"github.com/DataScience-GT/query/apps/api/internal/judging"
)

const (
	ada = "ada"
	bea = "bea"
)

var (
	progressStart    = clock("15:00")
	progressDeadline = clock("15:20")
)

func progressInput(over func(*ProgressInput)) ProgressInput {
	in := ProgressInput{StartsAt: progressStart, DeadlineAt: progressDeadline, AssignedJudgeID: ptr(ada)}
	over(&in)
	return in
}

// The desk stamps a presentation's draft with its deadline.
func draftOf(judgeID, at string, deadline *time.Time) Draft {
	return Draft{JudgeID: judgeID, UpdatedAt: clock(at), DeadlineAt: deadline}
}

func TestJudgeProgress(t *testing.T) {
	t.Parallel()
	progress := func(in ProgressInput, now time.Time) string { return JudgeProgress(in, now) }
	none := func(*ProgressInput) {}

	t.Run("says nothing without an assigned judge", func(t *testing.T) {
		in := progressInput(func(in *ProgressInput) { in.AssignedJudgeID, in.EvaluatedBy = nil, []string{bea} })
		if got := progress(in, clock("16:00")); got != "" {
			t.Errorf("got %q", got)
		}
	})

	t.Run("says nothing before the presentation starts", func(t *testing.T) {
		if got := progress(progressInput(none), clock("14:59")); got != "" {
			t.Errorf("got %q", got)
		}
		// A judge cannot have begun, so nothing could show anyway.
		in := progressInput(func(in *ProgressInput) { in.Drafts = []Draft{draftOf(ada, "15:02", &progressDeadline)} })
		if got := progress(in, clock("14:59")); got != "" {
			t.Errorf("got %q", got)
		}
	})

	t.Run("says nothing while the assigned judge still has the presentation to themselves", func(t *testing.T) {
		for _, now := range []string{"15:00", "15:04"} {
			if got := progress(progressInput(none), clock(now)); got != "" {
				t.Errorf("%s: got %q", now, got)
			}
		}
	})

	t.Run("flags an assigned judge who has not begun once the takeover time passes", func(t *testing.T) {
		// The time the judge desk opens the presentation to everyone else.
		opens := judging.TakeoverAt(progressStart, nil)
		if got := progress(progressInput(none), opens.Add(-time.Millisecond)); got != "" {
			t.Errorf("just before: %q", got)
		}
		for _, now := range []time.Time{opens, clock("15:05"), clock("18:00")} {
			if got := progress(progressInput(none), now); got != ProgressNotStarted {
				t.Errorf("%v: got %q", now, got)
			}
		}
	})

	t.Run("is grading while the assigned judge has a draft open", func(t *testing.T) {
		in := progressInput(func(in *ProgressInput) { in.Drafts = []Draft{draftOf(ada, "15:02", &progressDeadline)} })
		if got := progress(in, clock("15:01")); got != ProgressGrading {
			t.Errorf("got %q", got)
		}
		// Past the takeover time too: they began, so nothing was missed.
		if got := progress(in, clock("15:30")); got != ProgressGrading {
			t.Errorf("got %q", got)
		}
	})

	t.Run("is graded once the assigned judge has submitted", func(t *testing.T) {
		in := progressInput(func(in *ProgressInput) { in.EvaluatedBy = []string{ada} })
		if got := progress(in, clock("15:08")); got != ProgressGraded {
			t.Errorf("got %q", got)
		}
		// An evaluation outranks a draft left beside it.
		in.Drafts = []Draft{draftOf(ada, "15:02", &progressDeadline)}
		if got := progress(in, clock("15:08")); got != ProgressGraded {
			t.Errorf("got %q", got)
		}
	})

	t.Run("is taken over when another judge has submitted or has a draft", func(t *testing.T) {
		submitted := progressInput(func(in *ProgressInput) { in.EvaluatedBy = []string{bea} })
		if got := progress(submitted, clock("15:09")); got != ProgressTakenOver {
			t.Errorf("got %q", got)
		}
		drafted := progressInput(func(in *ProgressInput) { in.Drafts = []Draft{draftOf(bea, "15:02", &progressDeadline)} })
		if got := progress(drafted, clock("15:09")); got != ProgressTakenOver {
			t.Errorf("got %q", got)
		}
	})

	t.Run("reads the judge who saved a draft last as the one who has it", func(t *testing.T) {
		// Ada's draft was left alone and Bea took over; both rows remain.
		in := progressInput(func(in *ProgressInput) {
			in.Drafts = []Draft{draftOf(ada, "15:01", &progressDeadline), draftOf(bea, "15:12", &progressDeadline)}
		})
		if got := progress(in, clock("15:13")); got != ProgressTakenOver {
			t.Errorf("got %q", got)
		}
		// Or Ada came back and saved after Bea.
		in = progressInput(func(in *ProgressInput) {
			in.Drafts = []Draft{draftOf(bea, "15:12", &progressDeadline), draftOf(ada, "15:20", &progressDeadline)}
		})
		if got := progress(in, clock("15:21")); got != ProgressGrading {
			t.Errorf("got %q", got)
		}
	})

	t.Run("stops counting a draft that lost its deadline once judging for the presentation is over", func(t *testing.T) {
		// The deadline and the grace a last write gets.
		over := progressDeadline.Add(judging.DeadlineGrace)
		before := over.Add(-time.Millisecond)
		// Opened and left empty: it is kept without its deadline and never submitted.
		empty := progressInput(func(in *ProgressInput) { in.Drafts = []Draft{draftOf(ada, "15:02", nil)} })
		if got := progress(empty, before); got != ProgressGrading {
			t.Errorf("before: %q", got)
		}
		if got := progress(empty, over); got != ProgressNotStarted {
			t.Errorf("over: %q", got)
		}
		// Another judge's, likewise: nobody took it over.
		other := progressInput(func(in *ProgressInput) { in.Drafts = []Draft{draftOf(bea, "15:12", nil)} })
		if got := progress(other, over); got != ProgressNotStarted {
			t.Errorf("other: %q", got)
		}
		// One still carrying its deadline is about to be submitted for its judge.
		carrying := progressInput(func(in *ProgressInput) { in.Drafts = []Draft{draftOf(ada, "15:02", &progressDeadline)} })
		if got := progress(carrying, over); got != ProgressGrading {
			t.Errorf("carrying: %q", got)
		}
		carryingOther := progressInput(func(in *ProgressInput) { in.Drafts = []Draft{draftOf(bea, "15:12", &progressDeadline)} })
		if got := progress(carryingOther, over); got != ProgressTakenOver {
			t.Errorf("carrying other: %q", got)
		}
	})
}

func TestJudgeProgressByID(t *testing.T) {
	t.Parallel()
	appointment := func(over func(*ProgressAppointment)) ProgressAppointment {
		a := ProgressAppointment{
			Booked:          Booked{ID: "apt", EntryID: "e1", ChallengeID: "general", StartsAt: progressStart, DeadlineAt: progressDeadline},
			AssignedJudgeID: ptr(ada),
		}
		over(&a)
		return a
	}
	evaluation := func(over func(*BoardEvaluation)) BoardEvaluation {
		e := BoardEvaluation{Evaluation: judging.Evaluation{JudgeID: ada, ChallengeID: "general"}, EntryID: "e1"}
		over(&e)
		return e
	}
	roots := func(id string) string {
		return map[string]string{"general": "general", "general-ai": "general", "acme": "acme"}[id]
	}
	run := func(appointments []ProgressAppointment, evaluations []BoardEvaluation, drafts []ProgressDraft) map[string]string {
		return JudgeProgressByID(appointments, evaluations, drafts, roots, clock("15:30"), nil)
	}

	t.Run("matches by appointment, or by project and challenge root when none is named", func(t *testing.T) {
		// Another judge's, on a challenge under the appointment's root.
		got := run([]ProgressAppointment{appointment(func(*ProgressAppointment) {})},
			[]BoardEvaluation{evaluation(func(e *BoardEvaluation) { e.JudgeID, e.ChallengeID = bea, "general-ai" })}, nil)
		if got["apt"] != ProgressTakenOver {
			t.Errorf("got %v", got)
		}

		// Written against another appointment, another project, another root.
		unrelated := run([]ProgressAppointment{appointment(func(*ProgressAppointment) {})}, []BoardEvaluation{
			evaluation(func(e *BoardEvaluation) { e.AppointmentID = ptr("other") }),
			evaluation(func(e *BoardEvaluation) { e.EntryID = "e2" }),
			evaluation(func(e *BoardEvaluation) { e.ChallengeID = "acme" }),
		}, nil)
		if unrelated["apt"] != ProgressNotStarted {
			t.Errorf("got %v", unrelated)
		}

		named := run([]ProgressAppointment{appointment(func(*ProgressAppointment) {})},
			[]BoardEvaluation{evaluation(func(e *BoardEvaluation) { e.AppointmentID, e.ChallengeID = ptr("apt"), "acme" })}, nil)
		if named["apt"] != ProgressGraded {
			t.Errorf("got %v", named)
		}
	})

	t.Run("reads each appointment on its own rows, and leaves out the ones with nothing to say", func(t *testing.T) {
		got := run([]ProgressAppointment{
			appointment(func(a *ProgressAppointment) { a.ID, a.EntryID = "a1", "e1" }),
			appointment(func(a *ProgressAppointment) { a.ID, a.EntryID, a.AssignedJudgeID = "a2", "e2", ptr(bea) }),
			appointment(func(a *ProgressAppointment) { a.ID, a.EntryID, a.AssignedJudgeID = "a3", "e3", nil }),
			appointment(func(a *ProgressAppointment) { a.ID, a.EntryID, a.StartsAt = "a4", "e4", clock("16:00") }),
		}, []BoardEvaluation{evaluation(func(e *BoardEvaluation) { e.EntryID = "e1" })}, []ProgressDraft{
			{EntryID: "e2", ChallengeID: "general", Draft: Draft{JudgeID: bea, UpdatedAt: clock("15:10"), DeadlineAt: &progressDeadline}},
		})
		if len(got) != 2 || got["a1"] != ProgressGraded || got["a2"] != ProgressGrading {
			t.Errorf("got %v", got)
		}
	})
}
