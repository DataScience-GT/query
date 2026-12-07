// ports: packages/api/src/.internal-tests/schedule-judges.test.ts (judging.schedule.get, and where each assigned judge has got)
package judgingschedule_test

import (
	"testing"
	"time"
)

func TestGetShowsEachAppointmentsJudgeEachJudgesLoadAndWhereJudgesRunShort(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	// Only Ada and Grace have joined: two general presentations at 15:30 need two.
	r.exec(`DELETE FROM judging_judge WHERE id = ANY($1)`, []string{r.bea, r.nobody})
	r.give(r.p2, r.ada)
	r.give(r.p4, r.grace)

	board := r.get(t)

	for _, want := range []struct {
		id    string
		judge *string
		can   bool
	}{{r.p1, nil, false}, {r.p2, ptr("Ada"), true}, {r.p3, nil, true}, {r.p4, ptr("Grace"), true}} {
		a := appointment(t, board, want.id)
		if (a.AssignedJudgeName == nil) != (want.judge == nil) || (want.judge != nil && *a.AssignedJudgeName != *want.judge) || a.CanAssignJudge != want.can {
			t.Errorf("%s: judge %v, can assign %v; want %v, %v", want.id, a.AssignedJudgeName, a.CanAssignJudge, want.judge, want.can)
		}
	}
	j := board.Judging
	if j.Judges != 2 || j.Assigned != 2 || j.Unassigned != 1 || len(j.Loads) != 2 {
		t.Fatalf("judging = %v", j)
	}
	if l := j.Loads[0]; l.JudgeId != r.ada || l.Name != "Ada" || l.GetKind() != "member" || l.Load != 1 || !l.Available {
		t.Errorf("first load = %v", l)
	}
	if l := j.Loads[1]; l.JudgeId != r.grace || l.Name != "Grace" || l.GetKind() != "guest" || l.GetRoomName() != "Acme 1" || l.Load != 1 {
		t.Errorf("second load = %v", l)
	}
	if len(j.Warnings) != 1 {
		t.Fatalf("warnings = %v", j.Warnings)
	}
	w := j.Warnings[0]
	if w.Slot != 9 || w.ChallengeId != r.general || w.ChallengeLabel != "General" || w.Presentations != 2 || w.JudgesFree != 1 ||
		w.Message != "Slot 10: 2 presentations in General, only 1 judge free" || !w.StartsAt.AsTime().Equal(at("15:30")) {
		t.Errorf("warning = %v", w)
	}
}

func TestGetListsAJudgeWhoHoldsAppointmentsButCanNoLongerTakeAny(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.exec(`DELETE FROM judging_judge WHERE id = ANY($1)`, []string{r.bea, r.nobody})
	// Grace's session was revoked: she has no room, but P4 is still hers.
	r.exec(`DELETE FROM judging_guest_session`)
	r.give(r.p4, r.grace)

	loads := r.get(t).Judging.Loads
	if len(loads) != 2 {
		t.Fatalf("loads = %v", loads)
	}
	if l := loads[0]; l.JudgeId != r.ada || l.Load != 0 || !l.Available {
		t.Errorf("Ada = %v", l)
	}
	if l := loads[1]; l.JudgeId != r.grace || l.Name != "Grace" || l.Load != 1 || l.Available {
		t.Errorf("Grace = %v", l)
	}
}

func TestGetSaysNothingOfJudgesBeforeAScheduleIsSaved(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.unsaved()
	board := r.get(t)
	if board.Judging != nil || board.Schedule != nil || len(board.Unscheduled) != 0 {
		t.Errorf("board = %v", board)
	}
}

// progress is where each assigned judge has got, by appointment.
func (r *rig) progress(t *testing.T) map[string]*string {
	t.Helper()
	got := map[string]*string{}
	for _, a := range r.get(t).Appointments {
		got[a.Id] = a.JudgeProgress
	}
	return got
}

func wantProgress(t *testing.T, got map[string]*string, want map[string]*string) {
	t.Helper()
	for id, w := range want {
		if (got[id] == nil) != (w == nil) || (w != nil && *got[id] != *w) {
			t.Errorf("%s: progress %v, want %v", id, deref(got[id]), deref(w))
		}
	}
}

func deref(s *string) string {
	if s == nil {
		return "<none>"
	}
	return *s
}

