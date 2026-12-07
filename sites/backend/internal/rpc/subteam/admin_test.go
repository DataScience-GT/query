// ports: packages/api/src/.internal-tests/subteam.test.ts (5. Review is staff-only, 6. Bug testers read, never write)
package subteam_test

import (
	"strings"
	"testing"

	"connectrpc.com/connect"

	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/rpctest"
)

const (
	notAdmin     = "Admin access required"
	readOnlyRole = "Bug testers have read-only access. Ask an admin to make this change."
)

func (r *rig) decide(t *testing.T, caller, application, decision string, note *string) (string, error) {
	t.Helper()
	res, err := r.as(caller).Decide(t.Context(), connect.NewRequest(&queryv1.SubteamServiceDecideRequest{ApplicationId: application, Decision: decision, Note: note}))
	if err != nil {
		return "", err
	}
	return res.Msg.Status, nil
}

func TestEveryAdminMethodRefusesAMember(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "m", "vol")
	rpctest.Admin(t, r.pool, "vol", "volunteer")
	id := r.subteam(t, true)
	application := r.apply(t, id, "m", "pending")
	ctx := t.Context()

	calls := map[string]func(c string) error{
		"AdminList": func(c string) error {
			_, err := r.as(c).AdminList(ctx, connect.NewRequest(&queryv1.SubteamServiceAdminListRequest{}))
			return err
		},
		"Create": func(c string) error {
			_, err := r.as(c).Create(ctx, connect.NewRequest(&queryv1.SubteamServiceCreateRequest{Name: "Marketing"}))
			return err
		},
		"Update": func(c string) error {
			_, err := r.as(c).Update(ctx, connect.NewRequest(&queryv1.SubteamServiceUpdateRequest{Id: id, Name: "Events"}))
			return err
		},
		"SetArchived": func(c string) error {
			_, err := r.as(c).SetArchived(ctx, connect.NewRequest(&queryv1.SubteamServiceSetArchivedRequest{Id: id, Archived: true}))
			return err
		},
		"Applicants": func(c string) error {
			_, err := r.as(c).Applicants(ctx, connect.NewRequest(&queryv1.SubteamServiceApplicantsRequest{SubteamId: id}))
			return err
		},
		"Roster": func(c string) error {
			_, err := r.as(c).Roster(ctx, connect.NewRequest(&queryv1.SubteamServiceRosterRequest{SubteamId: id}))
			return err
		},
		"Decide": func(c string) error {
			_, err := r.decide(t, c, application, "accepted", nil)
			return err
		},
		"RemoveMember": func(c string) error {
			_, err := r.as(c).RemoveMember(ctx, connect.NewRequest(&queryv1.SubteamServiceRemoveMemberRequest{ApplicationId: application}))
			return err
		},
	}
	// refuses a member every admin method, and a volunteer, who holds an admins row
	// but is not staff
	for name, call := range calls {
		for _, who := range []string{"m", "vol"} {
			rpctest.Refused(t, name+" as "+who, call(who), connect.CodePermissionDenied, notAdmin)
		}
	}
	if r.status(t, application) != "pending" || r.count(t, `SELECT count(*) FROM subteam`) != 1 || len(r.out.Sent()) != 0 {
		t.Error("a refused call changed something")
	}
}

func TestCreateNamesNewQuestionsAndKeepsGivenIds(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "admin")
	rpctest.Admin(t, r.pool, "admin", "admin")
	keep, dup := "keep_me", "keep_me"
	blank := ""

	res, err := r.as("admin").Create(t.Context(), connect.NewRequest(&queryv1.SubteamServiceCreateRequest{
		Name: " Marketing ", Summary: &blank,
		Questions: []*queryv1.SubteamServiceQuestionInput{
			{Prompt: "Show us something you made", Required: true},
			{Id: &keep, Prompt: " Portfolio link ", Required: false},
			{Id: &dup, Prompt: "Repeats an id", Required: false},
		},
	}))
	if err != nil {
		t.Fatal(err)
	}
	// closed until somebody opens it, and an empty summary is none
	if res.Msg.Name != "Marketing" || res.Msg.IsOpen || res.Msg.Summary != nil || res.Msg.GetCreatedById() != "admin" || len(res.Msg.Questions) != 3 {
		t.Fatalf("created = %v", res.Msg)
	}
	q := res.Msg.Questions
	uuid := func(s string) bool { return len(s) == 36 && s[14] == '4' && strings.Contains("89ab", s[19:20]) }
	if !uuid(q[0].Id) || !q[0].Required || q[1].Id != "keep_me" || q[1].Prompt != "Portfolio link" || !uuid(q[2].Id) || q[2].Id == q[0].Id {
		t.Errorf("questions = %v", q)
	}
	var stored string
	r.scan(t, `SELECT questions -> 1 ->> 'prompt' FROM subteam`)(&stored)
	if stored != "Portfolio link" {
		t.Errorf("stored prompt = %q", stored)
	}
}

