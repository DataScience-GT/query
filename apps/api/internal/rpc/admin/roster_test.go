// ports: packages/api/src/.internal-tests/hackathon-admin-edge.test.ts (Admin roster safety, Staffing the check-in desk), routers.test.ts (admin.create, admin.isAdmin), discord-link.db.test.ts (removing, switching off or ending a volunteer)
package admin_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/DataScience-GT/query/apps/api/internal/cache"
	"github.com/DataScience-GT/query/apps/api/internal/discord"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/portalctx"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/rpctest"
)

const hour = time.Hour

func perms(items ...string) *queryv1.AdminServicePermissions {
	return &queryv1.AdminServicePermissions{Items: items}
}

// seed fills the cache keys a change to the user's role has to forget, and one
// that it must leave be.
func (r *rig) seed(user string) []string {
	keys := []string{"admin:" + user, "admin:" + user + ":role", "admin:" + user + ":is-admin", "admin:growth", "admins:list", portalctx.Key(user)}
	for _, k := range append(keys, "judge:list") {
		r.cache.Set(k, "seeded", time.Minute)
	}
	return keys
}

// forgotten fails the test unless every key seeded is gone and "judge:list" is not.
func (r *rig) forgotten(t *testing.T, keys []string) {
	t.Helper()
	for _, k := range keys {
		if _, ok := cache.Get[string](r.cache, k); ok {
			t.Errorf("%s was still cached after the write", k)
		}
	}
	if _, ok := cache.Get[string](r.cache, "judge:list"); !ok {
		t.Error("the write evicted another namespace")
	}
}

func TestIsAdminAnswersWhatTheRoleIsWorth(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "nobody")
	for _, c := range []struct {
		user, role, change string
		wantAdmin          bool
		wantRole           string
		wantPermissions    []string
	}{
		{"nobody", "", "", false, "", nil},
		{"admin", "admin", `permissions = ARRAY['a','b']`, true, "admin", []string{"a", "b"}},
		{"super", "super_admin", "", true, "super_admin", nil},
		{"mod", "moderator", "", true, "moderator", nil},
		// Neither tier is full staff, so their permissions are not handed out.
		{"vol", "volunteer", `permissions = ARRAY['scan']`, false, "volunteer", nil},
		{"tester", "bug_tester", `permissions = ARRAY['x']`, false, "bug_tester", nil},
		// A term that has run out is no role at all, and a switched-off row is none either.
		{"lapsed", "admin", `expires_at = now() - interval '1 hour'`, false, "", nil},
		{"off", "admin", `is_active = false`, false, "", nil},
	} {
		if c.role != "" {
			r.user(t, c.user, c.role)
		}
		if c.change != "" {
			r.exec(t, `UPDATE admin SET `+c.change+` WHERE user_id = $1`, c.user)
		}
		res, err := r.as(c.user).IsAdmin(t.Context(), connect.NewRequest(&queryv1.AdminServiceIsAdminRequest{}))
		if err != nil {
			t.Fatalf("%s: %v", c.user, err)
		}
		if res.Msg.IsAdmin != c.wantAdmin || res.Msg.GetRole() != c.wantRole || (res.Msg.Role != nil) != (c.wantRole != "") || !slices.Equal(res.Msg.Permissions, c.wantPermissions) {
			t.Errorf("%s: got %v, want admin=%v role=%q permissions=%v", c.user, res.Msg, c.wantAdmin, c.wantRole, c.wantPermissions)
		}
	}
}

