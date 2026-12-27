// ports: packages/api/src/.internal-tests/reopen-grade.test.ts
package judgingadmin_test

import (
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/gen/query/v1/queryv1connect"
	"github.com/DataScience-GT/query/apps/api/internal/judging/grade"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/rpctest"
)

// reopenWorld is one graded project with two drafts beside its evaluation, the
// edition's draft placings, and a second edition with a grade of its own.
type reopenWorld struct {
	*rig
	a, b                       string
	entry, challenge           string
	judge1, judge2             string
	eval, evalOther            string
	draft1, draft2, draftOther string
}

func newReopenWorld(t *testing.T) *reopenWorld {
	t.Helper()
	r := newRig(t)
	w := &reopenWorld{rig: r, a: r.hackathon("Hacklytics 2027"), b: r.hackathon("Hacklytics 2026")}
	r.config(w.a)
	r.config(w.b)
	r.exec(`UPDATE judging_config SET state = 'open'`)
	w.entry = r.entry(w.a, "Graded")
	w.challenge = r.challenge(w.a, "General")
	otherEntry := r.entry(w.b, "Last year")
	otherChallenge := r.challenge(w.b, "General")
	for _, u := range []string{"judge_one", "judge_two"} {
		r.exec(`INSERT INTO "user" (id, email) VALUES ($1, $1 || '@example.test')`, u)
	}
	w.judge1, w.judge2 = r.judge(w.a, "judge_one"), r.judge(w.a, "judge_two")
	judgeOther := r.judge(w.b, "judge_one")

	w.eval = r.id(`INSERT INTO judging_evaluation (hackathon_id, judge_id, entry_id, challenge_id, revision, is_complete) VALUES ($1, $2, $3, $4, 2, false) RETURNING id`, w.a, w.judge1, w.entry, w.challenge)
	w.evalOther = r.id(`INSERT INTO judging_evaluation (hackathon_id, judge_id, entry_id, challenge_id, revision, is_complete) VALUES ($1, $2, $3, $4, 1, true) RETURNING id`, w.b, judgeOther, otherEntry, otherChallenge)
	draft := func(h, judge, entry, challenge string) string {
		return r.id(`INSERT INTO judging_evaluation_draft (hackathon_id, judge_id, entry_id, challenge_id, ratings, responses) VALUES ($1, $2, $3, $4, '{}', '{}') RETURNING id`, h, judge, entry, challenge)
	}
	w.draft1, w.draft2 = draft(w.a, w.judge1, w.entry, w.challenge), draft(w.a, w.judge2, w.entry, w.challenge)
	w.draftOther = draft(w.b, judgeOther, otherEntry, otherChallenge)
	for _, p := range []struct{ h, entry, scope string }{{w.a, w.entry, "overall"}, {w.a, w.entry, w.challenge}, {w.b, otherEntry, "overall"}} {
		r.exec(`INSERT INTO judging_placement (hackathon_id, entry_id, scope, placement) VALUES ($1, $2, $3, 1)`, p.h, p.entry, p.scope)
	}
	return w
}