func TestCreateAndUpdateCheckTheForm(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "admin")
	rpctest.Admin(t, r.pool, "admin", "admin")
	id := r.subteam(t, true)
	tooMany := make([]*queryv1.SubteamServiceQuestionInput, 11)
	for i := range tooMany {
		tooMany[i] = &queryv1.SubteamServiceQuestionInput{Prompt: "Why?"}
	}
	blankID := "  "

	for _, tc := range []struct {
		name string
		req  *queryv1.SubteamServiceCreateRequest
		want string
	}{
		{"blank name", &queryv1.SubteamServiceCreateRequest{Name: " "}, "Give the subteam a name."},
		{"long name", &queryv1.SubteamServiceCreateRequest{Name: strings.Repeat("n", 121)}, "value length must be at most 120 characters"},
		{"long summary", &queryv1.SubteamServiceCreateRequest{Name: "n", Summary: ptr(strings.Repeat("s", 301))}, "value length must be at most 300 characters"},
		{"long description", &queryv1.SubteamServiceCreateRequest{Name: "n", Description: ptr(strings.Repeat("d", 4001))}, "value length must be at most 4000 characters"},
		{"blank prompt", &queryv1.SubteamServiceCreateRequest{Name: "n", Questions: []*queryv1.SubteamServiceQuestionInput{{Prompt: " "}}}, "Every question needs a prompt."},
		{"long prompt", &queryv1.SubteamServiceCreateRequest{Name: "n", Questions: []*queryv1.SubteamServiceQuestionInput{{Prompt: strings.Repeat("p", 301)}}}, "value length must be at most 300 characters"},
		{"blank id", &queryv1.SubteamServiceCreateRequest{Name: "n", Questions: []*queryv1.SubteamServiceQuestionInput{{Id: &blankID, Prompt: "p"}}}, "value length must be at least 1 characters"},
		{"eleven questions", &queryv1.SubteamServiceCreateRequest{Name: "n", Questions: tooMany}, "A subteam can ask at most 10 questions."},
	} {
		_, err := r.as("admin").Create(t.Context(), connect.NewRequest(tc.req))
		if connect.CodeOf(err) != connect.CodeInvalidArgument || strings.Join(violations(err), "|") != tc.want {
			t.Errorf("%s: %v %q", tc.name, err, violations(err))
		}
		_, err = r.as("admin").Update(t.Context(), connect.NewRequest(&queryv1.SubteamServiceUpdateRequest{
			Id: id, Name: tc.req.Name, Summary: tc.req.Summary, Description: tc.req.Description, Questions: tc.req.Questions,
		}))
		if connect.CodeOf(err) != connect.CodeInvalidArgument || strings.Join(violations(err), "|") != tc.want {
			t.Errorf("update, %s: %v %q", tc.name, err, violations(err))
		}
	}
	// Ten questions are fine.
	if _, err := r.as("admin").Create(t.Context(), connect.NewRequest(&queryv1.SubteamServiceCreateRequest{Name: "n", Questions: tooMany[:10]})); err != nil {
		t.Errorf("ten questions: %v", err)
	}
}

func ptr[T any](v T) *T { return &v }

