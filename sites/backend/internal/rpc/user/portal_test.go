// ports: packages/api/src/routers/user/portal-context.test.ts (user.getPortalContext), packages/api/src/services/portal-context.test.ts (the flags a caller reads)
package user_test

import (
	"slices"
	"testing"
	"time"

	"connectrpc.com/connect"

	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/rpctest"
)

func (r *rig) portal(t *testing.T, id string) *queryv1.UserServiceGetPortalContextResponse {
	t.Helper()
	res, err := r.as(id).GetPortalContext(t.Context(), connect.NewRequest(&queryv1.UserServiceGetPortalContextRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg
}

func TestGetPortalContextReturnsCombinedRoleFlags(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.signedUp(t, "u1")
	r.exec(t, `INSERT INTO admin (user_id, role, permissions) VALUES ('u1', 'admin', '{events}')`)
	r.exec(t, `INSERT INTO member (user_id, first_name, last_name, membership_start_date, membership_end_date, member_type)
		VALUES ('u1', 'Ada', 'Lovelace', now() - interval '1 day', now() + interval '10 days', 'new')`)

	got := r.portal(t, "u1")
	if !got.IsAdmin || !got.IsScanner || got.IsBugTester || got.GetRole() != "admin" || !slices.Equal(got.Permissions, []string{"events"}) || got.IsJudge || !got.IsProjectLeader {
		t.Errorf("flags: %v", got)
	}
	m := got.Member
	// The expiry crosses the wire as a Timestamp, in whole milliseconds.
	if !m.IsMember || !m.IsActive || m.HasLapsed || m.GetDaysRemaining() != 10 || m.GetMemberType() != "new" || m.ExpiresAt.AsTime().Nanosecond()%int(time.Millisecond) != 0 {
		t.Errorf("member: %v", m)
	}
}

// A user with no role of any kind still gets a member message, with the absent
// fields absent, which a client reads as undefined where TypeScript sent null.
func TestGetPortalContextReturnsDefaultsWhenTheUserHasNoRoles(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.signedUp(t, "u1")
	got := r.portal(t, "u1")
	if got.IsAdmin || got.IsScanner || got.IsBugTester || got.IsJudge || got.IsProjectLeader || got.Role != nil || got.JudgeId != nil || got.JudgeName != nil || len(got.Permissions) != 0 {
		t.Errorf("flags: %v", got)
	}
	if m := got.Member; m == nil || m.IsMember || m.IsActive || m.HasLapsed || m.ExpiresAt != nil || m.DaysRemaining != nil || m.MemberType != nil || m.RenewalCount != 0 {
		t.Errorf("member: %v", m)
	}
}

func TestGetPortalContextReadsTheJudgeAndTheLapsedMember(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.signedUp(t, "u1")
	r.exec(t, `INSERT INTO hackathon (name, start_date, end_date) VALUES ('h', now(), now())`)
	r.exec(t, `INSERT INTO judge (user_id, hackathon_id, name, is_active) SELECT 'u1', id, 'Alex Judge', true FROM hackathon`)
	r.exec(t, `INSERT INTO member (user_id, first_name, last_name, membership_start_date, membership_end_date, renewal_count)
		VALUES ('u1', 'Ada', 'Lovelace', now() - interval '400 days', now() - interval '30 days', 1)`)
	got := r.portal(t, "u1")
	if !got.IsJudge || got.GetJudgeName() != "Alex Judge" || got.GetJudgeId() == "" {
		t.Errorf("judge: %v", got)
	}
	if m := got.Member; m.IsMember || m.IsActive || !m.HasLapsed || m.GetDaysRemaining() != -30 || m.RenewalCount != 1 {
		t.Errorf("member: %v", m)
	}
}

func TestGetPortalContextRefusesAnAnonymousCaller(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	_, err := r.as("").GetPortalContext(t.Context(), connect.NewRequest(&queryv1.UserServiceGetPortalContextRequest{}))
	rpctest.Refused(t, "anonymous", err, connect.CodeUnauthenticated, "Not authenticated")
}
