// ports: packages/api/src/.internal-tests/initiative-edge.test.ts (7. Approving a proposal)
package initiative_test

import (
	"testing"

	"connectrpc.com/connect"

	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/rpctest"
)

func (r *rig) review(t *testing.T, caller, id, decision string, note *string) (*queryv1.InitiativeServiceReviewProposalResponse, error) {
	t.Helper()
	res, err := r.as(caller).ReviewProposal(t.Context(), connect.NewRequest(&queryv1.InitiativeServiceReviewProposalRequest{Id: id, Decision: decision, Note: note}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func TestApprovingGrantsTheLeaderRoleWithoutAnEdition(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "m", "admin")
	rpctest.Admin(t, r.pool, "admin", "admin")
	id := r.initiative(t, "m", "proposed", 3)

	got, err := r.review(t, "admin", id, "approve", nil)
	if err != nil || got.Id != id || got.Decision != "approve" {
		t.Fatalf("review: %v, %v", got, err)
	}
	var active bool
	var by *string
	r.scan(t, `SELECT is_active, appointed_by FROM project_leader WHERE user_id = 'm'`)(&active, &by)
	if !active || by == nil || *by != "admin" {
		t.Errorf("leader row: active %v, appointed by %v", active, by)
	}
	var status string
	var reviewedBy, note *string
	r.scan(t, `SELECT status, reviewed_by_id, review_note FROM initiative WHERE id = $1`, id)(&status, &reviewedBy, &note)
	if status != "draft" || reviewedBy == nil || *reviewedBy != "admin" || note != nil {
		t.Errorf("initiative: %q reviewed by %v note %v", status, reviewedBy, note)
	}
	// The proposer is told, with the link that opens their project.
	sent := r.out.Sent()
	if len(sent) != 1 || sent[0].To != "m@gatech.edu" || sent[0].Subject != "You're in: the Sensor Net project" || sent[0].CTAURL != "https://datasciencegt.org/lead" {
		t.Errorf("sent = %+v", sent)
	}
	// And is now a leader, so the gate lets them in.
	if _, err := r.as("m").ListMine(t.Context(), connect.NewRequest(&queryv1.InitiativeServiceListMineRequest{})); err != nil {
		t.Errorf("the new leader: %v", err)
	}
}

// Re-approving somebody whose role was revoked restores it rather than colliding
// with the unique index.
func TestApprovingRestoresARevokedRole(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "m", "admin")
	rpctest.Admin(t, r.pool, "admin", "admin")
	r.leader(t, "m")
	r.exec(t, `UPDATE project_leader SET is_active = false`)
	id := r.initiative(t, "m", "proposed", 3)

	if _, err := r.review(t, "admin", id, "approve", nil); err != nil {
		t.Fatal(err)
	}
	var active bool
	r.scan(t, `SELECT is_active FROM project_leader WHERE user_id = 'm'`)(&active)
	if n := r.count(t, `SELECT count(*) FROM project_leader`); n != 1 || !active {
		t.Errorf("%d leader rows, active %v", n, active)
	}
}

func TestDecliningLeavesTheRoleAloneAndPutsTheNoteInTheEmail(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "m", "admin")
	rpctest.Admin(t, r.pool, "admin", "admin")
	id := r.initiative(t, "m", "proposed", 3)

	note := "  Not this term.  "
	if _, err := r.review(t, "admin", id, "decline", &note); err != nil {
		t.Fatal(err)
	}
	var status, stored string
	r.scan(t, `SELECT status, review_note FROM initiative WHERE id = $1`, id)(&status, &stored)
	if status != "declined" || stored != "Not this term." || r.count(t, `SELECT count(*) FROM project_leader`) != 0 {
		t.Errorf("status %q note %q", status, stored)
	}
	sent := r.out.Sent()
	if len(sent) != 1 || sent[0].Subject != "An update on the Sensor Net project" || sent[0].Paragraphs[len(sent[0].Paragraphs)-1] != "Not this term." {
		t.Errorf("sent = %+v", sent)
	}
	// A note of white space is stored empty, as zod trimmed it, and not mailed.
	other := r.initiative(t, "m", "proposed", 3)
	blank := "   "
	if _, err := r.review(t, "admin", other, "decline", &blank); err != nil {
		t.Fatal(err)
	}
	r.scan(t, `SELECT review_note FROM initiative WHERE id = $1`, other)(&stored)
	if stored != "" || len(r.out.Sent()[1].Paragraphs) != 1 {
		t.Errorf("blank note stored as %q, email %+v", stored, r.out.Sent()[1])
	}
}