func TestUpdateKeepsAQuestionsIdAndRefusesOpeningAnArchivedSubteam(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "admin")
	rpctest.Admin(t, r.pool, "admin", "admin")
	id := r.subteam(t, true)
	r.exec(t, `UPDATE subteam SET summary = 'old', description = 'old' WHERE id = $1`, id)
	keep := "q_why"

	res, err := r.as("admin").Update(t.Context(), connect.NewRequest(&queryv1.SubteamServiceUpdateRequest{
		Id: id, Name: "Events team", IsOpen: true,
		Questions: []*queryv1.SubteamServiceQuestionInput{{Id: &keep, Prompt: "Why us?", Required: true}},
	}))
	if err != nil {
		t.Fatal(err)
	}
	// A question that keeps its id keeps the answers already given to it, and a
	// field left out is cleared.
	if res.Msg.Name != "Events team" || res.Msg.Summary != nil || res.Msg.Description != nil || len(res.Msg.Questions) != 1 || res.Msg.Questions[0].Id != "q_why" || res.Msg.Questions[0].Prompt != "Why us?" {
		t.Errorf("updated = %v", res.Msg)
	}
	if !res.Msg.UpdatedAt.AsTime().After(res.Msg.CreatedAt.AsTime()) {
		t.Errorf("updated_at %v is not after created_at %v", res.Msg.UpdatedAt, res.Msg.CreatedAt)
	}

	r.exec(t, `UPDATE subteam SET archived_at = now(), is_open = false WHERE id = $1`, id)
	_, err = r.as("admin").Update(t.Context(), connect.NewRequest(&queryv1.SubteamServiceUpdateRequest{Id: id, Name: "Events", IsOpen: true}))
	rpctest.Refused(t, "open while archived", err, connect.CodeInvalidArgument, "Restore this subteam before opening it.")
	if _, err = r.as("admin").Update(t.Context(), connect.NewRequest(&queryv1.SubteamServiceUpdateRequest{Id: id, Name: "Events"})); err != nil {
		t.Errorf("rename while archived: %v", err)
	}
	_, err = r.as("admin").Update(t.Context(), connect.NewRequest(&queryv1.SubteamServiceUpdateRequest{Id: "11111111-1111-4111-8111-111111111111", Name: "x"}))
	rpctest.Refused(t, "made-up id", err, connect.CodeNotFound, "Subteam not found")
}

func TestArchivingShutsTheDoorAndRestoringDoesNotReopenIt(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "admin", "m")
	rpctest.Admin(t, r.pool, "admin", "admin")
	id := r.subteam(t, true)
	r.apply(t, id, "m", "accepted")
	archive := func(archived bool) *queryv1.SubteamServiceSetArchivedResponse {
		res, err := r.as("admin").SetArchived(t.Context(), connect.NewRequest(&queryv1.SubteamServiceSetArchivedRequest{Id: id, Archived: archived}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg
	}
	open := func() (open bool) {
		r.scan(t, `SELECT is_open FROM subteam WHERE id = $1`, id)(&open)
		return open
	}

	if got := archive(true); got.Id != id || got.ArchivedAt == nil || open() {
		t.Errorf("archived: %v, open %v", got, open())
	}
	if got := archive(false); got.ArchivedAt != nil || open() {
		t.Errorf("restored: %v, open %v", got, open())
	}
	// Soft: the row and every application to it stay.
	if n := r.count(t, `SELECT count(*) FROM subteam_application`); n != 1 {
		t.Errorf("%d applications", n)
	}
	_, err := r.as("admin").SetArchived(t.Context(), connect.NewRequest(&queryv1.SubteamServiceSetArchivedRequest{Id: "11111111-1111-4111-8111-111111111111", Archived: true}))
	rpctest.Refused(t, "made-up id", err, connect.CodeNotFound, "Subteam not found")
}

func TestAdminListCountsWhatWaitsAndWhatIsAccepted(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "admin", "a", "b", "c")
	rpctest.Admin(t, r.pool, "admin", "admin")
	id := r.subteam(t, true)
	empty := r.subteam(t, false)
	r.exec(t, `UPDATE subteam SET name = 'Zeta' WHERE id = $1`, empty)
	r.apply(t, id, "a", "pending")
	r.apply(t, id, "b", "accepted")
	r.apply(t, id, "c", "rejected")

	res, err := r.as("admin").AdminList(t.Context(), connect.NewRequest(&queryv1.SubteamServiceAdminListRequest{}))
	if err != nil || len(res.Msg.Items) != 2 {
		t.Fatalf("got %v, %v", res, err)
	}
	if first := res.Msg.Items[0]; first.Id != id || first.Pending != 1 || first.Accepted != 1 || len(first.Questions) != 2 || !first.IsOpen {
		t.Errorf("first = %v", first)
	}
	if second := res.Msg.Items[1]; second.Id != empty || second.Pending != 0 || second.Accepted != 0 || second.IsOpen {
		t.Errorf("second = %v", second)
	}
}

