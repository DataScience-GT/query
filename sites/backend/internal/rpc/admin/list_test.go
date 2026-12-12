// ports: packages/api/src/.internal-tests/hackathon-admin-edge.test.ts (a plain admin looks up who they are about to add)
package admin_test

import (
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"

	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/rpctest"
)

func TestTheListIsNewestFirstWithTheAccountsAndIsKeptUntilAWriteForgetsIt(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "staff", "super_admin")
	r.user(t, "old", "moderator")
	r.user(t, "new", "volunteer")
	r.exec(t, `UPDATE "user" SET name = 'Olive Old', image = 'https://example.com/o.png' WHERE id = 'old'`)
	r.exec(t, `UPDATE admin SET created_at = now() - interval '2 days', permissions = ARRAY['a'] WHERE user_id = 'old'`)
	r.exec(t, `UPDATE admin SET created_at = now() - interval '1 day' WHERE user_id = 'staff'`)
	list := func() []*queryv1.AdminServiceListedAdmin {
		res, err := r.as("staff").List(t.Context(), connect.NewRequest(&queryv1.AdminServiceListRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg.Items
	}

	got := list()
	var order []string
	for _, a := range got {
		order = append(order, a.UserId)
	}
	if !slices.Equal(order, []string{"new", "staff", "old"}) {
		t.Fatalf("got %v", order)
	}
	old := got[2]
	if old.Role != "moderator" || old.Id != r.row(t, "old") || old.User.GetName() != "Olive Old" || old.User.GetImage() != "https://example.com/o.png" ||
		old.User.Email != "old@gatech.edu" || old.User.Id != "old" || !slices.Equal(old.Permissions, []string{"a"}) || old.ExpiresAt != nil || !old.IsActive {
		t.Errorf("got %v", old)
	}

	// Kept a minute, and a write to the roster forgets it.
	r.user(t, "later", "admin")
	if len(list()) != 3 {
		t.Error("the list was not kept")
	}
	if _, err := r.update(t, "staff", &queryv1.AdminServiceUpdateRequest{AdminId: r.row(t, "later"), IsActive: new(false)}); err != nil {
		t.Fatal(err)
	}
	if len(list()) != 4 {
		t.Error("a write left the old list")
	}
}

func TestFindingAUserIsExactBySignInAddressAndSaysWhatRoleTheyHold(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "plain", "admin")
	// Some older rows kept the casing they were typed in.
	r.exec(t, `INSERT INTO "user" (id, name, email, image) VALUES ('casey', 'Casey', 'Casey@Gatech.edu', 'https://example.com/c.png')`)
	r.user(t, "alex", "moderator")
	r.exec(t, `UPDATE admin SET is_active = false, expires_at = now() + interval '1 day' WHERE user_id = 'alex'`)
	find := func(email string) (*queryv1.AdminServiceFoundUser, error) {
		res, err := r.as("plain").FindUserByEmail(t.Context(), connect.NewRequest(&queryv1.AdminServiceFindUserByEmailRequest{Email: email}))
		if err != nil {
			return nil, err
		}
		return res.Msg.User, nil
	}

	// Trimmed, and matched in any case.
	user, err := find("  CASEY@gatech.EDU \n")
	if err != nil {
		t.Fatal(err)
	}
	if user.Id != "casey" || user.Email != "Casey@Gatech.edu" || user.GetName() != "Casey" || user.GetImage() != "https://example.com/c.png" || user.ExistingRole != nil {
		t.Errorf("got %v", user)
	}
	user, err = find("alex@gatech.edu")
	if err != nil {
		t.Fatal(err)
	}
	if role := user.ExistingRole; role == nil || role.Id != r.row(t, "alex") || role.Role != "moderator" || role.IsActive || role.ExpiresAt == nil {
		t.Errorf("got %v", user)
	}
	// Exact, not a prefix search: it cannot list who has an account.
	if user, err = find("alex@gatech.ed"); err != nil || user != nil {
		t.Errorf("a partial address found %v, %v", user, err)
	}
	if user, err = find("ghost@gatech.edu"); err != nil || user != nil {
		t.Errorf("an unknown address found %v, %v", user, err)
	}
}

func TestFindingAUserChecksTheAddress(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "plain", "admin")
	r.user(t, "tester", "bug_tester")
	for email, want := range map[string][]string{
		"not an address":                   {"Invalid email address"},
		"":                                 {"Invalid email address"},
		"a@b":                              {"Invalid email address"},
		strings.Repeat("a", 251) + "@b.co": {"Too big: expected string to have <=255 characters"},
		strings.Repeat("é", 256):           {"Invalid email address", "Too big: expected string to have <=255 characters"},
	} {
		_, err := r.as("plain").FindUserByEmail(t.Context(), connect.NewRequest(&queryv1.AdminServiceFindUserByEmailRequest{Email: email}))
		if connect.CodeOf(err) != connect.CodeInvalidArgument || !slices.Equal(violations(err), want) {
			t.Errorf("%q: got %v (%v)", email, err, violations(err))
		}
	}
	// A bug tester is refused the lookup, whether or not the address is good.
	_, err := r.as("tester").FindUserByEmail(t.Context(), connect.NewRequest(&queryv1.AdminServiceFindUserByEmailRequest{Email: "plain@gatech.edu"}))
	rpctest.Refused(t, "a bug tester", err, connect.CodePermissionDenied, notAdmin)
}
