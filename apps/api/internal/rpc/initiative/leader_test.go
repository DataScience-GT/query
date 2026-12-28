// ports: packages/api/src/.internal-tests/initiative-edge.test.ts (1. The leader role is not an edition, 2. Ownership, 3. Creating on somebody's behalf, 5. Deciding, 8. Status and archiving)
package initiative_test

import (
	"errors"
	"sync"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/emptypb"

	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/mail"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/rpctest"
)

const (
	notLeader  = "Project leader access required"
	notFoundIn = "Project not found"
)

// The leader role is a standing appointment, not an edition: the database here
// has no hackathon at all.
func TestLeaderGate(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "lead", "member", "admin")
	r.leader(t, "lead")
	rpctest.Admin(t, r.pool, "admin", "admin")
	list := func(id string) (*queryv1.InitiativeServiceListMineResponse, error) {
		res, err := r.as(id).ListMine(t.Context(), connect.NewRequest(&queryv1.InitiativeServiceListMineRequest{}))
		if err != nil {
			return nil, err
		}
		return res.Msg, nil
	}

	// lets a leader in when no hackathon exists at all
	if got, err := list("lead"); err != nil || len(got.Items) != 0 {
		t.Errorf("leader with no hackathon: %v, %v", got, err)
	}
	// refuses somebody who holds no leader row
	_, err := list("member")
	rpctest.Refused(t, "member", err, connect.CodePermissionDenied, notLeader)
	// lets an admin cover for a leader without a leader row
	if got, err := list("admin"); err != nil || len(got.Items) != 0 {
		t.Errorf("admin without a leader row: %v, %v", got, err)
	}
	// An anonymous caller never reaches the gate.
	_, err = list("")
	rpctest.Refused(t, "anonymous", err, connect.CodeUnauthenticated, "Not authenticated")
}

func TestListMineCountsApplicationsAndLeavesProposalsOut(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "lead", "other", "a", "b", "c", "admin")
	r.leader(t, "lead")
	r.leader(t, "other")
	rpctest.Admin(t, r.pool, "admin", "admin")
	mine := r.initiative(t, "lead", "open", 3)
	r.apply(t, mine, "a", "pending")
	r.apply(t, mine, "b", "accepted")
	r.apply(t, mine, "c", "withdrawn")
	r.initiative(t, "lead", "proposed", 0)
	r.initiative(t, "lead", "declined", 0)
	theirs := r.initiative(t, "other", "draft", 0)

	got, err := r.as("lead").ListMine(t.Context(), connect.NewRequest(&queryv1.InitiativeServiceListMineRequest{}))
	if err != nil || len(got.Msg.Items) != 1 {
		t.Fatalf("the leader's own: %v, %v", got, err)
	}
	item := got.Msg.Items[0]
	if item.Id != mine || item.Pending != 1 || item.Accepted != 1 || !item.IsMine || item.MaxMembers == nil || *item.MaxMembers != 3 {
		t.Errorf("item = %v", item)
	}

	// Staff see every leader's, and are not the leader of the ones they cover for.
	got, err = r.as("admin").ListMine(t.Context(), connect.NewRequest(&queryv1.InitiativeServiceListMineRequest{}))
	if err != nil || len(got.Msg.Items) != 2 {
		t.Fatalf("staff: %v, %v", got, err)
	}
	for _, i := range got.Msg.Items {
		if i.IsMine || (i.Id != mine && i.Id != theirs) {
			t.Errorf("staff item = %v", i)
		}
	}

	// An archived project has nothing left to answer.
	r.exec(t, `UPDATE initiative SET archived_at = now() WHERE id = $1`, mine)
	got, err = r.as("lead").ListMine(t.Context(), connect.NewRequest(&queryv1.InitiativeServiceListMineRequest{}))
	if err != nil || len(got.Msg.Items) != 1 || got.Msg.Items[0].Pending != 0 {
		t.Errorf("archived: %v, %v", got, err)
	}
}