func TestDecidingAcceptsAPendingApplicationAndTellsTheApplicant(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "admin", "m")
	rpctest.Admin(t, r.pool, "admin", "admin")
	id := r.subteam(t, true)
	application := r.apply(t, id, "m", "pending")

	note := " Welcome aboard. "
	got, err := r.decide(t, "admin", application, "accepted", &note)
	if err != nil || got != "accepted" {
		t.Fatalf("decide: %q, %v", got, err)
	}
	var by, stored string
	r.scan(t, `SELECT decided_by_id, decision_note FROM subteam_application WHERE id = $1`, application)(&by, &stored)
	if by != "admin" || stored != "Welcome aboard." || r.status(t, application) != "accepted" {
		t.Errorf("decided by %q, note %q", by, stored)
	}
	sent := r.out.Sent()
	if len(sent) != 1 || sent[0].To != "m@gatech.edu" || sent[0].Subject != "You're in: Events" || sent[0].Paragraphs[len(sent[0].Paragraphs)-1] != "Welcome aboard." {
		t.Errorf("sent = %+v", sent)
	}
}

func TestDecidingARejectionAndItsLimits(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "admin", "m")
	rpctest.Admin(t, r.pool, "admin", "admin")
	id := r.subteam(t, true)
	application := r.apply(t, id, "m", "pending")

	blank := "   "
	if got, err := r.decide(t, "admin", application, "rejected", &blank); err != nil || got != "rejected" {
		t.Fatalf("reject: %q, %v", got, err)
	}
	var note *string
	r.scan(t, `SELECT decision_note FROM subteam_application WHERE id = $1`, application)(&note)
	sent := r.out.Sent()
	if note != nil || len(sent) != 1 || sent[0].Subject != "An update on Events" || len(sent[0].Paragraphs) != 2 {
		t.Errorf("note %v, sent %+v", note, sent)
	}

	// refuses to decide twice, and sends nothing
	_, err := r.decide(t, "admin", application, "accepted", nil)
	rpctest.Refused(t, "twice", err, connect.CodeInvalidArgument, "That application has already been decided.")
	withdrawn := r.apply(t, id, "m", "withdrawn")
	_, err = r.decide(t, "admin", withdrawn, "accepted", nil)
	rpctest.Refused(t, "withdrawn", err, connect.CodeInvalidArgument, "They withdrew their application.")
	_, err = r.decide(t, "admin", "11111111-1111-4111-8111-111111111111", "accepted", nil)
	rpctest.Refused(t, "made-up id", err, connect.CodeNotFound, "Application not found.")
	if r.status(t, application) != "rejected" || len(r.out.Sent()) != 1 {
		t.Error("a refused decision changed something")
	}
	// An archived subteam is restored first.
	r.exec(t, `UPDATE subteam SET archived_at = now()`)
	pending := r.apply(t, id, "admin", "pending")
	_, err = r.decide(t, "admin", pending, "accepted", nil)
	rpctest.Refused(t, "archived", err, connect.CodeInvalidArgument, "Restore this subteam before deciding on applications.")

	note2 := strings.Repeat("n", 1001)
	r.exec(t, `UPDATE subteam SET archived_at = NULL`)
	_, err = r.decide(t, "admin", pending, "accepted", &note2)
	if connect.CodeOf(err) != connect.CodeInvalidArgument || strings.Join(violations(err), "|") != "value length must be at most 1000 characters" {
		t.Errorf("long note: %v %q", err, violations(err))
	}
}

// Two admins deciding at once both pass the read, and only one of them may apply,
// and send the email.
func TestDecidingAtOnceAppliesOnceAndSendsOneEmail(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "admin", "m")
	rpctest.Admin(t, r.pool, "admin", "admin")
	application := r.apply(t, r.subteam(t, true), "m", "pending")

	errs := make(chan error, 4)
	for _, decision := range []string{"accepted", "rejected", "accepted", "rejected"} {
		go func() {
			_, err := r.decide(t, "admin", application, decision, nil)
			errs <- err
		}()
	}
	won := 0
	for range 4 {
		if err := <-errs; err == nil {
			won++
		} else {
			rpctest.Refused(t, "loser", err, connect.CodeInvalidArgument, "That application has already been decided.")
		}
	}
	if won != 1 || len(r.out.Sent()) != 1 {
		t.Errorf("%d decisions applied, %d emails", won, len(r.out.Sent()))
	}
}

