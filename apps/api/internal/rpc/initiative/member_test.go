package initiative_test

import (
	"context"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/membership"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/rpctest"
)

// A PDF that is only its signature, as a data URI.
const pdfURI = "data:application/pdf;base64,JVBERi0xLjQK"

const msgTwoAtMost = "You can apply to 2 projects at most. Withdraw from one first."

func (r *rig) join(t *testing.T, caller, initiativeID, pitch string, resume *queryv1.InitiativeServiceResume) error {
	t.Helper()
	_, err := r.as(caller).RequestToJoin(t.Context(), connect.NewRequest(&queryv1.InitiativeServiceRequestToJoinRequest{
		InitiativeId: initiativeID, Pitch: pitch, Resume: resume,
	}))
	return err
}

func TestApplyingNeedsAnUnlapsedMembership(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "lead", "none", "lapsed", "inactive", "active")
	r.leader(t, "lead")
	r.member(t, "lapsed", time.Now().Add(-day))
	r.member(t, "inactive", time.Now().Add(30*day))
	r.exec(t, `UPDATE member SET is_active = false WHERE user_id = 'inactive'`)
	r.member(t, "active", time.Now().Add(30*day))
	id := r.initiative(t, "lead", "open", 3)

	for _, who := range []string{"none", "lapsed", "inactive"} {
		rpctest.Refused(t, who, r.join(t, who, id, "Why me", nil), connect.CodePermissionDenied, "An active membership is required to join a project.")
	}
	if err := r.join(t, "active", id, "Why me", nil); err != nil {
		t.Errorf("active member: %v", err)
	}
}

// Anything not open answers exactly as a made-up id does, so nobody learns that
// somebody pitched this idea.
func TestApplyingToAnythingNotOpenIsNotFound(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "lead", "m")
	r.leader(t, "lead")
	r.member(t, "m", time.Now().Add(30*day))
	for _, status := range []string{"draft", "proposed", "declined"} {
		err := r.join(t, "m", r.initiative(t, "lead", status, 3), "Why me", nil)
		rpctest.Refused(t, status, err, connect.CodeNotFound, notFoundIn)
	}
	archived := r.initiative(t, "lead", "open", 3)
	r.exec(t, `UPDATE initiative SET archived_at = now() WHERE id = $1`, archived)
	rpctest.Refused(t, "archived", r.join(t, "m", archived, "Why me", nil), connect.CodeNotFound, notFoundIn)
	rpctest.Refused(t, "made-up id", r.join(t, "m", "11111111-1111-4111-8111-111111111111", "Why me", nil), connect.CodeNotFound, notFoundIn)

	// A closed one is visible, so it says why.
	closed := r.initiative(t, "lead", "closed", 3)
	rpctest.Refused(t, "closed", r.join(t, "m", closed, "Why me", nil), connect.CodeInvalidArgument, "This project is not taking applications.")
}