func TestOwnership(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "lead", "other", "admin")
	r.leader(t, "lead")
	r.leader(t, "other")
	rpctest.Admin(t, r.pool, "admin", "admin")
	id := r.initiative(t, "lead", "open", 3)

	// hides another leader's initiative behind NOT_FOUND, not FORBIDDEN: FORBIDDEN
	// would confirm the id exists
	_, err := r.as("other").GetById(t.Context(), connect.NewRequest(&queryv1.InitiativeServiceGetByIdRequest{Id: id}))
	rpctest.Refused(t, "another leader's", err, connect.CodeNotFound, notFoundIn)
	// and so does an id nobody has
	_, err = r.as("other").GetById(t.Context(), connect.NewRequest(&queryv1.InitiativeServiceGetByIdRequest{Id: "11111111-1111-4111-8111-111111111111"}))
	rpctest.Refused(t, "made-up id", err, connect.CodeNotFound, notFoundIn)

	// lets the leader who owns it through, and an admin through to somebody else's
	for _, caller := range []string{"lead", "admin"} {
		res, err := r.as(caller).GetById(t.Context(), connect.NewRequest(&queryv1.InitiativeServiceGetByIdRequest{Id: id}))
		if err != nil || res.Msg.Initiative.Id != id {
			t.Errorf("%s: %v, %v", caller, res, err)
		}
	}

	// refuses to edit another leader's initiative, and changes nothing
	_, err = r.as("other").Update(t.Context(), connect.NewRequest(&queryv1.InitiativeServiceUpdateRequest{Id: id, Title: "Hijacked"}))
	rpctest.Refused(t, "update", err, connect.CodeNotFound, notFoundIn)
	var title string
	r.scan(t, `SELECT title FROM initiative WHERE id = $1`, id)(&title)
	if title != "Sensor Net" {
		t.Errorf("title = %q", title)
	}
}

func TestGetByIdListsApplicantsOldestFirst(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "lead", "a", "b")
	r.leader(t, "lead")
	id := r.initiative(t, "lead", "open", 3)
	r.exec(t, `INSERT INTO initiative_application (initiative_id, user_id, status, pitch, applied_at) VALUES
		($1, 'b', 'accepted', 'second', now()), ($1, 'a', 'pending', 'first', now() - interval '1 hour')`, id)

	res, err := r.as("lead").GetById(t.Context(), connect.NewRequest(&queryv1.InitiativeServiceGetByIdRequest{Id: id}))
	if err != nil || len(res.Msg.Applicants) != 2 {
		t.Fatalf("got %v, %v", res, err)
	}
	if first := res.Msg.Applicants[0]; first.UserId != "a" || first.GetPitch() != "first" || first.Email != "a@gatech.edu" {
		t.Errorf("first = %v", first)
	}
	if res.Msg.Accepted != 1 {
		t.Errorf("accepted = %d", res.Msg.Accepted)
	}
}