func TestRemovingAMemberKeepsTheRow(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "admin", "m", "p")
	rpctest.Admin(t, r.pool, "admin", "admin")
	id := r.subteam(t, true)
	member := r.apply(t, id, "m", "accepted")
	pending := r.apply(t, id, "p", "pending")
	remove := func(application string, note *string) error {
		_, err := r.as("admin").RemoveMember(t.Context(), connect.NewRequest(&queryv1.SubteamServiceRemoveMemberRequest{ApplicationId: application, Note: note}))
		return err
	}

	// Only somebody on the roster can come off it.
	rpctest.Refused(t, "pending", remove(pending, nil), connect.CodeNotFound, "They are not on this subteam.")
	note := "Moved away."
	if err := remove(member, &note); err != nil {
		t.Fatal(err)
	}
	var by, stored string
	r.scan(t, `SELECT decided_by_id, decision_note FROM subteam_application WHERE id = $1`, member)(&by, &stored)
	if r.status(t, member) != "removed" || by != "admin" || stored != "Moved away." || r.count(t, `SELECT count(*) FROM subteam_application`) != 2 {
		t.Errorf("removed row: %q %q", by, stored)
	}
	rpctest.Refused(t, "again", remove(member, nil), connect.CodeNotFound, "They are not on this subteam.")
}

