// ports: packages/api/src/.internal-tests/subteam.test.ts (1. Applying, 2. Required answers, 3. Closed and archived subteams, 4. Withdrawing)
package subteam_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/rpctest"
)

const why = "I ran three socials last year."

func answer(id, text string) *queryv1.SubteamServiceAnswerInput {
	return &queryv1.SubteamServiceAnswerInput{QuestionId: id, Answer: text}
}

func (r *rig) join(t *testing.T, caller, subteamID string, note *string, answers ...*queryv1.SubteamServiceAnswerInput) error {
	t.Helper()
	_, err := r.as(caller).RequestToJoin(t.Context(), connect.NewRequest(&queryv1.SubteamServiceRequestToJoinRequest{
		SubteamId: subteamID, Answers: answers, Note: note,
	}))
	return err
}

func TestApplyingNeedsAnUnlapsedMembership(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "none", "lapsed", "active")
	r.member(t, "lapsed", time.Now().Add(-day))
	r.member(t, "active", time.Now().Add(30*day))
	id := r.subteam(t, true)

	for _, who := range []string{"none", "lapsed"} {
		err := r.join(t, who, id, nil, answer("q_why", why))
		rpctest.Refused(t, who, err, connect.CodePermissionDenied, "An active membership is required to apply to a subteam.")
	}
	if n := r.count(t, `SELECT count(*) FROM subteam_application`); n != 0 || len(r.out.Sent()) != 0 {
		t.Errorf("%d applications, %d emails after the refusals", n, len(r.out.Sent()))
	}
	if err := r.join(t, "active", id, nil, answer("q_why", why)); err != nil {
		t.Errorf("active member: %v", err)
	}
}

func TestApplyingStoresEachAnswerWithItsPromptAndSendsTheReceipt(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "m")
	r.member(t, "m", time.Now().Add(30*day))
	id := r.subteam(t, true)

	note := "  Free on Fridays.  "
	res, err := r.as("m").RequestToJoin(t.Context(), connect.NewRequest(&queryv1.SubteamServiceRequestToJoinRequest{
		SubteamId: id, Note: &note,
		// A question that is not on the form is dropped, not stored loose.
		Answers: []*queryv1.SubteamServiceAnswerInput{answer("q_why", " "+why+" "), answer("q_gone", "stale")},
	}))
	if err != nil || res.Msg.Status != "pending" {
		t.Fatalf("apply: %v, %v", res, err)
	}
	var status, stored string
	var stored2 *string
	r.scan(t, `SELECT status, answers::text, note FROM subteam_application WHERE user_id = 'm'`)(&status, &stored, &stored2)
	if status != "pending" || stored2 == nil || *stored2 != "Free on Fridays." {
		t.Errorf("row = %q %v", status, stored2)
	}
	var answers string
	r.scan(t, `SELECT (answers -> 0 ->> 'prompt') || '|' || (answers -> 0 ->> 'questionId') || '|' || (answers -> 0 ->> 'answer') || '|' || jsonb_array_length(answers) FROM subteam_application`)(&answers)
	if answers != "Why events?|q_why|"+why+"|1" {
		t.Errorf("answers = %q", answers)
	}

	// The receipt goes out after the write.
	sent := r.out.Sent()
	if len(sent) != 1 || sent[0].To != "m@gatech.edu" || sent[0].Subject != "We got your application to the Events subteam" {
		t.Errorf("sent = %+v", sent)
	}
}

func TestApplyAndWithdrawInALoopStopsMailingReceipts(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "m")
	r.member(t, "m", time.Now().Add(30*day))
	id := r.subteam(t, true)
	for range 6 {
		if err := r.join(t, "m", id, nil, answer("q_why", why)); err != nil {
			t.Fatal(err)
		}
		var app string
		r.scan(t, `SELECT id FROM subteam_application WHERE user_id = 'm' AND status = 'pending'`)(&app)
		if _, err := r.as("m").Withdraw(t.Context(), connect.NewRequest(&queryv1.SubteamServiceWithdrawRequest{ApplicationId: app})); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(r.out.Sent()); n != 3 {
		t.Errorf("%d receipts for six applications", n)
	}
}

func TestApplyingTwiceTellsTheApplicantWhereTheyStand(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "m")
	r.member(t, "m", time.Now().Add(30*day))
	id := r.subteam(t, true)
	if err := r.join(t, "m", id, nil, answer("q_why", why)); err != nil {
		t.Fatal(err)
	}
	// refuses a second application while the first is pending
	err := r.join(t, "m", id, nil, answer("q_why", why))
	rpctest.Refused(t, "pending", err, connect.CodeAlreadyExists, "You have already applied to this subteam.")
	r.exec(t, `UPDATE subteam_application SET status = 'accepted'`)
	err = r.join(t, "m", id, nil, answer("q_why", why))
	rpctest.Refused(t, "accepted", err, connect.CodeAlreadyExists, "You are already on this subteam.")
	// A decided application does not block a new one: the history of who applied,
	// was turned down and applied again is the point.
	r.exec(t, `UPDATE subteam_application SET status = 'rejected'`)
	if err := r.join(t, "m", id, nil, answer("q_why", why)); err != nil {
		t.Errorf("after a rejection: %v", err)
	}
	if n := r.count(t, `SELECT count(*) FROM subteam_application`); n != 2 {
		t.Errorf("%d rows, want the old one and a new one", n)
	}
}