// Until an admin opens the semester being prepared there is nothing to list or
// join, and a real id answers exactly as a made-up one does. Leaders carry on.
func TestNothingIsJoinableWhileTheSemesterIsClosed(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "lead", "m", "a")
	r.leader(t, "lead")
	r.member(t, "m", time.Now().Add(30*day))
	id := r.initiative(t, "lead", "open", 3)
	r.apply(t, id, "a", "pending")
	r.exec(t, `DELETE FROM club_project_opening`)
	term := membership.ProjectsTerm(time.Now())
	refusal := "Project applications reopen when " + membership.TermLabel(term) + " projects open."

	list := func() *queryv1.InitiativeServiceListResponse {
		t.Helper()
		res, err := r.as("m").List(t.Context(), connect.NewRequest(&queryv1.InitiativeServiceListRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg
	}
	if got := list(); len(got.Items) != 0 || got.Open || got.Term != term {
		t.Errorf("closed list = %v", got)
	}
	for _, project := range []string{id, "11111111-1111-4111-8111-111111111111"} {
		rpctest.Refused(t, project, r.join(t, "m", project, "Why me", nil), connect.CodeFailedPrecondition, refusal)
	}
	mine, err := r.as("lead").ListMine(t.Context(), connect.NewRequest(&queryv1.InitiativeServiceListMineRequest{}))
	if err != nil || len(mine.Msg.Items) != 1 || mine.Msg.Open || mine.Msg.Term != term {
		t.Errorf("leader's list = %v, %v", mine, err)
	}
	if _, err := r.as("lead").Decide(t.Context(), connect.NewRequest(&queryv1.InitiativeServiceDecideRequest{InitiativeId: id, UserId: "a", Decision: "accepted"})); err != nil {
		t.Errorf("deciding while closed: %v", err)
	}

	r.exec(t, `INSERT INTO club_project_opening (term) VALUES ($1)`, term)
	if got := list(); len(got.Items) != 1 || !got.Open || got.Term != term {
		t.Errorf("open list = %v", got)
	}
	if err := r.join(t, "m", id, "Why me", nil); err != nil {
		t.Errorf("open join: %v", err)
	}
}

func TestApplyingRefusalsAndRepeats(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "lead", "m", "a", "b")
	r.leader(t, "lead")
	r.member(t, "lead", time.Now().Add(30*day))
	r.member(t, "m", time.Now().Add(30*day))
	id := r.initiative(t, "lead", "open", 3)

	// refuses the leader applying to their own initiative
	rpctest.Refused(t, "own", r.join(t, "lead", id, "Why me", nil), connect.CodeInvalidArgument, "You already lead this project.")

	// tells a repeat applicant where they stand instead of counting them twice
	for status, message := range map[string]string{
		"pending":  "You have already applied to this project.",
		"accepted": "You are already on this project.",
		"rejected": "The leader has already decided on your application.",
	} {
		other := r.initiative(t, "lead", "open", 3)
		r.apply(t, other, "m", status)
		rpctest.Refused(t, status, r.join(t, "m", other, "Why me", nil), connect.CodeAlreadyExists, message)
	}
	// m now holds two, so somebody else applies here.
	r.member(t, "a", time.Now().Add(30*day))
	if err := r.join(t, "a", id, "Why me", nil); err != nil {
		t.Fatal(err)
	}
	rpctest.Refused(t, "double submit", r.join(t, "a", id, "Why me", nil), connect.CodeAlreadyExists, "You have already applied to this project.")
	if n := r.count(t, `SELECT count(*) FROM initiative_application WHERE initiative_id = $1`, id); n != 1 {
		t.Errorf("%d applications", n)
	}
}

func TestApplyingToAThirdProjectIsRefused(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "lead", "m", "n")
	r.leader(t, "lead")
	r.member(t, "m", time.Now().Add(30*day))
	r.member(t, "n", time.Now().Add(30*day))
	one, two, three := r.initiative(t, "lead", "open", 3), r.initiative(t, "lead", "open", 3), r.initiative(t, "lead", "open", 3)

	r.apply(t, one, "m", "pending")
	if err := r.join(t, "m", two, "Why me", nil); err != nil {
		t.Fatal(err)
	}
	rpctest.Refused(t, "two pending", r.join(t, "m", three, "Why me", nil), connect.CodeInvalidArgument, msgTwoAtMost)

	r.apply(t, one, "n", "pending")
	r.apply(t, two, "n", "accepted")
	rpctest.Refused(t, "one pending, one accepted", r.join(t, "n", three, "Why me", nil), connect.CodeInvalidArgument, msgTwoAtMost)
	// A repeat on one of the two still says where they stand.
	rpctest.Refused(t, "repeat pending", r.join(t, "n", one, "Why me", nil), connect.CodeAlreadyExists, "You have already applied to this project.")
	rpctest.Refused(t, "repeat accepted", r.join(t, "n", two, "Why me", nil), connect.CodeAlreadyExists, "You are already on this project.")

	// Applying again after withdrawing counts like a first application.
	r.apply(t, three, "m", "withdrawn")
	rpctest.Refused(t, "again after withdrawing", r.join(t, "m", three, "Why me", nil), connect.CodeInvalidArgument, msgTwoAtMost)
	if got := r.status(t, three, "m"); got != "withdrawn" {
		t.Errorf("a refused application is %s", got)
	}
}

// Withdrawn, rejected and archived applications take no place, and neither does
// leading a project.
func TestOnlyStandingApplicationsCountAgainstTheLimit(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "lead", "m")
	r.leader(t, "lead")
	r.member(t, "m", time.Now().Add(30*day))
	r.initiative(t, "m", "open", 3)
	r.apply(t, r.initiative(t, "lead", "open", 3), "m", "withdrawn")
	r.apply(t, r.initiative(t, "lead", "open", 3), "m", "rejected")
	for _, status := range []string{"pending", "accepted"} {
		archived := r.initiative(t, "lead", "closed", 3)
		r.apply(t, archived, "m", status)
		r.exec(t, `UPDATE initiative SET archived_at = now() WHERE id = $1`, archived)
	}

	for range 2 {
		if err := r.join(t, "m", r.initiative(t, "lead", "open", 3), "Why me", nil); err != nil {
			t.Fatal(err)
		}
	}
	rpctest.Refused(t, "third", r.join(t, "m", r.initiative(t, "lead", "open", 3), "Why me", nil), connect.CodeInvalidArgument, msgTwoAtMost)
}