// The answer, a negative one too, is kept a minute under admin:<id>, and a write
// forgets it.
func TestIsAdminIsKeptAMinuteUntilAWriteForgetsIt(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "super", "super_admin")
	r.user(t, "mod", "moderator")
	isAdmin := func() bool {
		res, err := r.as("mod").IsAdmin(t.Context(), connect.NewRequest(&queryv1.AdminServiceIsAdminRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg.IsAdmin
	}
	if !isAdmin() {
		t.Fatal("a moderator is staff")
	}
	r.exec(t, `UPDATE admin SET role = 'volunteer' WHERE user_id = 'mod'`)
	if !isAdmin() {
		t.Error("the answer was not kept")
	}
	if _, err := r.update(t, "super", &queryv1.AdminServiceUpdateRequest{AdminId: r.row(t, "mod"), IsActive: new(true)}); err != nil {
		t.Fatal(err)
	}
	if isAdmin() {
		t.Error("the write left the old answer")
	}
}

func TestASuperAdminGrantsARoleAndEveryCacheOfItIsForgotten(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "super", "super_admin")
	r.user(t, "newcomer")
	keys := r.seed("newcomer")
	end := time.Now().Add(30 * 24 * hour)

	res, err := r.create(t, "super", &queryv1.AdminServiceCreateRequest{UserId: "newcomer", Role: "moderator", Permissions: perms("a", "b"), ExpiresAt: timestamppb.New(end)})
	if err != nil {
		t.Fatal(err)
	}
	if res.UserId != "newcomer" || res.Role != "moderator" || !res.IsActive || !slices.Equal(res.Permissions, []string{"a", "b"}) || res.Id != r.row(t, "newcomer") ||
		!res.ExpiresAt.AsTime().Equal(end.Truncate(time.Millisecond)) || res.CreatedAt == nil || res.UpdatedAt == nil {
		t.Errorf("got %v", res)
	}
	r.forgotten(t, keys)
	by, severity, metadata := r.trail(t, "admin.create", "newcomer")
	if by != "super" || severity != "warn" || metadata["role"] != "moderator" || metadata["grantedBy"] != "super_admin" {
		t.Errorf("trail: %s, %s, %v", by, severity, metadata)
	}
}

func TestAGrantWithoutPermissionsStoresAnEmptyList(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "super", "super_admin")
	r.user(t, "newcomer")
	res, err := r.create(t, "super", &queryv1.AdminServiceCreateRequest{UserId: "newcomer", Role: "admin"})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExpiresAt != nil || len(res.Permissions) != 0 || r.count(t, `SELECT count(*) FROM admin WHERE user_id = 'newcomer' AND permissions = '{}' AND expires_at IS NULL`) != 1 {
		t.Errorf("got %v", res)
	}
}

// Roles are a super admin's to give, with one exception: anyone on the admin team
// may staff the check-in desk by granting the volunteer tier, with no permissions.
func TestAPlainAdminMayGrantOnlyTheVolunteerTier(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "plain", "admin")
	r.user(t, "newcomer")
	for _, role := range []string{"admin", "moderator", "super_admin", "bug_tester"} {
		_, err := r.create(t, "plain", &queryv1.AdminServiceCreateRequest{UserId: "newcomer", Role: role})
		rpctest.Refused(t, "granting "+role, err, connect.CodePermissionDenied, needSuper)
	}
	// Naming any permissions is handing out more than the tier, an empty list too.
	for _, p := range []*queryv1.AdminServicePermissions{perms("everything"), perms()} {
		_, err := r.create(t, "plain", &queryv1.AdminServiceCreateRequest{UserId: "newcomer", Role: "volunteer", Permissions: p})
		rpctest.Refused(t, "granting with permissions", err, connect.CodePermissionDenied, needSuper)
	}
	if r.count(t, `SELECT count(*) FROM admin WHERE user_id = 'newcomer'`) != 0 {
		t.Fatal("a refused grant wrote a row")
	}
	res, err := r.create(t, "plain", &queryv1.AdminServiceCreateRequest{UserId: "newcomer", Role: "volunteer"})
	if err != nil || res.Role != "volunteer" {
		t.Fatalf("got %v, %v", res, err)
	}
	if by, _, metadata := r.trail(t, "admin.create", "newcomer"); by != "plain" || metadata["grantedBy"] != "admin" {
		t.Errorf("trail: %s, %v", by, metadata)
	}
}