func TestGetTellsGradedGradingTakenOverAndNotStartedApartAndLeavesTheRestBlank(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	// It is 15:00: P1 is over, P2 and P3 began long enough ago for the takeover time to
	// have passed and P4 is still to come.
	r.startAt(r.p2, at("14:10"))
	r.startAt(r.p3, at("14:20"))
	r.give(r.p1, r.ada)
	r.give(r.p2, r.ada)
	r.give(r.p3, r.bea)
	r.give(r.p4, r.grace)
	// Ada graded P1. Bea graded P2, which was Ada's.
	r.evaluate(r.ada, r.e1, r.general, &r.p1, true)
	r.evaluate(r.bea, r.e2, r.general, &r.p2, true)

	wantProgress(t, r.progress(t), map[string]*string{
		r.p1: ptr("graded"),
		r.p2: ptr("taken_over"),
		// Nobody has begun it and Bea had 5 minutes.
		r.p3: ptr("not_started"),
		// Not started yet.
		r.p4: nil,
	})

	// A draft is a start.
	r.exec(`DELETE FROM judging_evaluation`)
	r.begun(r.bea, r.e3, r.general, &r.p3)
	r.begun(r.bea, r.e2, r.general, &r.p2)
	wantProgress(t, r.progress(t), map[string]*string{
		r.p1: ptr("not_started"),
		// Ada's, with Bea's draft on it.
		r.p2: ptr("taken_over"),
		// Bea's own.
		r.p3: ptr("grading"),
	})
}

func TestGetGivesTheAssignedJudgeFiveMinutesFromTheStartBeforeItFlagsThem(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.give(r.p2, r.ada)
	r.startAt(r.p2, at("14:56"))
	wantProgress(t, r.progress(t), map[string]*string{r.p2: nil})
	r.startAt(r.p2, at("14:55"))
	wantProgress(t, r.progress(t), map[string]*string{r.p2: ptr("not_started")})
}

func TestGetDoesNotCountADraftLeftWithoutItsDeadlineOncePresentationIsOver(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	// P1's deadline was 14:00. Ada only opened it, so her empty draft was kept without
	// its deadline and will never be submitted.
	r.give(r.p1, r.ada)
	draft := func(deadline *time.Time) {
		r.exec(`DELETE FROM judging_evaluation_draft`)
		r.exec(`INSERT INTO judging_evaluation_draft (hackathon_id, judge_id, entry_id, challenge_id, appointment_id, ratings, responses, deadline_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, '{}'::jsonb, '{}'::jsonb, $6, $7)`, r.hack, r.ada, r.e1, r.general, r.p1, deadline, at("13:58"))
	}
	draft(nil)
	wantProgress(t, r.progress(t), map[string]*string{r.p1: ptr("not_started")})

	// Still carrying it: due, and about to be submitted for her. The edition is not
	// open, so the board's own reconcile leaves it be.
	draft(ptr(at("14:00")))
	wantProgress(t, r.progress(t), map[string]*string{r.p1: ptr("grading")})
}

func TestGetMatchesEvaluationsAndDraftsToThePresentationTheWayTheBoardDoes(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.startAt(r.p2, at("14:10"))
	r.startAt(r.p3, at("14:20"))
	r.give(r.p2, r.ada)
	r.give(r.p3, r.ada)
	// Names P2, whatever its challenge.
	r.evaluate(r.ada, r.e2, r.acme, &r.p2, true)
	// Names no slot: the project and a challenge under P3's root.
	r.evaluate(r.ada, r.e3, r.general, nil, true)
	// Another project's draft, and a slot P3 was moved from.
	r.begun(r.bea, r.e2, r.general, &r.p3)
	r.begun(r.bea, r.e1, r.general, nil)

	wantProgress(t, r.progress(t), map[string]*string{r.p2: ptr("graded"), r.p3: ptr("graded")})
}

func TestGetLeavesAPresentationWithNoJudgeOrWhoseProjectIsGoneBlank(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.startAt(r.p2, at("14:10"))
	r.startAt(r.p3, at("14:20"))
	r.give(r.p2, r.ada)
	r.exec(`UPDATE judging_entry SET deleted_at = $2 WHERE id = $1`, r.e2, r.now)
	r.evaluate(r.bea, r.e1, r.general, &r.p1, true)

	board := r.get(t)
	for _, want := range []struct {
		id      string
		removed bool
	}{
		// Graded by someone, but nobody was assigned.
		{r.p1, false}, {r.p2, true}, {r.p3, false}, {r.p4, false},
	} {
		a := appointment(t, board, want.id)
		if a.Removed != want.removed || a.JudgeProgress != nil {
			t.Errorf("%s: removed %v, progress %v", want.id, a.Removed, deref(a.JudgeProgress))
		}
	}
}

func TestGetReadsAPresentationsStatusFromEvaluationsThatHoldEveryRating(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.evaluate(r.ada, r.e1, r.general, &r.p1, false)
	short := appointment(t, r.get(t), r.p1)
	if short.Status != "incomplete" || short.EvaluationCount != 1 {
		t.Errorf("short of a rating: %q, %d evaluations", short.Status, short.EvaluationCount)
	}

	r.exec(`DELETE FROM judging_evaluation`)
	r.evaluate(r.ada, r.e1, r.general, &r.p1, true)
	if whole := appointment(t, r.get(t), r.p1); whole.Status != "complete" {
		t.Errorf("holding every rating: %q", whole.Status)
	}
}