// Two applications to different projects lock different rows, so only the lock on
// the applicant stops both passing the count. Each waits at its insert for the
// other, which without that lock arrives.
func TestApplyingToTwoProjectsAtOnceStopsAtTwo(t *testing.T) {
	t.Parallel()
	pool := newRig(t).pool
	var arrived atomic.Int32
	both := make(chan struct{})
	r := newRigOn(t, pool, beforeExec{Pool: pool, hook: func(_ context.Context, _ pgx.Tx, sql string) {
		if !strings.HasPrefix(sql, "-- name: InitiativeApplicationInsert") {
			return
		}
		if arrived.Add(1) == 2 {
			close(both)
		}
		select {
		case <-both:
		case <-time.After(time.Second):
		}
	}})
	r.users(t, "lead", "m")
	r.leader(t, "lead")
	r.member(t, "m", time.Now().Add(30*day))
	r.apply(t, r.initiative(t, "lead", "open", 3), "m", "pending")
	projects := []string{r.initiative(t, "lead", "open", 3), r.initiative(t, "lead", "open", 3)}

	var wg sync.WaitGroup
	errs := make([]error, len(projects))
	for i, id := range projects {
		wg.Go(func() { errs[i] = r.join(t, "m", id, "Why me", nil) })
	}
	wg.Wait()

	landed := 0
	for _, err := range errs {
		if err == nil {
			landed++
		} else {
			rpctest.Refused(t, "the other one", err, connect.CodeInvalidArgument, msgTwoAtMost)
		}
	}
	if n := r.count(t, `SELECT count(*) FROM initiative_application WHERE status = 'pending'`); landed != 1 || n != 2 {
		t.Errorf("%d landed, %d applications standing", landed, n)
	}
}

func TestApplyingRefusesWhenEverySeatIsTaken(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "lead", "m", "a", "b", "c")
	r.leader(t, "lead")
	r.member(t, "m", time.Now().Add(30*day))
	id := r.initiative(t, "lead", "open", 3)
	for _, u := range []string{"a", "b", "c"} {
		r.apply(t, id, u, "accepted")
	}
	rpctest.Refused(t, "full", r.join(t, "m", id, "Why me", nil), connect.CodeInvalidArgument, "This project is full.")
	// A pending or withdrawn application holds no seat.
	r.exec(t, `UPDATE initiative_application SET status = 'pending' WHERE user_id = 'c'`)
	if err := r.join(t, "m", id, "Why me", nil); err != nil {
		t.Errorf("a seat is free: %v", err)
	}
}

// The unique index still holds the row of somebody who withdrew, so a second insert
// would collide.
func TestApplyingAgainAfterWithdrawingReusesTheRow(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "lead", "m", "lead2")
	r.leader(t, "lead")
	r.member(t, "m", time.Now().Add(30*day))
	id := r.initiative(t, "lead", "open", 3)
	r.exec(t, `INSERT INTO initiative_application (initiative_id, user_id, status, pitch, decided_at, decided_by_id, resume_file_name, resume_data, withdrawn_at)
		VALUES ($1, 'm', 'withdrawn', 'old pitch', now(), 'lead2', 'old.pdf', 'data:application/pdf;base64,JVBERi0=', now())`, id)

	// Left out, the resume already on file stays.
	if err := r.join(t, "m", id, "  New pitch  ", nil); err != nil {
		t.Fatal(err)
	}
	var status, pitch, file string
	var decidedAt, decidedBy *string
	r.scan(t, `SELECT status, pitch, resume_file_name, decided_at::text, decided_by_id FROM initiative_application WHERE initiative_id = $1 AND user_id = 'm'`, id)(&status, &pitch, &file, &decidedAt, &decidedBy)
	if status != "pending" || pitch != "New pitch" || file != "old.pdf" || decidedAt != nil || decidedBy != nil {
		t.Errorf("row = %s %q %q %v %v", status, pitch, file, decidedAt, decidedBy)
	}
	if n := r.count(t, `SELECT count(*) FROM initiative_application`); n != 1 {
		t.Errorf("%d rows", n)
	}
	// Left over, the date would stand for a later withdrawal that recorded none.
	if n := r.count(t, `SELECT count(*) FROM initiative_application WHERE withdrawn_at IS NULL`); n != 1 {
		t.Error("applying again keeps the date of the withdrawal")
	}

	// Sent again, a new resume replaces it.
	r.exec(t, `UPDATE initiative_application SET status = 'withdrawn'`)
	if err := r.join(t, "m", id, "Again", &queryv1.InitiativeServiceResume{FileName: " new.pdf ", DataUrl: pdfURI}); err != nil {
		t.Fatal(err)
	}
	var data, key *string
	r.scan(t, `SELECT resume_file_name, resume_data, resume_key FROM initiative_application`)(&file, &data, &key)
	if file != "new.pdf" || data != nil || key == nil || !slices.Equal(r.files.Keys(), []string{*key}) {
		t.Errorf("resume = %q %v %v, objects %q", file, data, key, r.files.Keys())
	}
}

