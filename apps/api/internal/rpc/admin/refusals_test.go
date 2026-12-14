// ports: packages/api/src/.internal-tests/routers.test.ts (admin access), hackathon-admin-edge.test.ts (a bug tester's account lookup)
package admin_test

import (
	"testing"

	"connectrpc.com/connect"

	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/rpctest"
)

// methods calls every method of the service as the user, against the row of the
// admin "target".
func (r *rig) methods(t *testing.T, targetRow string) map[string]func(caller string) error {
	t.Helper()
	ctx := t.Context()
	return map[string]func(string) error{
		"IsAdmin": func(c string) error {
			_, err := r.as(c).IsAdmin(ctx, connect.NewRequest(&queryv1.AdminServiceIsAdminRequest{}))
			return err
		},
		"AnalyticsOverview": func(c string) error {
			_, err := r.as(c).AnalyticsOverview(ctx, connect.NewRequest(&queryv1.AdminServiceAnalyticsOverviewRequest{}))
			return err
		},
		"HackathonLive": func(c string) error {
			_, err := r.as(c).HackathonLive(ctx, connect.NewRequest(&queryv1.AdminServiceHackathonLiveRequest{}))
			return err
		},
		"Growth": func(c string) error {
			_, err := r.as(c).Growth(ctx, connect.NewRequest(&queryv1.AdminServiceGrowthRequest{}))
			return err
		},
		"List": func(c string) error {
			_, err := r.as(c).List(ctx, connect.NewRequest(&queryv1.AdminServiceListRequest{}))
			return err
		},
		"FindUserByEmail": func(c string) error {
			_, err := r.as(c).FindUserByEmail(ctx, connect.NewRequest(&queryv1.AdminServiceFindUserByEmailRequest{Email: "someone@gatech.edu"}))
			return err
		},
		"Create": func(c string) error {
			_, err := r.create(t, c, &queryv1.AdminServiceCreateRequest{UserId: "newcomer", Role: "volunteer"})
			return err
		},
		"Update": func(c string) error {
			_, err := r.update(t, c, &queryv1.AdminServiceUpdateRequest{AdminId: targetRow, IsActive: new(false)})
			return err
		},
		"Remove": func(c string) error { return r.remove(t, c, targetRow) },
	}
}

func TestEveryMethodRefusesAnAnonymousCaller(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "target", "moderator")
	for name, call := range r.methods(t, r.row(t, "target")) {
		rpctest.Refused(t, name, call(""), connect.CodeUnauthenticated, "Not authenticated")
	}
}

// A member holds no admin row, and a volunteer holds one that is not staff.
func TestOnlyIsAdminAnswersAMemberOrAVolunteer(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "member")
	r.user(t, "vol", "volunteer")
	r.user(t, "target", "moderator")
	r.user(t, "newcomer")
	for name, call := range r.methods(t, r.row(t, "target")) {
		for _, who := range []string{"member", "vol"} {
			if name == "IsAdmin" {
				if err := call(who); err != nil {
					t.Errorf("IsAdmin as %s: %v", who, err)
				}
				continue
			}
			rpctest.Refused(t, name+" as "+who, call(who), connect.CodePermissionDenied, notAdmin)
		}
	}
	if r.count(t, `SELECT count(*) FROM admin`) != 2 || r.count(t, `SELECT count(*) FROM admin WHERE user_id = 'newcomer'`) != 0 {
		t.Error("a refused call changed the roster")
	}
}

// A bug tester reads what staff read, except staff-management reads, and writes nothing.
func TestABugTesterReadsAndNeverWrites(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "tester", "bug_tester")
	r.user(t, "target", "moderator")
	r.user(t, "newcomer")
	for name, call := range r.methods(t, r.row(t, "target")) {
		err := call("tester")
		switch name {
		case "List", "FindUserByEmail":
			rpctest.Refused(t, name, err, connect.CodePermissionDenied, notAdmin)
		case "Create", "Update", "Remove":
			rpctest.Refused(t, name, err, connect.CodePermissionDenied, readOnly)
		default:
			if err != nil {
				t.Errorf("%s as a bug tester: %v", name, err)
			}
		}
	}
	if r.count(t, `SELECT count(*) FROM admin`) != 2 || r.count(t, `SELECT count(*) FROM admin WHERE user_id = 'target' AND role = 'moderator' AND is_active`) != 1 {
		t.Error("a bug tester changed the roster")
	}
}