// The read only rules out rows committed before the transaction began, and the
// partial unique index settles a true double submit. The row lock makes that race
// rare, so the other submit is injected into the transaction itself.
func TestApplyingTurnsALostRaceIntoAConflictAndSendsNothing(t *testing.T) {
	t.Parallel()
	pool := newRig(t).pool
	r := newRigOn(t, pool, beforeExec{Pool: pool, hook: func(ctx context.Context, tx pgx.Tx, sql string) {
		if strings.HasPrefix(sql, "-- name: SubteamApplicationInsert") {
			if _, err := tx.Exec(ctx, `INSERT INTO subteam_application (subteam_id, user_id) SELECT id, 'm' FROM subteam`); err != nil {
				t.Error(err)
			}
		}
	}})
	r.users(t, "m")
	r.member(t, "m", time.Now().Add(30*day))
	id := r.subteam(t, true)

	err := r.join(t, "m", id, nil, answer("q_why", why))
	rpctest.Refused(t, "lost race", err, connect.CodeAlreadyExists, "You have already applied to this subteam.")
	if n := r.count(t, `SELECT count(*) FROM subteam_application`); n != 0 || len(r.out.Sent()) != 0 {
		t.Errorf("%d applications, %d emails", n, len(r.out.Sent()))
	}
}

func TestApplyingTwiceAtOnceLandsOnce(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "m")
	r.member(t, "m", time.Now().Add(30*day))
	id := r.subteam(t, true)

	errs := make(chan error, 4)
	for range 4 {
		go func() { errs <- r.join(t, "m", id, nil, answer("q_why", why)) }()
	}
	landed := 0
	for range 4 {
		if err := <-errs; err == nil {
			landed++
		} else if connect.CodeOf(err) != connect.CodeAlreadyExists {
			t.Errorf("a loser: %v", err)
		}
	}
	if n := r.count(t, `SELECT count(*) FROM subteam_application`); landed != 1 || n != 1 {
		t.Errorf("%d submits landed, %d rows", landed, n)
	}
}

func TestRequiredAnswers(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "m")
	r.member(t, "m", time.Now().Add(30*day))
	id := r.subteam(t, true)
	rows := func() int { return r.count(t, `SELECT count(*) FROM subteam_application`) }

	// refuses an application missing a required answer
	err := r.join(t, "m", id, nil, answer("q_extra", "Only the optional one"))
	rpctest.Refused(t, "missing", err, connect.CodeInvalidArgument, `"Why events?" needs an answer.`)
	// treats a whitespace-only answer as missing
	err = r.join(t, "m", id, nil, answer("q_why", "   "))
	rpctest.Refused(t, "blank", err, connect.CodeInvalidArgument, `"Why events?" needs an answer.`)
	// refuses an answer over the length limit
	err = r.join(t, "m", id, nil, answer("q_why", strings.Repeat("x", 2001)))
	if connect.CodeOf(err) != connect.CodeInvalidArgument || strings.Join(violations(err), "|") != "value length must be at most 2000 characters" {
		t.Errorf("long answer: %v %q", err, violations(err))
	}
	if rows() != 0 {
		t.Fatal("a refused application was stored")
	}
	// A note over 1000 is refused too, counted after trimming.
	long := " " + strings.Repeat("x", 2000) + " "
	note := strings.Repeat("n", 1001)
	err = r.join(t, "m", id, &note, answer("q_why", long))
	if connect.CodeOf(err) != connect.CodeInvalidArgument || strings.Join(violations(err), "|") != "value length must be at most 1000 characters" {
		t.Errorf("long note: %v %q", err, violations(err))
	}
	// More answers than the form can have are refused by the schema.
	many := make([]*queryv1.SubteamServiceAnswerInput, 11)
	for i := range many {
		many[i] = answer("q", "a")
	}
	if err := r.join(t, "m", id, nil, many...); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("eleven answers: %v", err)
	}
	// An answer of exactly the limit, padded with white space, is allowed, and the
	// optional question goes unanswered.
	if err := r.join(t, "m", id, nil, answer("q_why", long)); err != nil {
		t.Fatal(err)
	}
	var kept int
	r.scan(t, `SELECT jsonb_array_length(answers) FROM subteam_application`)(&kept)
	if kept != 1 {
		t.Errorf("%d answers kept", kept)
	}
}