func TestApplyingChecksThePitchAndTheResume(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "lead", "m")
	r.leader(t, "lead")
	r.member(t, "m", time.Now().Add(30*day))
	id := r.initiative(t, "lead", "open", 3)
	pdf := func(name, uri string) *queryv1.InitiativeServiceResume {
		return &queryv1.InitiativeServiceResume{FileName: name, DataUrl: uri}
	}

	for _, tc := range []struct {
		name   string
		pitch  string
		resume *queryv1.InitiativeServiceResume
		want   []string
	}{
		{"blank pitch", "  \n", nil, []string{"Tell the leader why you want to join."}},
		{"long pitch", strings.Repeat("x", 1001), nil, []string{"value length must be at most 1000 characters"}},
		{"blank file name", "Why me", pdf(" ", pdfURI), []string{"value length must be at least 1 characters"}},
		{"not a data uri", "Why me", pdf("a.pdf", "https://example.test/a.pdf"), []string{"Your resume must be a PDF."}},
		{"declared as a png", "Why me", pdf("a.pdf", "data:image/png;base64,JVBERi0xLjQK"), []string{"Your resume must be a PDF."}},
		{"no payload", "Why me", pdf("a.pdf", "data:application/pdf;base64,"), []string{"Your resume must be a PDF."}},
	} {
		err := r.join(t, "m", id, tc.pitch, tc.resume)
		if connect.CodeOf(err) != connect.CodeInvalidArgument || strings.Join(violations(err), "|") != strings.Join(tc.want, "|") {
			t.Errorf("%s: %v %q", tc.name, err, violations(err))
		}
	}
	// The declared type is not the file's.
	for _, uri := range []string{
		"data:application/pdf;base64,SGVsbG8gd29ybGQ=", // "Hello world"
		"data:application/pdf;base64,JVBERi",           // "%PDF", one byte short of the signature
	} {
		rpctest.Refused(t, uri, r.join(t, "m", id, "Why me", pdf("a.pdf", uri)), connect.CodeInvalidArgument, "That file is not a PDF.")
	}
	// Padding counts as the end, as Buffer.from(s, "base64") reads it.
	if err := r.join(t, "m", id, "Why me", pdf("a.pdf", "data:application/pdf;base64,JVBERi0=")); err != nil {
		t.Errorf("a signature and nothing else: %v", err)
	}
	if n := r.count(t, `SELECT count(*) FROM initiative_application`); n != 1 {
		t.Errorf("%d applications stored", n)
	}
}

// The read above only rules out rows committed before the transaction began, and
// the unique index settles a true double submit. The row lock makes that race
// rare, so the other submit is injected into the transaction itself.
func TestApplyingTurnsALostRaceIntoAConflict(t *testing.T) {
	t.Parallel()
	pool := newRig(t).pool
	r := newRigOn(t, pool, beforeExec{Pool: pool, hook: func(ctx context.Context, tx pgx.Tx, sql string) {
		if strings.HasPrefix(sql, "-- name: InitiativeApplicationInsert") {
			if _, err := tx.Exec(ctx, `INSERT INTO initiative_application (initiative_id, user_id) SELECT id, 'm' FROM initiative`); err != nil {
				t.Error(err)
			}
		}
	}})
	r.users(t, "lead", "m")
	r.leader(t, "lead")
	r.member(t, "m", time.Now().Add(30*day))
	id := r.initiative(t, "lead", "open", 3)

	rpctest.Refused(t, "lost race", r.join(t, "m", id, "Why me", nil), connect.CodeAlreadyExists, "You have already applied to this project.")
	if n := r.count(t, `SELECT count(*) FROM initiative_application`); n != 0 {
		t.Errorf("%d rows after the rolled-back transaction", n)
	}
}

