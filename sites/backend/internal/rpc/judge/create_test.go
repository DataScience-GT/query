// ports: packages/api/src/.internal-tests/routers.test.ts (13. Judge roster, an admin creates a judge profile)
package judge_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/DataScience-GT/query/sites/backend/internal/cache"
	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/mail"
	"github.com/DataScience-GT/query/sites/backend/internal/portalctx"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/rpctest"
)

func (r *rig) create(t *testing.T, caller string, m *queryv1.JudgeServiceCreateRequest) (*queryv1.JudgeServiceCreateResponse, error) {
	t.Helper()
	res, err := r.as(caller).Create(t.Context(), connect.NewRequest(m))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func TestAnAdminAddsAJudgeByIdWhoIsActiveAtOnce(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, admin, u := r.edition(t, "create"), r.user(t, "admin", "admin"), r.user(t, "judge-dread")
	r.exec(t, `UPDATE "user" SET name = 'Judge Dread' WHERE id = $1`, u)

	got, err := r.create(t, admin, &queryv1.JudgeServiceCreateRequest{UserId: &u, HackathonId: h})
	if err != nil || got.GetName() != "Judge Dread" || got.GetEmail() != "judge-dread@gatech.edu" || !got.IsActive || got.UserId != u || got.HackathonId != h || got.Id == "" {
		t.Fatalf("create: %v, %v", got, err)
	}
	var active bool
	r.scan(t, `SELECT is_active FROM judge WHERE id = $1`, got.Id)(&active)
	if !active {
		t.Error("not active")
	}
	// Nothing else tells them they are a judge, so they are told, with the copy of an added judge.
	want := mail.JudgeAdded(mail.HackathonParams{To: "judge-dread@gatech.edu", HackathonName: "Judge create", Host: origin})
	if sent := r.out.Sent(); len(sent) != 1 || sent[0].Subject != want.Subject || sent[0].CTAURL != origin+"/judge" {
		t.Errorf("sent %+v", sent)
	}
}

func TestAnAdminAddsAJudgeByEmailInAnyCaseAndTheNameTheyGiveWins(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, admin, u := r.edition(t, "create-email"), r.user(t, "admin", "admin"), r.user(t, "sponsor")
	r.exec(t, `UPDATE "user" SET email = 'Sponsor@Example.com', name = 'Account Name' WHERE id = $1`, u)

	got, err := r.create(t, admin, &queryv1.JudgeServiceCreateRequest{Email: ptr("  SPONSOR@example.COM "), HackathonId: h, Name: ptr("Dr. Sponsor")})
	if err != nil || got.UserId != u || got.GetName() != "Dr. Sponsor" || got.GetEmail() != "Sponsor@Example.com" {
		t.Fatalf("create: %v, %v", got, err)
	}
	if sent := r.out.Sent(); len(sent) != 1 || sent[0].To != "Sponsor@Example.com" {
		t.Errorf("sent %+v", sent)
	}
}

func TestAnIdWinsOverAnEmailAndABlankNameFallsBackToTheAccount(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, admin, a, b := r.edition(t, "create-both"), r.user(t, "admin", "admin"), r.user(t, "first"), r.user(t, "second")
	r.exec(t, `UPDATE "user" SET name = 'First Name' WHERE id = $1`, a)

	got, err := r.create(t, admin, &queryv1.JudgeServiceCreateRequest{UserId: &a, Email: ptr(b + "@gatech.edu"), HackathonId: h, Name: ptr("")})
	if err != nil || got.UserId != a || got.GetName() != "First Name" {
		t.Errorf("create: %v, %v", got, err)
	}
}

func TestAddingAJudgeWhoHasNoAccountOrIsAlreadyOneIsRefused(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, admin, u := r.edition(t, "create-refused"), r.user(t, "admin", "admin"), r.user(t, "judge")

	_, err := r.create(t, admin, &queryv1.JudgeServiceCreateRequest{Email: ptr("nobody@example.com"), HackathonId: h})
	rpctest.Refused(t, "no account", err, connect.CodeNotFound, "No account uses that email. Ask them to sign in to the portal once, then add them.")
	_, err = r.create(t, admin, &queryv1.JudgeServiceCreateRequest{UserId: ptr("nobody"), HackathonId: h})
	rpctest.Refused(t, "no user", err, connect.CodeNotFound, "User not found")

	if _, err := r.create(t, admin, &queryv1.JudgeServiceCreateRequest{UserId: &u, HackathonId: h}); err != nil {
		t.Fatal(err)
	}
	_, err = r.create(t, admin, &queryv1.JudgeServiceCreateRequest{UserId: &u, HackathonId: h})
	rpctest.Refused(t, "again", err, connect.CodeInvalidArgument, "User is already a judge for this hackathon")
	if n := r.count(t, `SELECT count(*) FROM judge`); n != 1 || len(r.out.Sent()) != 1 {
		t.Errorf("%d judges, %d mails", n, len(r.out.Sent()))
	}
}

func TestAddingAJudgeNeedsTheirEmailOrId(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, admin := r.edition(t, "create-input"), r.user(t, "admin", "admin")
	for name, m := range map[string]*queryv1.JudgeServiceCreateRequest{
		"neither":         {HackathonId: h},
		"a blank email":   {Email: ptr("   "), HackathonId: h},
		"a bad email":     {Email: ptr("not-an-email"), HackathonId: h},
		"a long email":    {Email: ptr(strings.Repeat("a", 251) + "@b.co"), HackathonId: h},
		"an empty id":     {UserId: ptr(""), HackathonId: h},
		"a bad hackathon": {Email: ptr("a@b.co"), HackathonId: "nope"},
		"a long name":     {Email: ptr("a@b.co"), HackathonId: h, Name: ptr(strings.Repeat("n", 256))},
	} {
		if _, err := r.create(t, admin, m); code(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: %v", name, err)
		}
	}
	got := violationsOf(t, r, admin, &queryv1.JudgeServiceCreateRequest{HackathonId: h})
	if len(got) != 1 || got[0] != "Give the judge's email address." {
		t.Errorf("neither: %v", got)
	}
	if got := violationsOf(t, r, admin, &queryv1.JudgeServiceCreateRequest{Email: ptr("not-an-email"), HackathonId: h}); len(got) != 1 || got[0] != "Invalid email address" {
		t.Errorf("bad email: %v", got)
	}
}

func violationsOf(t *testing.T, r *rig, caller string, m *queryv1.JudgeServiceCreateRequest) []string {
	t.Helper()
	_, err := r.create(t, caller, m)
	return violations(err)
}

func TestTheJudgeStandsWhenTheAddedNoticeCannotBeSent(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, admin, u := r.edition(t, "create-mail"), r.user(t, "admin", "admin"), r.user(t, "judge")
	r.out.Fail = func(mail.Email) error { return errors.New("550 mailbox full") }

	if _, err := r.create(t, admin, &queryv1.JudgeServiceCreateRequest{UserId: &u, HackathonId: h}); err != nil {
		t.Fatal(err)
	}
	if r.count(t, `SELECT count(*) FROM judge`) != 1 {
		t.Error("the judge was not kept")
	}
}

func TestOnlyFullStaffAddJudges(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u := r.edition(t, "create-gate"), r.user(t, "judge")
	for _, who := range []string{r.user(t, "scanner", "volunteer"), r.user(t, "bug", "bug_tester"), r.user(t, "stranger")} {
		if _, err := r.create(t, who, &queryv1.JudgeServiceCreateRequest{UserId: &u, HackathonId: h}); code(err) != connect.CodePermissionDenied {
			t.Errorf("%s: %v", who, err)
		}
	}
	if r.count(t, `SELECT count(*) FROM judge`) != 0 {
		t.Error("a judge was added")
	}
}

func TestAddingAJudgeForgetsTheirPortalContext(t *testing.T) {
	t.Parallel()
	r := cached(t)
	h, admin, u := r.edition(t, "create-cache"), r.user(t, "admin", "admin"), r.user(t, "judge")
	r.cache.Set(portalctx.Key(u), "kept", time.Minute)
	if _, err := r.create(t, admin, &queryv1.JudgeServiceCreateRequest{UserId: &u, HackathonId: h}); err != nil {
		t.Fatal(err)
	}
	if _, kept := cache.Get[string](r.cache, portalctx.Key(u)); kept {
		t.Error("the portal context outlived the change")
	}
}