func TestClosedAndArchivedSubteams(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "m")
	r.member(t, "m", time.Now().Add(30*day))

	// refuses an application to a closed subteam
	closed := r.subteam(t, false)
	err := r.join(t, "m", closed, nil, answer("q_why", why))
	rpctest.Refused(t, "closed", err, connect.CodeInvalidArgument, "This subteam is not taking applications.")
	// answers an archived subteam like a made-up id
	archived := r.subteam(t, true)
	r.exec(t, `UPDATE subteam SET archived_at = now() WHERE id = $1`, archived)
	err = r.join(t, "m", archived, nil, answer("q_why", why))
	rpctest.Refused(t, "archived", err, connect.CodeNotFound, "Subteam not found")
	err = r.join(t, "m", "11111111-1111-4111-8111-111111111111", nil, answer("q_why", why))
	rpctest.Refused(t, "made-up id", err, connect.CodeNotFound, "Subteam not found")
	if n := r.count(t, `SELECT count(*) FROM subteam_application`); n != 0 {
		t.Errorf("%d applications stored", n)
	}
}

func TestWithdrawingScopesToTheCallersOwnPendingApplication(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "m", "other")
	id := r.subteam(t, true)
	mine := r.apply(t, id, "m", "pending")
	withdraw := func(caller, application string) error {
		_, err := r.as(caller).Withdraw(t.Context(), connect.NewRequest(&queryv1.SubteamServiceWithdrawRequest{ApplicationId: application}))
		return err
	}

	// refuses when nothing of theirs is pending: somebody else's
	rpctest.Refused(t, "somebody else's", withdraw("other", mine), connect.CodeNotFound, "That application is no longer pending.")
	if r.status(t, mine) != "pending" {
		t.Fatal("another member withdrew it")
	}
	if err := withdraw("m", mine); err != nil {
		t.Fatal(err)
	}
	if got := r.status(t, mine); got != "withdrawn" {
		t.Errorf("status = %q", got)
	}
	// or decided on: status in the WHERE, so a withdrawal racing an accept cannot
	// undo the decision
	rpctest.Refused(t, "withdrawn", withdraw("m", mine), connect.CodeNotFound, "That application is no longer pending.")
	accepted := r.apply(t, id, "m", "accepted")
	rpctest.Refused(t, "accepted", withdraw("m", accepted), connect.CodeNotFound, "That application is no longer pending.")
	if r.status(t, accepted) != "accepted" {
		t.Error("a withdrawal undid an acceptance")
	}
}

func TestListShowsOpenSubteamsWithTheCallersApplication(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "m")
	open := r.subteam(t, true)
	r.exec(t, `UPDATE subteam SET name = 'Alpha' WHERE id = $1`, open)
	closed := r.subteam(t, false)
	archived := r.subteam(t, true)
	r.exec(t, `UPDATE subteam SET archived_at = now() WHERE id = $1`, archived)
	other := r.subteam(t, true)
	r.exec(t, `UPDATE subteam SET name = 'Beta' WHERE id = $1`, other)
	r.apply(t, open, "m", "withdrawn")
	r.apply(t, other, "m", "accepted")
	r.apply(t, closed, "m", "pending")

	res, err := r.as("m").List(t.Context(), connect.NewRequest(&queryv1.SubteamServiceListRequest{}))
	if err != nil || len(res.Msg.Items) != 2 {
		t.Fatalf("got %v, %v", res, err)
	}
	first, second := res.Msg.Items[0], res.Msg.Items[1]
	if first.Name != "Alpha" || first.MyStatus != nil || len(first.Questions) != 2 || first.Questions[0].Id != "q_why" || !first.Questions[0].Required || first.Questions[1].Required {
		t.Errorf("first = %v", first)
	}
	if second.Name != "Beta" || second.GetMyStatus() != "accepted" {
		t.Errorf("second = %v", second)
	}
}

func TestMyApplicationsLeavesWithdrawalsOut(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "m", "admin")
	id := r.subteam(t, true)
	r.exec(t, `INSERT INTO subteam_application (subteam_id, user_id, status, answers, note, decision_note, decided_at, applied_at) VALUES
		($1, 'm', 'rejected', '[{"questionId":"q_why","prompt":"Why events?","answer":"Because"}]', 'a note', 'not now', now(), now() - interval '1 day'),
		($1, 'm', 'withdrawn', '[]', NULL, NULL, NULL, now() - interval '2 days'),
		($1, 'm', 'pending', '[]', NULL, NULL, NULL, now())`, id)

	res, err := r.as("m").MyApplications(t.Context(), connect.NewRequest(&queryv1.SubteamServiceMyApplicationsRequest{}))
	if err != nil || len(res.Msg.Items) != 2 {
		t.Fatalf("got %v, %v", res, err)
	}
	if first := res.Msg.Items[0]; first.Status != "pending" || first.SubteamName != "Events" || len(first.Answers) != 0 {
		t.Errorf("newest = %v", first)
	}
	second := res.Msg.Items[1]
	if second.Status != "rejected" || second.GetNote() != "a note" || second.GetDecisionNote() != "not now" || second.DecidedAt == nil ||
		len(second.Answers) != 1 || second.Answers[0].QuestionId != "q_why" || second.Answers[0].Answer != "Because" {
		t.Errorf("older = %v", second)
	}
}