func TestListShowsOpenInitiativesWithTheCallersStanding(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "lead", "m", "a", "b")
	r.leader(t, "lead")
	r.exec(t, `UPDATE "user" SET name = 'Grace Hopper', image = 'https://img.test/g.png' WHERE id = 'lead'`)
	full := r.initiative(t, "lead", "open", 1)
	r.exec(t, `UPDATE initiative SET title = 'A full one' WHERE id = $1`, full)
	r.apply(t, full, "a", "accepted")
	r.apply(t, full, "m", "withdrawn")
	open := r.initiative(t, "lead", "open", 0)
	r.apply(t, open, "m", "pending")
	r.initiative(t, "lead", "draft", 0)
	r.initiative(t, "lead", "closed", 0)
	archived := r.initiative(t, "lead", "open", 0)
	r.exec(t, `UPDATE initiative SET archived_at = now() WHERE id = $1`, archived)
	// Nobody is offered the project they lead.
	r.initiative(t, "m", "open", 0)

	// Any signed-in user may look, member or not.
	res, err := r.as("m").List(t.Context(), connect.NewRequest(&queryv1.InitiativeServiceListRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	items := res.Msg.Items
	if len(items) != 2 || items[0].Id != full || items[1].Id != open {
		t.Fatalf("items = %v", items)
	}
	// withdrawn reads as no application, because re-applying is allowed.
	if a := items[0]; a.MyStatus != nil || !a.IsFull || a.Accepted != 1 || a.GetLeaderName() != "Grace Hopper" || a.GetLeaderImage() != "https://img.test/g.png" {
		t.Errorf("full one = %v", a)
	}
	if b := items[1]; b.GetMyStatus() != "pending" || b.IsFull || b.Accepted != 0 {
		t.Errorf("open one = %v", b)
	}
}

func TestMyApplicationsHidesWithdrawalsAndTheLeadersEmailUntilAccepted(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "lead", "m")
	r.leader(t, "lead")
	pending := r.initiative(t, "lead", "open", 3)
	accepted := r.initiative(t, "lead", "open", 3)
	withdrawn := r.initiative(t, "lead", "open", 3)
	r.exec(t, `INSERT INTO initiative_application (initiative_id, user_id, status, applied_at) VALUES
		($1, 'm', 'pending', now() - interval '2 hours'), ($2, 'm', 'accepted', now() - interval '1 hour'), ($3, 'm', 'withdrawn', now())`, pending, accepted, withdrawn)

	res, err := r.as("m").MyApplications(t.Context(), connect.NewRequest(&queryv1.InitiativeServiceMyApplicationsRequest{}))
	if err != nil || len(res.Msg.Items) != 2 {
		t.Fatalf("got %v, %v", res, err)
	}
	if first := res.Msg.Items[0]; first.Id != accepted || first.MyStatus != "accepted" || first.GetLeaderEmail() != "lead@gatech.edu" {
		t.Errorf("newest = %v", first)
	}
	if second := res.Msg.Items[1]; second.Id != pending || second.LeaderEmail != nil {
		t.Errorf("older = %v", second)
	}
}