func TestCreate(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "lead", "other", "member", "admin")
	r.leader(t, "lead")
	r.leader(t, "other")
	rpctest.Admin(t, r.pool, "admin", "admin")
	create := func(caller string, req *queryv1.InitiativeServiceCreateRequest) (*queryv1.InitiativeServiceCreateResponse, error) {
		res, err := r.as(caller).Create(t.Context(), connect.NewRequest(req))
		if err != nil {
			return nil, err
		}
		return res.Msg, nil
	}

	// refuses an admin who names nobody: defaulting the leader to the caller stored
	// the admin as leader and put their name in front of members
	_, err := create("admin", &queryv1.InitiativeServiceCreateRequest{Title: "Sensor Net"})
	rpctest.Refused(t, "admin names nobody", err, connect.CodeInvalidArgument, "You are not a project leader. Name the leader this project belongs to.")
	// refuses naming somebody who is not a leader
	named := "member"
	_, err = create("admin", &queryv1.InitiativeServiceCreateRequest{Title: "Sensor Net", LeaderUserId: &named})
	rpctest.Refused(t, "names a non-leader", err, connect.CodeInvalidArgument, "That person is not a project leader.")
	// refuses a non-admin leader creating for someone else
	other := "other"
	_, err = create("lead", &queryv1.InitiativeServiceCreateRequest{Title: "Sensor Net", LeaderUserId: &other})
	rpctest.Refused(t, "leader for someone else", err, connect.CodePermissionDenied, "Only an admin can create a project for someone else.")
	if n := r.count(t, `SELECT count(*) FROM initiative`); n != 0 {
		t.Fatalf("%d initiatives after the refusals", n)
	}

	// creates as a draft so nothing reaches members unopened, with the default cap
	// of a team of four
	got, err := create("lead", &queryv1.InitiativeServiceCreateRequest{Title: "  Sensor Net  "})
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "draft" || got.LeaderUserId != "lead" || got.Title != "Sensor Net" || got.MaxMembers == nil || *got.MaxMembers != 3 {
		t.Errorf("created = %v", got)
	}
	// An admin may create on somebody's behalf, naming a leader.
	got, err = create("admin", &queryv1.InitiativeServiceCreateRequest{Title: "On behalf", LeaderUserId: &other})
	if err != nil || got.LeaderUserId != "other" {
		t.Errorf("on behalf: %v, %v", got, err)
	}
	// leaves an initiative uncapped when the leader clears the cap
	got, err = create("lead", &queryv1.InitiativeServiceCreateRequest{
		Title: "Reading group", Cap: &queryv1.InitiativeServiceCreateRequest_Uncapped{Uncapped: &emptypb.Empty{}},
	})
	if err != nil || got.MaxMembers != nil {
		t.Errorf("uncapped: %v, %v", got, err)
	}
	var capped *int
	r.scan(t, `SELECT max_members FROM initiative WHERE title = 'Reading group'`)(&capped)
	if capped != nil {
		t.Errorf("stored cap = %d", *capped)
	}
	// An explicit cap is kept.
	got, err = create("lead", &queryv1.InitiativeServiceCreateRequest{Title: "Six", Cap: &queryv1.InitiativeServiceCreateRequest_MaxMembers{MaxMembers: 6}})
	if err != nil || got.MaxMembers == nil || *got.MaxMembers != 6 {
		t.Errorf("capped: %v, %v", got, err)
	}
}

// What zod checked of the text after trimming it.
func TestCreateChecksTheTextAfterTrimming(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "lead")
	r.leader(t, "lead")
	long := func(n int) *string {
		s := ""
		for range n {
			s += "x"
		}
		return &s
	}
	emoji := func(n int) string { // each is two UTF-16 code units
		s := ""
		for range n {
			s += "😀"
		}
		return s
	}
	for _, tc := range []struct {
		name string
		req  *queryv1.InitiativeServiceCreateRequest
		want string
	}{
		{"blank title", &queryv1.InitiativeServiceCreateRequest{Title: " \t\n"}, "value length must be at least 1 characters"},
		{"title one over", &queryv1.InitiativeServiceCreateRequest{Title: *long(201)}, "value length must be at most 200 characters"},
		{"summary one over", &queryv1.InitiativeServiceCreateRequest{Title: "t", Summary: long(301)}, "value length must be at most 300 characters"},
		{"description one over", &queryv1.InitiativeServiceCreateRequest{Title: "t", Description: long(4001)}, "value length must be at most 4000 characters"},
		{"commitment one over", &queryv1.InitiativeServiceCreateRequest{Title: "t", Commitment: long(121)}, "value length must be at most 120 characters"},
		// 101 emoji are 101 code points and 202 UTF-16 code units.
		{"title counted in UTF-16", &queryv1.InitiativeServiceCreateRequest{Title: emoji(101)}, "value length must be at most 200 characters"},
	} {
		_, err := r.as("lead").Create(t.Context(), connect.NewRequest(tc.req))
		if connect.CodeOf(err) != connect.CodeInvalidArgument || len(violations(err)) != 1 || violations(err)[0] != tc.want {
			t.Errorf("%s: %v %q", tc.name, err, violations(err))
		}
	}
	// The limits themselves are allowed, padded with white space that is trimmed.
	req := &queryv1.InitiativeServiceCreateRequest{Title: " " + *long(200) + " ", Summary: long(300)}
	if _, err := r.as("lead").Create(t.Context(), connect.NewRequest(req)); err != nil {
		t.Errorf("at the limits: %v", err)
	}
	if _, err := r.as("lead").Create(t.Context(), connect.NewRequest(&queryv1.InitiativeServiceCreateRequest{Title: emoji(100)})); err != nil {
		t.Errorf("100 emoji: %v", err)
	}
	// A cap must be a positive number up to 500.
	for _, max := range []int32{-1, 501} {
		_, err := r.as("lead").Create(t.Context(), connect.NewRequest(&queryv1.InitiativeServiceCreateRequest{
			Title: "t", Cap: &queryv1.InitiativeServiceCreateRequest_MaxMembers{MaxMembers: max},
		}))
		if connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("cap %d: %v", max, err)
		}
	}
}