func TestAGrantNeedsAnAccountAndRefusesWhoAlreadyHoldsARole(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "super", "super_admin")
	r.user(t, "holder", "moderator")
	_, err := r.create(t, "super", &queryv1.AdminServiceCreateRequest{UserId: "ghost", Role: "admin"})
	rpctest.Refused(t, "no account", err, connect.CodeNotFound, "User not found")
	_, err = r.create(t, "super", &queryv1.AdminServiceCreateRequest{UserId: "holder", Role: "admin"})
	rpctest.Refused(t, "already a role", err, connect.CodeInvalidArgument, "User is already an admin")
	if r.count(t, `SELECT count(*) FROM admin WHERE role = 'moderator'`) != 1 || r.count(t, `SELECT count(*) FROM audit_logs WHERE action = 'admin.create'`) != 0 {
		t.Error("a refused grant changed something")
	}
}

func TestAGrantChecksItsInput(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "super", "super_admin")
	r.user(t, "newcomer")
	tooMany := slices.Repeat([]string{"p"}, 51)
	for name, m := range map[string]*queryv1.AdminServiceCreateRequest{
		"no user":         {Role: "admin"},
		"user too long":   {UserId: strings.Repeat("u", 256), Role: "admin"},
		"unknown role":    {UserId: "newcomer", Role: "owner"},
		"no role":         {UserId: "newcomer"},
		"too many":        {UserId: "newcomer", Role: "admin", Permissions: perms(tooMany...)},
		"permission long": {UserId: "newcomer", Role: "admin", Permissions: perms(strings.Repeat("p", 101))},
	} {
		_, err := r.create(t, "super", m)
		if connect.CodeOf(err) != connect.CodeInvalidArgument || len(violations(err)) == 0 {
			t.Errorf("%s: got %v", name, err)
		}
	}
	if r.count(t, `SELECT count(*) FROM admin WHERE user_id = 'newcomer'`) != 0 {
		t.Error("a refused grant wrote a row")
	}
}

func TestGrantingVolunteerGivesTheDiscordRoleAtOnce(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "super", "super_admin")
	r.user(t, "vol")
	r.user(t, "other")
	h := r.edition(t, "Hacklytics Grant")
	r.linked(t, "vol", h)
	r.linked(t, "other", h)
	r.holds(t, "vol", discord.Metadata{Judge: 1})

	if _, err := r.create(t, "super", &queryv1.AdminServiceCreateRequest{UserId: "vol", Role: "volunteer"}); err != nil {
		t.Fatal(err)
	}
	r.holds(t, "vol", discord.Metadata{Judge: 1, Volunteer: 1})
	// Any other role leaves Discord alone.
	puts := r.world.PutCount()
	if _, err := r.create(t, "super", &queryv1.AdminServiceCreateRequest{UserId: "other", Role: "moderator"}); err != nil {
		t.Fatal(err)
	}
	if r.world.PutCount() != puts {
		t.Error("granting a moderator wrote to Discord")
	}
}

