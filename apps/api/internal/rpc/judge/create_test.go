// ports: packages/api/src/.internal-tests/routers.test.ts (13. Judge roster, an admin creates a judge profile)
package judge_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/DataScience-GT/query/apps/api/internal/cache"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/mail"
	"github.com/DataScience-GT/query/apps/api/internal/portalctx"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/rpctest"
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

	got, err := r.create(t, admin, &queryv1.JudgeServiceCreateRequest{Email: new("  SPONSOR@example.COM "), HackathonId: h, Name: new("Dr. Sponsor")})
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

	got, err := r.create(t, admin, &queryv1.JudgeServiceCreateRequest{UserId: &a, Email: new(b + "@gatech.edu"), HackathonId: h, Name: new("")})
	if err != nil || got.UserId != a || got.GetName() != "First Name" {
		t.Errorf("create: %v, %v", got, err)
	}
}

func TestAddingAJudgeWhoHasNoAccountOrIsAlreadyOneIsRefused(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, admin, u := r.edition(t, "create-refused"), r.user(t, "admin", "admin"), r.user(t, "judge")

	_, err := r.create(t, admin, &queryv1.JudgeServiceCreateRequest{Email: new("nobody@example.com"), HackathonId: h})
	rpctest.Refused(t, "no account", err, connect.CodeNotFound, "No account uses that email. Ask them to sign in to the portal once, then add them.")
	_, err = r.create(t, admin, &queryv1.JudgeServiceCreateRequest{UserId: new("nobody"), HackathonId: h})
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
		"a blank email":   {Email: new("   "), HackathonId: h},
		"a bad email":     {Email: new("not-an-email"), HackathonId: h},
		"a long email":    {Email: new(strings.Repeat("a", 251) + "@b.co"), HackathonId: h},
		"an empty id":     {UserId: new(""), HackathonId: h},
		"a bad hackathon": {Email: new("a@b.co"), HackathonId: "nope"},
		"a long name":     {Email: new("a@b.co"), HackathonId: h, Name: new(strings.Repeat("n", 256))},
	} {
		if _, err := r.create(t, admin, m); code(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: %v", name, err)
		}
	}
	got := violationsOf(t, r, admin, &queryv1.JudgeServiceCreateRequest{HackathonId: h})
	if len(got) != 1 || got[0] != "Give the judge's email address." {
		t.Errorf("neither: %v", got)
	}
	if got := violationsOf(t, r, admin, &queryv1.JudgeServiceCreateRequest{Email: new("not-an-email"), HackathonId: h}); len(got) != 1 || got[0] != "Invalid email address" {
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

func TestAddingABannedPersonOrARegisteredHackerIsRefused(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, admin, banned, hacker := r.edition(t, "create-barred"), r.user(t, "admin", "admin"), r.user(t, "banned"), r.user(t, "hacker")
	r.exec(t, `INSERT INTO hackathon_ban (email, reason) VALUES ('banned@gatech.edu', 'test')`)
	r.exec(t, `INSERT INTO hackathon_participant (hackathon_id, user_id) VALUES ($1, $2)`, h, hacker)

	_, err := r.create(t, admin, &queryv1.JudgeServiceCreateRequest{UserId: &banned, HackathonId: h})
	rpctest.Refused(t, "banned", err, connect.CodeInvalidArgument, "That person is banned from hackathons.")
	_, err = r.create(t, admin, &queryv1.JudgeServiceCreateRequest{UserId: &hacker, HackathonId: h})
	rpctest.Refused(t, "participant", err, connect.CodeInvalidArgument, "That person is registered as a participant for this hackathon.")
	if n := r.count(t, `SELECT count(*) FROM judge`); n != 0 {
		t.Errorf("%d judges added", n)
	}
}