func TestUpdateWritesEveryColumn(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "lead")
	r.leader(t, "lead")
	id := r.initiative(t, "lead", "open", 3)
	r.exec(t, `UPDATE initiative SET summary = 'old', description = 'old', commitment = 'old' WHERE id = $1`, id)

	// A field the request leaves out is cleared, and a cap it leaves out is the
	// default.
	res, err := r.as("lead").Update(t.Context(), connect.NewRequest(&queryv1.InitiativeServiceUpdateRequest{Id: id, Title: "Renamed"}))
	if err != nil {
		t.Fatal(err)
	}
	if res.Msg.Title != "Renamed" || res.Msg.Summary != nil || res.Msg.Description != nil || res.Msg.Commitment != nil || *res.Msg.MaxMembers != 3 || res.Msg.Status != "open" {
		t.Errorf("updated = %v", res.Msg)
	}
	if !res.Msg.UpdatedAt.AsTime().After(res.Msg.CreatedAt.AsTime()) {
		t.Errorf("updated_at %v is not after created_at %v", res.Msg.UpdatedAt, res.Msg.CreatedAt)
	}
}

func TestStatusAndArchiving(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "lead")
	r.leader(t, "lead")
	id := r.initiative(t, "lead", "open", 3)
	setStatus := func(id, status string) error {
		_, err := r.as("lead").SetStatus(t.Context(), connect.NewRequest(&queryv1.InitiativeServiceSetStatusRequest{Id: id, Status: status}))
		return err
	}
	archive := func(archived bool) (*queryv1.InitiativeServiceSetArchivedResponse, error) {
		res, err := r.as("lead").SetArchived(t.Context(), connect.NewRequest(&queryv1.InitiativeServiceSetArchivedRequest{Id: id, Archived: archived}))
		if err != nil {
			return nil, err
		}
		return res.Msg, nil
	}

	if err := setStatus(id, "closed"); err != nil {
		t.Fatal(err)
	}
	// shuts the door when archiving
	got, err := archive(true)
	if err != nil || got.ArchivedAt == nil {
		t.Fatalf("archive: %v, %v", got, err)
	}
	var status string
	r.scan(t, `SELECT status FROM initiative WHERE id = $1`, id)(&status)
	if status != "closed" {
		t.Errorf("status after archiving = %q", status)
	}
	// refuses a status change while archived
	rpctest.Refused(t, "archived", setStatus(id, "open"), connect.CodeInvalidArgument, "Restore this project before changing its status.")
	// Restoring does not re-open it.
	got, err = archive(false)
	if err != nil || got.ArchivedAt != nil {
		t.Fatalf("restore: %v, %v", got, err)
	}
	r.scan(t, `SELECT status FROM initiative WHERE id = $1`, id)(&status)
	if status != "closed" {
		t.Errorf("status after restoring = %q", status)
	}
	if err := setStatus(id, "open"); err != nil {
		t.Errorf("reopen: %v", err)
	}
	// A proposal goes live only through ReviewProposal.
	for _, s := range []string{"proposed", "declined"} {
		p := r.initiative(t, "lead", s, 0)
		rpctest.Refused(t, s, setStatus(p, "open"), connect.CodeInvalidArgument, "This proposal has not been approved yet.")
	}
}