func TestReviewingTwiceIsRefused(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "m", "admin")
	rpctest.Admin(t, r.pool, "admin", "admin")
	draft := r.initiative(t, "m", "draft", 3)

	_, err := r.review(t, "admin", draft, "approve", nil)
	rpctest.Refused(t, "not a proposal", err, connect.CodeInvalidArgument, "That proposal has already been reviewed.")
	_, err = r.review(t, "admin", "11111111-1111-4111-8111-111111111111", "approve", nil)
	rpctest.Refused(t, "made-up id", err, connect.CodeNotFound, "Proposal not found.")
	if n := r.count(t, `SELECT count(*) FROM project_leader`) + len(r.out.Sent()); n != 0 {
		t.Errorf("%d side effects of the refusals", n)
	}
}

func TestListProposalsIsTheQueueOldestFirst(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "m", "n", "admin", "member")
	rpctest.Admin(t, r.pool, "admin", "admin")
	r.exec(t, `INSERT INTO initiative (leader_user_id, title, status, created_at) VALUES
		('n', 'Newer', 'proposed', now()), ('m', 'Older', 'proposed', now() - interval '1 day'), ('m', 'Reviewed', 'declined', now())`)

	res, err := r.as("admin").ListProposals(t.Context(), connect.NewRequest(&queryv1.InitiativeServiceListProposalsRequest{}))
	if err != nil || len(res.Msg.Items) != 2 || res.Msg.Items[0].Title != "Older" || res.Msg.Items[0].ProposerEmail != "m@gatech.edu" || res.Msg.Items[1].ProposerId != "n" {
		t.Fatalf("got %v, %v", res, err)
	}
	_, err = r.as("member").ListProposals(t.Context(), connect.NewRequest(&queryv1.InitiativeServiceListProposalsRequest{}))
	rpctest.Refused(t, "member", err, connect.CodePermissionDenied, "Admin access required")
}

func TestSetLeaderAppointsAndRevokesButKeepsTheRecord(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "m", "super", "admin")
	rpctest.Admin(t, r.pool, "super", "super_admin")
	rpctest.Admin(t, r.pool, "admin", "admin")
	set := func(caller, user string, leader bool) error {
		_, err := r.as(caller).SetLeader(t.Context(), connect.NewRequest(&queryv1.InitiativeServiceSetLeaderRequest{UserId: user, IsLeader: leader}))
		return err
	}
	active := func() (rows int, active bool) {
		rows = r.count(t, `SELECT count(*) FROM project_leader`)
		if rows == 1 {
			r.scan(t, `SELECT is_active FROM project_leader`)(&active)
		}
		return rows, active
	}

	// Only a super admin, and only for somebody who exists.
	rpctest.Refused(t, "admin", set("admin", "m", true), connect.CodePermissionDenied, "Super admin access required")
	rpctest.Refused(t, "unknown", set("super", "nobody", true), connect.CodeNotFound, "User not found")
	// Revoking somebody who was never appointed writes nothing.
	if err := set("super", "m", false); err != nil {
		t.Fatal(err)
	}
	if rows, _ := active(); rows != 0 {
		t.Errorf("%d rows after revoking a stranger", rows)
	}
	if err := set("super", "m", true); err != nil {
		t.Fatal(err)
	}
	var by string
	r.scan(t, `SELECT appointed_by FROM project_leader`)(&by)
	if rows, on := active(); rows != 1 || !on || by != "super" {
		t.Errorf("after appointing: %d rows, active %v, by %q", rows, on, by)
	}
	if err := set("super", "m", false); err != nil {
		t.Fatal(err)
	}
	if rows, on := active(); rows != 1 || on {
		t.Errorf("after revoking: %d rows, active %v", rows, on)
	}
	if err := set("super", "m", true); err != nil {
		t.Fatal(err)
	}
	if rows, on := active(); rows != 1 || !on {
		t.Errorf("after appointing again: %d rows, active %v", rows, on)
	}

	res, err := r.as("admin").ListLeaders(t.Context(), connect.NewRequest(&queryv1.InitiativeServiceListLeadersRequest{}))
	if err != nil || len(res.Msg.Items) != 1 || res.Msg.Items[0].UserId != "m" || res.Msg.Items[0].Email != "m@gatech.edu" || !res.Msg.Items[0].IsActive {
		t.Errorf("leaders = %v, %v", res, err)
	}
}