func TestApplicantsFilterAndCount(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "admin", "ada", "bob", "c_d", "cxd")
	rpctest.Admin(t, r.pool, "admin", "admin")
	r.exec(t, `UPDATE "user" SET name = 'Ada Lovelace' WHERE id = 'ada'`)
	r.exec(t, `UPDATE "user" SET name = '100% Bob' WHERE id = 'bob'`)
	id := r.subteam(t, true)
	other := r.subteam(t, true)
	r.exec(t, `INSERT INTO subteam_application (subteam_id, user_id, status, answers, applied_at) VALUES
		($1, 'ada', 'pending', '[{"questionId":"q_why","prompt":"Why events?","answer":"Fun"}]', now() - interval '3 hours'),
		($1, 'bob', 'accepted', '[]', now() - interval '2 hours'),
		($1, 'c_d', 'rejected', '[]', now() - interval '1 hour'),
		($1, 'cxd', 'withdrawn', '[]', now()),
		($2, 'ada', 'pending', '[]', now())`, id, other)
	applicants := func(status, search *string) *queryv1.SubteamServiceApplicantsResponse {
		res, err := r.as("admin").Applicants(t.Context(), connect.NewRequest(&queryv1.SubteamServiceApplicantsRequest{SubteamId: id, Status: status, Search: search}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg
	}
	ids := func(res *queryv1.SubteamServiceApplicantsResponse) string {
		var users []string
		for _, a := range res.Applicants {
			users = append(users, a.UserId)
		}
		return strings.Join(users, ",")
	}

	all := applicants(nil, nil)
	if got := ids(all); got != "ada,bob,c_d,cxd" {
		t.Errorf("oldest first, got %s", got)
	}
	if a := all.Applicants[0]; a.GetName() != "Ada Lovelace" || a.Email != "ada@gatech.edu" || len(a.Answers) != 1 || a.Answers[0].Answer != "Fun" {
		t.Errorf("first = %v", a)
	}
	// The counts are unfiltered, so the filter chips can say how many each holds.
	want := &queryv1.SubteamServiceCounts{Pending: 1, Accepted: 1, Rejected: 1, Withdrawn: 1}
	if c := applicants(ptr("accepted"), nil).Counts; c.Pending != want.Pending || c.Accepted != 1 || c.Rejected != 1 || c.Withdrawn != 1 || c.Removed != 0 {
		t.Errorf("counts = %v", c)
	}
	if got := ids(applicants(ptr("accepted"), nil)); got != "bob" {
		t.Errorf("status filter: %s", got)
	}
	for search, want := range map[string]string{
		"lovelace": "ada", // the name, in any case
		"BOB@":     "bob", // the email
		"100%":     "bob", // % is not a wildcard
		"c_d":      "c_d", // _ is not a wildcard
		"  ada  ":  "ada", // trimmed
		"   ":      "ada,bob,c_d,cxd",
		"nobody":   "",
	} {
		if got := ids(applicants(nil, ptr(search))); got != want {
			t.Errorf("search %q: %s, want %s", search, got, want)
		}
	}
	_, err := r.as("admin").Applicants(t.Context(), connect.NewRequest(&queryv1.SubteamServiceApplicantsRequest{SubteamId: id, Search: ptr(strings.Repeat("s", 101))}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("long search: %v", err)
	}
	_, err = r.as("admin").Applicants(t.Context(), connect.NewRequest(&queryv1.SubteamServiceApplicantsRequest{SubteamId: id, Status: ptr("on-hold")}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("unknown status: %v", err)
	}
}

func TestRosterIsWhoIsOnTheSubteamByName(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "admin", "a", "b", "c")
	rpctest.Admin(t, r.pool, "admin", "admin")
	r.exec(t, `UPDATE "user" SET name = 'Zed' WHERE id = 'a'`)
	r.exec(t, `UPDATE "user" SET name = 'Amy' WHERE id = 'b'`)
	id := r.subteam(t, true)
	r.apply(t, id, "a", "accepted")
	r.apply(t, id, "b", "accepted")
	r.apply(t, id, "c", "pending")

	res, err := r.as("admin").Roster(t.Context(), connect.NewRequest(&queryv1.SubteamServiceRosterRequest{SubteamId: id}))
	if err != nil || len(res.Msg.Items) != 2 || res.Msg.Items[0].UserId != "b" || res.Msg.Items[1].Email != "a@gatech.edu" {
		t.Errorf("roster = %v, %v", res, err)
	}
}

func TestBugTestersReadAndNeverWrite(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "tester", "m")
	rpctest.Admin(t, r.pool, "tester", "bug_tester")
	id := r.subteam(t, true)
	application := r.apply(t, id, "m", "pending")
	ctx := t.Context()
	caller := r.as("tester")

	// lets a bug tester list subteams and applicants
	if res, err := caller.AdminList(ctx, connect.NewRequest(&queryv1.SubteamServiceAdminListRequest{})); err != nil || len(res.Msg.Items) != 1 {
		t.Errorf("AdminList: %v, %v", res, err)
	}
	if res, err := caller.Applicants(ctx, connect.NewRequest(&queryv1.SubteamServiceApplicantsRequest{SubteamId: id, Status: ptr("pending")})); err != nil || len(res.Msg.Applicants) != 1 {
		t.Errorf("Applicants: %v, %v", res, err)
	}
	if res, err := caller.Roster(ctx, connect.NewRequest(&queryv1.SubteamServiceRosterRequest{SubteamId: id})); err != nil || len(res.Msg.Items) != 0 {
		t.Errorf("Roster: %v, %v", res, err)
	}

	// refuses a bug tester every mutation, writing nothing
	_, err := caller.Create(ctx, connect.NewRequest(&queryv1.SubteamServiceCreateRequest{Name: "Marketing"}))
	rpctest.Refused(t, "Create", err, connect.CodePermissionDenied, readOnlyRole)
	_, err = caller.Update(ctx, connect.NewRequest(&queryv1.SubteamServiceUpdateRequest{Id: id, Name: "Events"}))
	rpctest.Refused(t, "Update", err, connect.CodePermissionDenied, readOnlyRole)
	_, err = caller.SetArchived(ctx, connect.NewRequest(&queryv1.SubteamServiceSetArchivedRequest{Id: id, Archived: true}))
	rpctest.Refused(t, "SetArchived", err, connect.CodePermissionDenied, readOnlyRole)
	_, err = r.decide(t, "tester", application, "rejected", nil)
	rpctest.Refused(t, "Decide", err, connect.CodePermissionDenied, readOnlyRole)
	_, err = caller.RemoveMember(ctx, connect.NewRequest(&queryv1.SubteamServiceRemoveMemberRequest{ApplicationId: application}))
	rpctest.Refused(t, "RemoveMember", err, connect.CodePermissionDenied, readOnlyRole)

	var archived *string
	r.scan(t, `SELECT archived_at::text FROM subteam`)(&archived)
	if r.count(t, `SELECT count(*) FROM subteam`) != 1 || archived != nil || r.status(t, application) != "pending" || len(r.out.Sent()) != 0 {
		t.Error("a refused call changed something")
	}
}