func TestApplicantResume(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "lead", "other", "a", "b")
	r.leader(t, "lead")
	r.leader(t, "other")
	id := r.initiative(t, "lead", "open", 3)
	r.apply(t, id, "a", "pending")
	r.apply(t, id, "b", "pending")
	r.exec(t, `UPDATE initiative_application SET resume_data = 'data:application/pdf;base64,JVBERi0=', resume_file_name = NULL WHERE user_id = 'a'`)
	get := func(caller, user string) (*queryv1.InitiativeServiceApplicantResumeResponse, error) {
		res, err := r.as(caller).ApplicantResume(t.Context(), connect.NewRequest(&queryv1.InitiativeServiceApplicantResumeRequest{InitiativeId: id, UserId: user}))
		if err != nil {
			return nil, err
		}
		return res.Msg, nil
	}

	got, err := get("lead", "a")
	if err != nil || got.FileName != "resume.pdf" || got.DataUrl != "data:application/pdf;base64,JVBERi0=" {
		t.Errorf("resume = %v, %v", got, err)
	}
	_, err = get("lead", "b")
	rpctest.Refused(t, "no resume", err, connect.CodeNotFound, "No resume on this application.")
	_, err = get("lead", "nobody")
	rpctest.Refused(t, "no application", err, connect.CodeNotFound, "No resume on this application.")
	_, err = get("other", "a")
	rpctest.Refused(t, "another leader's", err, connect.CodeNotFound, notFoundIn)
}

func TestDecide(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "lead", "other", "a", "b", "c")
	r.leader(t, "lead")
	r.leader(t, "other")
	decide := func(caller, id, user, decision string) (string, error) {
		res, err := r.as(caller).Decide(t.Context(), connect.NewRequest(&queryv1.InitiativeServiceDecideRequest{InitiativeId: id, UserId: user, Decision: decision}))
		if err != nil {
			return "", err
		}
		return res.Msg.Status, nil
	}

	// refuses to decide on somebody who withdrew
	id := r.initiative(t, "lead", "open", 3)
	r.apply(t, id, "a", "withdrawn")
	_, err := decide("lead", id, "a", "accepted")
	rpctest.Refused(t, "withdrew", err, connect.CodeInvalidArgument, "They withdrew their application.")
	// and one who never applied
	_, err = decide("lead", id, "b", "accepted")
	rpctest.Refused(t, "never applied", err, connect.CodeNotFound, "That member has not applied.")
	// refuses a leader deciding on another leader's applicant
	r.apply(t, id, "b", "pending")
	_, err = decide("other", id, "b", "accepted")
	rpctest.Refused(t, "another leader's", err, connect.CodeNotFound, notFoundIn)
	if got := r.status(t, id, "b"); got != "pending" {
		t.Fatalf("status after the refusals = %q", got)
	}

	// A decision moves the application, stamps it, and tells the applicant.
	if got, err := decide("lead", id, "b", "accepted"); err != nil || got != "accepted" {
		t.Fatalf("accept: %q, %v", got, err)
	}
	var by *string
	var decidedAt *string
	r.scan(t, `SELECT decided_by_id, decided_at::text FROM initiative_application WHERE initiative_id = $1 AND user_id = 'b'`, id)(&by, &decidedAt)
	if by == nil || *by != "lead" || decidedAt == nil {
		t.Errorf("decided by %v at %v", by, decidedAt)
	}
	sent := r.out.Sent()
	if len(sent) != 1 || sent[0].To != "b@gatech.edu" || sent[0].Subject != "You're in: the Sensor Net project" {
		t.Fatalf("sent = %+v", sent)
	}

	// makes a repeat of the same decision a no-op: two officers on the same queue
	// must not restamp decided_at or send a second email
	var again *string
	if got, err := decide("lead", id, "b", "accepted"); err != nil || got != "accepted" {
		t.Fatalf("repeat: %q, %v", got, err)
	}
	r.scan(t, `SELECT decided_at::text FROM initiative_application WHERE initiative_id = $1 AND user_id = 'b'`, id)(&again)
	if *again != *decidedAt || len(r.out.Sent()) != 1 {
		t.Errorf("decided_at %s then %s, %d emails", *decidedAt, *again, len(r.out.Sent()))
	}

	// A rejection can be taken back, and an acceptance revoked and the seat returned.
	if got, err := decide("lead", id, "b", "rejected"); err != nil || got != "rejected" {
		t.Errorf("revoke: %q, %v", got, err)
	}
	sent = r.out.Sent()
	if len(sent) != 2 || sent[1].Subject != "An update on the Sensor Net project" {
		t.Errorf("sent = %+v", sent)
	}
}