func TestASuperAdminChangesOnlyWhatTheUpdateNames(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "super", "super_admin")
	r.user(t, "target", "moderator")
	row := r.row(t, "target")
	end := time.Now().Add(30 * 24 * hour)
	r.exec(t, `UPDATE admin SET permissions = ARRAY['a'], expires_at = $2, updated_at = now() - interval '1 hour' WHERE id = $1`, row, end)
	keys := r.seed("target")
	var stamped time.Time
	r.scan(t, `SELECT updated_at FROM admin WHERE id = $1`, row)(&stamped)

	// Only the role: the rest stays.
	res, err := r.update(t, "super", &queryv1.AdminServiceUpdateRequest{AdminId: row, Role: new("admin")})
	if err != nil {
		t.Fatal(err)
	}
	if res.Id != row || res.UserId != "target" || res.Role != "admin" || !res.IsActive || !slices.Equal(res.Permissions, []string{"a"}) ||
		!res.ExpiresAt.AsTime().Equal(end.Truncate(time.Millisecond)) || !res.UpdatedAt.AsTime().After(stamped) {
		t.Errorf("got %v", res)
	}
	r.forgotten(t, keys)
	by, severity, metadata := r.trail(t, "admin.update", "target")
	if by != "super" || severity != "warn" || metadata["from"] != "moderator" || metadata["to"] != "admin" || metadata["isActive"] != true || metadata["changedBy"] != "super_admin" {
		t.Errorf("trail: %s, %s, %v", by, severity, metadata)
	}

	// An empty list clears the permissions, which is not the same as naming none.
	if res, err = r.update(t, "super", &queryv1.AdminServiceUpdateRequest{AdminId: row, Permissions: perms()}); err != nil || len(res.Permissions) != 0 || res.Role != "admin" {
		t.Fatalf("got %v, %v", res, err)
	}
	if r.count(t, `SELECT count(*) FROM admin WHERE id = $1 AND permissions = '{}'`, row) != 1 {
		t.Error("the permissions were not set to an empty list")
	}
	if res, err = r.update(t, "super", &queryv1.AdminServiceUpdateRequest{AdminId: row, Permissions: perms("x", "y"), IsActive: new(false)}); err != nil || res.IsActive || !slices.Equal(res.Permissions, []string{"x", "y"}) {
		t.Fatalf("got %v, %v", res, err)
	}

	// The end date: set, then made standing again.
	later := time.Now().Add(60 * 24 * hour)
	if res, err = r.update(t, "super", &queryv1.AdminServiceUpdateRequest{AdminId: row, ExpiresAt: timestamppb.New(later)}); err != nil || !res.ExpiresAt.AsTime().Equal(later.Truncate(time.Millisecond)) {
		t.Fatalf("got %v, %v", res, err)
	}
	if res, err = r.update(t, "super", &queryv1.AdminServiceUpdateRequest{AdminId: row, ClearExpiresAt: true}); err != nil || res.ExpiresAt != nil || res.IsActive {
		t.Fatalf("got %v, %v", res, err)
	}
	// Naming nothing touches only the stamp.
	if res, err = r.update(t, "super", &queryv1.AdminServiceUpdateRequest{AdminId: row}); err != nil || res.Role != "admin" || !slices.Equal(res.Permissions, []string{"x", "y"}) {
		t.Fatalf("got %v, %v", res, err)
	}
}

func TestAnUpdateChecksItsInput(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "super", "super_admin")
	r.user(t, "target", "moderator")
	row := r.row(t, "target")
	for name, m := range map[string]*queryv1.AdminServiceUpdateRequest{
		"not an id":           {AdminId: "nope"},
		"unknown role":        {AdminId: row, Role: new("owner")},
		"set and cleared":     {AdminId: row, ExpiresAt: timestamppb.Now(), ClearExpiresAt: true},
		"a permission is big": {AdminId: row, Permissions: perms(strings.Repeat("p", 101))},
	} {
		_, err := r.update(t, "super", m)
		if connect.CodeOf(err) != connect.CodeInvalidArgument || len(violations(err)) == 0 {
			t.Errorf("%s: got %v", name, err)
		}
	}
	_, err := r.update(t, "super", &queryv1.AdminServiceUpdateRequest{AdminId: "77777777-7777-4777-8777-777777777777"})
	rpctest.Refused(t, "no such row", err, connect.CodeNotFound, "Admin not found")
}