func TestWithdrawIsANoOpTheSecondTime(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "lead", "m")
	r.leader(t, "lead")
	id := r.initiative(t, "lead", "open", 3)
	r.apply(t, id, "m", "accepted")
	r.exec(t, `UPDATE initiative_application SET decided_at = now(), decided_by_id = 'lead'`)
	withdraw := func() bool {
		res, err := r.as("m").Withdraw(t.Context(), connect.NewRequest(&queryv1.InitiativeServiceWithdrawRequest{InitiativeId: id}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg.Withdrawn
	}
	if !withdraw() || withdraw() {
		t.Error("the first call withdraws, the second does not")
	}
	var decidedAt, by *string
	r.scan(t, `SELECT decided_at::text, decided_by_id FROM initiative_application`)(&decidedAt, &by)
	if r.status(t, id, "m") != "withdrawn" || decidedAt != nil || by != nil {
		t.Errorf("withdrawn row keeps a decision: %v %v", decidedAt, by)
	}
	// The daily cleanup keeps a resume for a year from this.
	if n := r.count(t, `SELECT count(*) FROM initiative_application WHERE withdrawn_at > now() - interval '1 minute'`); n != 1 {
		t.Errorf("%d applications record when they were withdrawn", n)
	}
	// Nothing of another member's can be withdrawn.
	r.users(t, "x")
	res, err := r.as("x").Withdraw(t.Context(), connect.NewRequest(&queryv1.InitiativeServiceWithdrawRequest{InitiativeId: id}))
	if err != nil || res.Msg.Withdrawn {
		t.Errorf("a stranger: %v, %v", res, err)
	}
}

func TestWithdrawLeavesARejectionStanding(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "lead", "m")
	r.leader(t, "lead")
	id := r.initiative(t, "lead", "open", 3)
	r.apply(t, id, "m", "rejected")
	res, err := r.as("m").Withdraw(t.Context(), connect.NewRequest(&queryv1.InitiativeServiceWithdrawRequest{InitiativeId: id}))
	if err != nil {
		t.Fatal(err)
	}
	if got := r.status(t, id, "m"); res.Msg.Withdrawn || got != "rejected" {
		t.Errorf("withdrawn = %v, status = %q", res.Msg.Withdrawn, got)
	}
}

func TestProposing(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "m", "nobody")
	r.member(t, "m", time.Now().Add(30*day))
	propose := func(caller, title string) (*queryv1.InitiativeServiceProposeResponse, error) {
		res, err := r.as(caller).Propose(t.Context(), connect.NewRequest(&queryv1.InitiativeServiceProposeRequest{Title: title}))
		if err != nil {
			return nil, err
		}
		return res.Msg, nil
	}

	// needs an active membership to propose
	_, err := propose("nobody", "Sensor Net")
	rpctest.Refused(t, "no membership", err, connect.CodePermissionDenied, "An active membership is required to join a project.")

	// files the proposal as the row itself, proposer as leader
	got, err := propose("m", "Sensor Net")
	if err != nil || got.Status != "proposed" || got.LeaderUserId != "m" || *got.MaxMembers != 3 {
		t.Fatalf("proposed: %v, %v", got, err)
	}
	// caps a member at three waiting proposals
	for range 2 {
		if _, err := propose("m", "Sensor Net"); err != nil {
			t.Fatal(err)
		}
	}
	_, err = propose("m", "Sensor Net")
	rpctest.Refused(t, "fourth", err, connect.CodeInvalidArgument, "You already have three proposals waiting. Wait for one to be reviewed, or withdraw it.")
	// A reviewed one no longer waits.
	r.exec(t, `UPDATE initiative SET status = 'declined' WHERE id = (SELECT id FROM initiative LIMIT 1)`)
	if _, err := propose("m", "Sensor Net"); err != nil {
		t.Errorf("after a review: %v", err)
	}
}

func TestMyProposalsAndWithdrawingOne(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "m", "x")
	waiting := r.initiative(t, "m", "proposed", 0)
	approved := r.initiative(t, "m", "draft", 0)
	r.initiative(t, "x", "proposed", 0)
	withdraw := func(caller, id string) error {
		_, err := r.as(caller).WithdrawProposal(t.Context(), connect.NewRequest(&queryv1.InitiativeServiceWithdrawProposalRequest{Id: id}))
		return err
	}

	res, err := r.as("m").MyProposals(t.Context(), connect.NewRequest(&queryv1.InitiativeServiceMyProposalsRequest{}))
	if err != nil || len(res.Msg.Items) != 2 {
		t.Fatalf("got %v, %v", res, err)
	}
	// refuses to withdraw a proposal that was already reviewed: the delete is scoped
	// to status = proposed, so an approved one matches no row
	rpctest.Refused(t, "approved", withdraw("m", approved), connect.CodeNotFound, "That proposal is no longer pending.")
	rpctest.Refused(t, "somebody else's", withdraw("x", waiting), connect.CodeNotFound, "That proposal is no longer pending.")
	if err := withdraw("m", waiting); err != nil {
		t.Fatal(err)
	}
	if n := r.count(t, `SELECT count(*) FROM initiative WHERE id = $1`, waiting); n != 0 {
		t.Error("the proposal is still there")
	}
}