func TestDecideEnforcesTheCap(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "lead", "a", "b", "c")
	r.leader(t, "lead")
	id := r.initiative(t, "lead", "open", 2)
	r.apply(t, id, "a", "accepted")
	r.apply(t, id, "b", "accepted")
	r.apply(t, id, "c", "pending")
	decide := func(decision string) error {
		_, err := r.as("lead").Decide(t.Context(), connect.NewRequest(&queryv1.InitiativeServiceDecideRequest{InitiativeId: id, UserId: "c", Decision: decision}))
		return err
	}

	// refuses an acceptance that would exceed the cap
	rpctest.Refused(t, "full", decide("accepted"), connect.CodeInvalidArgument, "This project is full.")
	// lets a rejection through when the initiative is full: the cap only bounds
	// acceptances
	if err := decide("rejected"); err != nil {
		t.Errorf("reject when full: %v", err)
	}
}

func TestDecideHoldsTheApplicantsLimitAfterARejection(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "lead", "a")
	r.leader(t, "lead")
	id := r.initiative(t, "lead", "open", 3)
	r.apply(t, id, "a", "rejected")
	r.apply(t, r.initiative(t, "lead", "open", 3), "a", "accepted")
	r.apply(t, r.initiative(t, "lead", "open", 3), "a", "pending")

	_, err := r.as("lead").Decide(t.Context(), connect.NewRequest(&queryv1.InitiativeServiceDecideRequest{InitiativeId: id, UserId: "a", Decision: "accepted"}))
	rpctest.Refused(t, "at the limit", err, connect.CodeInvalidArgument, "They are already on or applying to 2 projects.")
}

// Two leaders accept the last seat at once: decisions on one initiative are
// serialised on its row, so only one of them gets it.
func TestDecideHoldsTheLastSeatAgainstConcurrentAccepts(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "lead", "a", "b", "c", "d")
	r.leader(t, "lead")
	id := r.initiative(t, "lead", "open", 1)
	applicants := []string{"a", "b", "c", "d"}
	for _, u := range applicants {
		r.apply(t, id, u, "pending")
	}

	var wg sync.WaitGroup
	errs := make([]error, len(applicants))
	for i, u := range applicants {
		wg.Go(func() {
			_, errs[i] = r.as("lead").Decide(t.Context(), connect.NewRequest(&queryv1.InitiativeServiceDecideRequest{InitiativeId: id, UserId: u, Decision: "accepted"}))
		})
	}
	wg.Wait()

	won := 0
	for _, err := range errs {
		if err == nil {
			won++
		} else {
			rpctest.Refused(t, "late accept", err, connect.CodeInvalidArgument, "This project is full.")
		}
	}
	if accepted := r.count(t, `SELECT count(*) FROM initiative_application WHERE status = 'accepted'`); won != 1 || accepted != 1 {
		t.Errorf("%d accepts succeeded, %d rows accepted; want one seat", won, accepted)
	}
}

// A mail provider that is down must not undo a decision that has been made.
func TestDecideStandsWhenTheEmailFails(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "lead", "a")
	r.leader(t, "lead")
	id := r.initiative(t, "lead", "open", 3)
	r.apply(t, id, "a", "pending")
	r.out.Fail = func(mail.Email) error { return errors.New("smtp: connection refused") }

	res, err := r.as("lead").Decide(t.Context(), connect.NewRequest(&queryv1.InitiativeServiceDecideRequest{InitiativeId: id, UserId: "a", Decision: "accepted"}))
	if err != nil || res.Msg.Status != "accepted" {
		t.Fatalf("decide: %v, %v", res, err)
	}
	if got := r.status(t, id, "a"); got != "accepted" || len(r.out.Sent()) != 0 {
		t.Errorf("status %q, %d emails", got, len(r.out.Sent()))
	}
}