// Both ends of a change count: the role being set, and the role being held.
func TestAPlainAdminMayOnlyTouchAVolunteer(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "plain", "admin")
	r.user(t, "vol", "volunteer")
	volRow := r.row(t, "vol")

	_, err := r.update(t, "plain", &queryv1.AdminServiceUpdateRequest{AdminId: volRow, Role: new("admin")})
	rpctest.Refused(t, "promoting a volunteer", err, connect.CodePermissionDenied, needSuper)
	_, err = r.update(t, "plain", &queryv1.AdminServiceUpdateRequest{AdminId: volRow, Permissions: perms("x")})
	rpctest.Refused(t, "permissions for a volunteer", err, connect.CodePermissionDenied, needSuper)
	// Granting "volunteer" over a row that holds another role is a demotion. It must not be a way past the rule for revoking one.
	for _, held := range []string{"admin", "moderator", "super_admin", "bug_tester"} {
		r.user(t, "held-"+held, held)
		row := r.row(t, "held-"+held)
		_, err = r.update(t, "plain", &queryv1.AdminServiceUpdateRequest{AdminId: row, Role: new("volunteer")})
		rpctest.Refused(t, "demoting a "+held, err, connect.CodePermissionDenied, needSuper)
		_, err = r.update(t, "plain", &queryv1.AdminServiceUpdateRequest{AdminId: row, IsActive: new(false)})
		rpctest.Refused(t, "deactivating a "+held, err, connect.CodePermissionDenied, needSuper)
		rpctest.Refused(t, "removing a "+held, r.remove(t, "plain", row), connect.CodePermissionDenied, needSuper)
	}
	if r.count(t, `SELECT count(*) FROM admin WHERE role <> 'volunteer' AND is_active`) != 5 || r.count(t, `SELECT count(*) FROM admin WHERE role = 'volunteer' AND is_active AND permissions IS NULL`) != 1 {
		t.Fatal("a refused update changed the roster")
	}

	res, err := r.update(t, "plain", &queryv1.AdminServiceUpdateRequest{AdminId: volRow, IsActive: new(false)})
	if err != nil || res.IsActive {
		t.Fatalf("got %v, %v", res, err)
	}
	if by, _, metadata := r.trail(t, "admin.update", "vol"); by != "plain" || metadata["changedBy"] != "admin" {
		t.Errorf("trail: %s, %v", by, metadata)
	}
}

func TestNobodyChangesOrRemovesTheirOwnRow(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "super", "super_admin")
	r.user(t, "second", "super_admin")
	own := r.row(t, "super")
	_, err := r.update(t, "super", &queryv1.AdminServiceUpdateRequest{AdminId: own, IsActive: new(false)})
	rpctest.Refused(t, "deactivating", err, connect.CodeInvalidArgument, "Cannot deactivate your own admin account")
	_, err = r.update(t, "super", &queryv1.AdminServiceUpdateRequest{AdminId: own, Role: new("moderator")})
	rpctest.Refused(t, "changing the role", err, connect.CodeInvalidArgument, "Cannot change your own role. Ask another super admin to do it.")
	rpctest.Refused(t, "removing", r.remove(t, "super", own), connect.CodeInvalidArgument, "Cannot remove your own admin account")
	// Naming the role you already hold is not a change.
	if _, err := r.update(t, "super", &queryv1.AdminServiceUpdateRequest{AdminId: own, Role: new("super_admin"), IsActive: new(true)}); err != nil {
		t.Errorf("naming the same role: %v", err)
	}
}