func (w *reopenWorld) reopen(evaluation string) (*queryv1.JudgingAdminServiceReopenGradeResponse, error) {
	w.t.Helper()
	res, err := w.as("admin_user").ReopenGrade(w.t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceReopenGradeRequest{HackathonId: w.a, EvaluationId: evaluation}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func (w *reopenWorld) left() (evaluations, drafts, placings int) {
	w.t.Helper()
	return w.count(`SELECT count(*) FROM judging_evaluation`), w.count(`SELECT count(*) FROM judging_evaluation_draft`), w.count(`SELECT count(*) FROM judging_placement`)
}

func TestReopenGradeDeletesTheEvaluationAndEveryDraftForTheProjectAndChallenge(t *testing.T) {
	t.Parallel()
	w := newReopenWorld(t)
	w.organiser("admin_user")

	res, err := w.reopen(w.eval)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Reopened || res.Drafts != 2 || res.Placings != 2 {
		t.Errorf("res = %v, want reopened with 2 drafts and 2 placings", res)
	}
	// Another edition's grade, draft and placing stay.
	if evaluations, drafts, placings := w.left(); evaluations != 1 || drafts != 1 || placings != 1 {
		t.Errorf("left %d evaluations, %d drafts, %d placings; want 1 of each", evaluations, drafts, placings)
	}
	if n := w.count(`SELECT count(*) FROM judging_evaluation WHERE id = $1`, w.evalOther); n != 1 {
		t.Error("the other edition's evaluation was deleted")
	}
}

func TestReopenGradeDeletesAnEvaluationWithNoDraftBesideIt(t *testing.T) {
	t.Parallel()
	w := newReopenWorld(t)
	w.organiser("admin_user")
	w.exec(`DELETE FROM judging_evaluation_draft WHERE hackathon_id = $1`, w.a)

	res, err := w.reopen(w.eval)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Reopened || res.Drafts != 0 {
		t.Errorf("res = %v", res)
	}
}

func TestReopenGradeTakesTheDraftsAndTheProjectsGradingLockBeforeItDeletes(t *testing.T) {
	t.Parallel()
	w := newReopenWorld(t)
	w.organiser("admin_user")

	// A judge's submit holds the project's grading lock for its transaction.
	holder, err := w.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = holder.Rollback(t.Context()) }()
	if err := dbq.New(holder).GradeLockGrading(t.Context(), grade.LockKey(w.entry, w.challenge)); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() {
		_, err := w.reopen(w.eval)
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("reopened while another transaction held the grading lock: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	if evaluations, _, _ := w.left(); evaluations != 2 {
		t.Errorf("the evaluation was deleted before the lock was free")
	}
	if err := holder.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestReopenGradeWaitsForTheDraftsTheDeadlineSubmissionHolds(t *testing.T) {
	t.Parallel()
	w := newReopenWorld(t)
	w.organiser("admin_user")

	holder, err := w.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = holder.Rollback(t.Context()) }()
	if _, err := holder.Exec(t.Context(), `SELECT id FROM judging_evaluation_draft WHERE id = $1 FOR UPDATE`, w.draft1); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := w.reopen(w.eval)
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("reopened while a draft was locked: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	if err := holder.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestReopenGradeClearsTheEditionsDraftPlacingsAndNoOthers(t *testing.T) {
	t.Parallel()
	w := newReopenWorld(t)
	w.organiser("admin_user")
	if _, err := w.reopen(w.eval); err != nil {
		t.Fatal(err)
	}
	// Nothing of this edition is left to publish until results are computed again.
	if n := w.count(`SELECT count(*) FROM judging_placement WHERE hackathon_id = $1`, w.a); n != 0 {
		t.Errorf("%d placings of the edition are left", n)
	}
	if n := w.count(`SELECT count(*) FROM judging_placement WHERE hackathon_id = $1`, w.b); n != 1 {
		t.Errorf("the other edition has %d placings, want 1", n)
	}
}

func TestReopenGradeReportsNoneClearedWhenResultsWereNeverComputed(t *testing.T) {
	t.Parallel()
	w := newReopenWorld(t)
	w.organiser("admin_user")
	w.exec(`DELETE FROM judging_placement`)
	res, err := w.reopen(w.eval)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Reopened || res.Placings != 0 {
		t.Errorf("res = %v", res)
	}
}

func TestReopenGradeRefusesOnceResultsArePublishedAndDeletesNothing(t *testing.T) {
	t.Parallel()
	w := newReopenWorld(t)
	w.organiser("admin_user")
	w.exec(`UPDATE judging_placement SET published_at = now() WHERE hackathon_id = $1 AND scope = 'overall'`, w.a)

	_, err := w.reopen(w.eval)
	refused(t, "reopen after publishing", err, connect.CodeFailedPrecondition, "Results are published. Unpublish them first, then reopen the grade and compute results again.")
	if evaluations, drafts, placings := w.left(); evaluations != 2 || drafts != 3 || placings != 3 {
		t.Errorf("left %d evaluations, %d drafts, %d placings; want 2, 3 and 3", evaluations, drafts, placings)
	}
	if a := w.audits("judging.reopenGrade"); len(a) != 0 {
		t.Errorf("audit = %v", a)
	}
}

func TestReopenGradeReadsPublishedFromThePlacingsOfThisEditionOnly(t *testing.T) {
	t.Parallel()
	w := newReopenWorld(t)
	w.organiser("admin_user")
	w.exec(`UPDATE judging_placement SET published_at = now() WHERE hackathon_id = $1`, w.b)
	if _, err := w.reopen(w.eval); err != nil {
		t.Fatalf("another edition's published results blocked it: %v", err)
	}
}

func TestReopenGradeIsAllowedWhileJudgingIsClosed(t *testing.T) {
	t.Parallel()
	w := newReopenWorld(t)
	w.organiser("admin_user")
	w.exec(`UPDATE judging_config SET state = 'closed' WHERE hackathon_id = $1`, w.a)
	if res, err := w.reopen(w.eval); err != nil || !res.Reopened {
		t.Fatalf("res = %v, err = %v", res, err)
	}
}

func TestReopenGradeDoesNotReachAnEvaluationOfAnotherEditionOrOneThatIsGone(t *testing.T) {
	t.Parallel()
	w := newReopenWorld(t)
	w.organiser("admin_user")
	const gone = "That evaluation is gone. Refresh the list."

	_, err := w.reopen(w.evalOther)
	refused(t, "evaluation of another edition", err, connect.CodeNotFound, gone)
	_, err = w.reopen(uuidOf(404))
	refused(t, "evaluation that is gone", err, connect.CodeNotFound, gone)
	if evaluations, drafts, placings := w.left(); evaluations != 2 || drafts != 3 || placings != 3 {
		t.Errorf("left %d evaluations, %d drafts, %d placings; want 2, 3 and 3", evaluations, drafts, placings)
	}
}

func TestReopenGradeIsAuditedAsACriticalActionWithWhatWasDeleted(t *testing.T) {
	t.Parallel()
	w := newReopenWorld(t)
	w.organiser("admin_user")
	if _, err := w.reopen(w.eval); err != nil {
		t.Fatal(err)
	}
	a := w.audits("judging.reopenGrade")
	if len(a) != 1 || a[0].userID != "admin_user" || a[0].resourceID != w.eval || a[0].severity != "critical" {
		t.Fatalf("audit = %+v", a)
	}
	want := map[string]any{
		"hackathonId": w.a, "entryId": w.entry, "challengeId": w.challenge, "judgeId": w.judge1,
		"revision": 2.0, "wasComplete": false, "draftsDeleted": 2.0, "placingsDeleted": 2.0,
	}
	for k, v := range want {
		if a[0].metadata[k] != v {
			t.Errorf("metadata[%s] = %v, want %v", k, a[0].metadata[k], v)
		}
	}
}

func TestReopenGradeIsForAdminsOnly(t *testing.T) {
	t.Parallel()
	w := newReopenWorld(t)
	rpctest.User(t, w.pool, "hacker_user")
	for _, c := range []queryv1connect.JudgingAdminServiceClient{w.as("hacker_user"), w.staff("qa_user", "bug_tester")} {
		_, err := c.ReopenGrade(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceReopenGradeRequest{HackathonId: w.a, EvaluationId: w.eval}))
		if got := code(err); got != connect.CodePermissionDenied {
			t.Errorf("code = %v, want permission_denied", got)
		}
	}
	if evaluations, _, _ := w.left(); evaluations != 2 {
		t.Error("an evaluation was deleted")
	}
}

func TestReopenGradeRejectsIdsThatAreNotUUIDs(t *testing.T) {
	t.Parallel()
	w := newReopenWorld(t)
	w.organiser("admin_user")
	_, err := w.reopen("not-a-uuid")
	if got := code(err); got != connect.CodeInvalidArgument {
		t.Errorf("code = %v, want invalid_argument", got)
	}
}

// What goes with an evaluation: its ratings, responses and revisions, by cascade.
func TestReopenGradeTakesTheRatingsResponsesAndRevisionsWithTheEvaluation(t *testing.T) {
	t.Parallel()
	w := newReopenWorld(t)
	w.organiser("admin_user")
	item := w.ratingItem(w.a, "Craft", 0)
	response := w.id(`INSERT INTO judging_rubric_item (hackathon_id, kind, label, display_order, required, member_visibility, guest_visibility) VALUES ($1, 'response', 'Notes', 1, false, 'public', 'public') RETURNING id`, w.a)
	w.exec(`INSERT INTO judging_evaluation_rating (evaluation_id, item_id, value) VALUES ($1, $2, 4)`, w.eval, item)
	w.exec(`INSERT INTO judging_evaluation_response (evaluation_id, item_id, value) VALUES ($1, $2, 'good')`, w.eval, response)
	w.exec(`INSERT INTO judging_evaluation_revision (evaluation_id, revision, snapshot) VALUES ($1, 1, '{}')`, w.eval)

	if _, err := w.reopen(w.eval); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"judging_evaluation_rating", "judging_evaluation_response", "judging_evaluation_revision"} {
		if n := w.count(`SELECT count(*) FROM ` + pgx.Identifier{table}.Sanitize()); n != 0 {
			t.Errorf("%s has %d rows left", table, n)
		}
	}
}

func TestReopenGradeRefusesWhenNoSlotIsLeftToGradeItAgain(t *testing.T) {
	t.Parallel()
	w := newReopenWorld(t)
	schedule := w.id(`INSERT INTO judging_schedule (hackathon_id, window_start, window_end) VALUES ($1, '2020-03-01T10:00Z', '2020-03-01T18:00Z') RETURNING id`, w.a)
	room := w.id(`INSERT INTO judging_room (hackathon_id, challenge_id, name) VALUES ($1, $2, 'Table 1') RETURNING id`, w.a, w.challenge)
	w.exec(`INSERT INTO judging_appointment (schedule_id, hackathon_id, entry_id, challenge_id, room_id, starts_at, deadline_at, ends_at)
		VALUES ($1, $2, $3, $4, $5, '2020-03-01T10:00Z', '2020-03-01T10:08Z', '2020-03-01T10:10Z')`, schedule, w.a, w.entry, w.challenge, room)

	_, err := w.reopen(w.eval)
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("reopen = %v", err)
	}
	if evaluations, _, _ := w.left(); evaluations != 2 {
		t.Errorf("%d evaluations left, want both", evaluations)
	}
}