// Only a super admin can hand the role back out, so losing the last one locks the
// org out of admin management. Ending a term counts as losing one, and a super admin
// whose term has run out is not a remaining one.
func TestTheLastLiveSuperAdminCannotEndTheirOwnTerm(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "only", "super_admin")
	r.user(t, "lapsed", "super_admin")
	r.exec(t, `UPDATE admin SET expires_at = now() - interval '1 day' WHERE user_id = 'lapsed'`)
	own := r.row(t, "only")
	past := timestamppb.New(time.Now().Add(-time.Minute))

	_, err := r.update(t, "only", &queryv1.AdminServiceUpdateRequest{AdminId: own, ExpiresAt: past})
	rpctest.Refused(t, "ending the only live term", err, connect.CodeInvalidArgument, "Cannot remove the last super admin")
	if r.count(t, `SELECT count(*) FROM admin WHERE id = $1 AND expires_at IS NULL`, own) != 1 {
		t.Fatal("a refused update changed the row")
	}

	// With another live super admin to hand the role out, the term may end.
	r.user(t, "backup", "super_admin")
	if _, err := r.update(t, "only", &queryv1.AdminServiceUpdateRequest{AdminId: own, ExpiresAt: past}); err != nil {
		t.Errorf("ending a term with a backup: %v", err)
	}
}

func TestChangingAVolunteerMovesTheirDiscordRole(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "super", "super_admin")
	h := r.edition(t, "Hacklytics Change")
	for _, u := range []string{"off", "ended", "gone", "promoted"} {
		r.user(t, u, "volunteer")
		r.linked(t, u, h)
		r.holds(t, u, discord.Metadata{Judge: 1, Volunteer: 1})
	}

	if _, err := r.update(t, "super", &queryv1.AdminServiceUpdateRequest{AdminId: r.row(t, "off"), IsActive: new(false)}); err != nil {
		t.Fatal(err)
	}
	r.holds(t, "off", discord.Metadata{Judge: 1})
	if _, err := r.update(t, "super", &queryv1.AdminServiceUpdateRequest{AdminId: r.row(t, "ended"), ExpiresAt: timestamppb.New(time.Now().Add(-time.Second))}); err != nil {
		t.Fatal(err)
	}
	r.holds(t, "ended", discord.Metadata{Judge: 1})
	if err := r.remove(t, "super", r.row(t, "gone")); err != nil {
		t.Fatal(err)
	}
	r.holds(t, "gone", discord.Metadata{Judge: 1})
	if r.count(t, `SELECT count(*) FROM admin WHERE user_id = 'gone'`) != 0 {
		t.Error("the row was not deleted")
	}
	// Leaving the tier takes the role, and so does a role that is full staff and not a volunteer.
	if _, err := r.update(t, "super", &queryv1.AdminServiceUpdateRequest{AdminId: r.row(t, "promoted"), Role: new("moderator")}); err != nil {
		t.Fatal(err)
	}
	r.holds(t, "promoted", discord.Metadata{Judge: 1})
}

func TestARemovalDeletesTheRowAndForgetsEverythingAboutIt(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "super", "super_admin")
	r.user(t, "target", "moderator")
	row := r.row(t, "target")
	keys := r.seed("target")

	if err := r.remove(t, "super", row); err != nil {
		t.Fatal(err)
	}
	if r.count(t, `SELECT count(*) FROM admin WHERE id = $1`, row) != 0 {
		t.Error("the row is still there")
	}
	r.forgotten(t, keys)
	by, severity, metadata := r.trail(t, "admin.remove", "target")
	if by != "super" || severity != "warn" || metadata["role"] != "moderator" || metadata["removedBy"] != "super_admin" {
		t.Errorf("trail: %s, %s, %v", by, severity, metadata)
	}
	rpctest.Refused(t, "removing it again", r.remove(t, "super", row), connect.CodeNotFound, "Admin not found")
	if err := r.remove(t, "super", "nope"); connect.CodeOf(err) != connect.CodeInvalidArgument || len(violations(err)) == 0 {
		t.Errorf("a malformed id: %v", err)
	}
}

func TestAPlainAdminRemovesAVolunteerAndNoOneElse(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "plain", "admin")
	r.user(t, "vol", "volunteer")
	r.user(t, "mod", "moderator")
	rpctest.Refused(t, "removing a moderator", r.remove(t, "plain", r.row(t, "mod")), connect.CodePermissionDenied, needSuper)
	if err := r.remove(t, "plain", r.row(t, "vol")); err != nil {
		t.Fatal(err)
	}
	if r.count(t, `SELECT count(*) FROM admin`) != 2 {
		t.Error("the roster is not the plain admin and the moderator")
	}
}

// A non-super-admin passes the initial read while the target is a volunteer; if
// a super admin promotes that row before the write lands, Update and Remove
// must refuse it rather than overwriting or deleting the privileged row.
func TestConcurrentPromotionStopsAPlainAdminWrite(t *testing.T) {
	t.Parallel()
	pool := newRig(t).pool
	var promoteID string
	r := newRigOn(t, pool, beforeWrite{Pool: pool, hook: func(ctx context.Context, sql string) {
		if promoteID != "" && (strings.HasPrefix(sql, "-- name: AdminUpdate") || strings.HasPrefix(sql, "-- name: AdminDelete")) {
			if _, err := pool.Exec(ctx, `UPDATE admin SET role = 'super_admin' WHERE id = $1`, promoteID); err != nil {
				t.Error(err)
			}
		}
	}})
	r.user(t, "plain", "admin")
	r.user(t, "mod", "moderator")
	r.user(t, "u-update", "volunteer")
	r.user(t, "u-remove", "volunteer")

	promoteID = r.row(t, "u-update")
	_, err := r.update(t, "plain", &queryv1.AdminServiceUpdateRequest{AdminId: promoteID, Role: new("volunteer"), IsActive: new(false)})
	rpctest.Refused(t, "updating promoted row", err, connect.CodePermissionDenied, needSuper)
	if r.count(t, `SELECT count(*) FROM admin WHERE id = $1 AND role = 'super_admin' AND is_active`, promoteID) != 1 {
		t.Fatal("the concurrent promotion was overwritten or deactivated")
	}

	promoteID = r.row(t, "u-remove")
	rpctest.Refused(t, "removing promoted row", r.remove(t, "mod", promoteID), connect.CodePermissionDenied, needSuper)
	if r.count(t, `SELECT count(*) FROM admin WHERE id = $1 AND role = 'super_admin' AND is_active`, promoteID) != 1 {
		t.Fatal("the promoted row was deleted")
	}
	if r.count(t, `SELECT count(*) FROM audit_logs WHERE action IN ('admin.update', 'admin.remove')`) != 0 {
		t.Error("a refused race wrote an audit entry")
	}
}

func TestConcurrentRemovalTurnsALostWriteIntoNotFound(t *testing.T) {
	t.Parallel()
	pool := newRig(t).pool
	var deleteID string
	r := newRigOn(t, pool, beforeWrite{Pool: pool, hook: func(ctx context.Context, sql string) {
		if deleteID != "" && (strings.HasPrefix(sql, "-- name: AdminUpdate") || strings.HasPrefix(sql, "-- name: AdminDelete")) {
			if _, err := pool.Exec(ctx, `DELETE FROM admin WHERE id = $1`, deleteID); err != nil {
				t.Error(err)
			}
		}
	}})
	r.user(t, "plain", "admin")
	r.user(t, "super", "super_admin")
	r.user(t, "u-update", "volunteer")
	r.user(t, "u-remove", "volunteer")

	deleteID = r.row(t, "u-update")
	_, err := r.update(t, "plain", &queryv1.AdminServiceUpdateRequest{AdminId: deleteID, IsActive: new(false)})
	rpctest.Refused(t, "updating deleted row", err, connect.CodeNotFound, "Admin not found")

	deleteID = r.row(t, "u-remove")
	rpctest.Refused(t, "removing deleted row", r.remove(t, "super", deleteID), connect.CodeNotFound, "Admin not found")
	if r.count(t, `SELECT count(*) FROM audit_logs WHERE action IN ('admin.update', 'admin.remove')`) != 0 {
		t.Error("a lost write wrote an audit entry")
	}
}
