// ports: packages/api/src/.internal-tests/routers.test.ts (member.checkStatus) and participant-edge.test.ts (7. Membership status arithmetic); no TS test of history
package member_test

import (
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/DataScience-GT/query/apps/api/internal/cache"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/rpctest"
)

func (r *rig) status(t *testing.T, id string) *queryv1.MemberServiceCheckStatusResponse {
	t.Helper()
	res, err := r.as(id).CheckStatus(t.Context(), connect.NewRequest(&queryv1.MemberServiceCheckStatusRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg
}

// Active and unexpired is a member, and nothing else is: not a profile that never
// joined, not a row whose year ran out, and not one switched off.
func TestCheckStatusIsPaidAndUnexpired(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "none", "current", "lapsed", "revoked", "profile")
	r.member(t, "current", true, in(30*day))
	r.member(t, "lapsed", true, in(-2*day))
	r.member(t, "revoked", false, in(30*day))
	r.member(t, "profile", false, nil)
	r.exec(t, `UPDATE member SET renewal_count = 2, member_type = 'continuous' WHERE user_id = 'current'`)

	if got := r.status(t, "none"); got.IsMember || got.IsActive || got.HasLapsed || got.ExpiresAt != nil || got.DaysRemaining != nil || got.MemberType != nil || got.RenewalCount != 0 {
		t.Errorf("no profile: %v", got)
	}

	got := r.status(t, "current")
	if !got.IsMember || !got.IsActive || got.HasLapsed || got.GetDaysRemaining() != 30 || got.GetMemberType() != "continuous" || got.RenewalCount != 2 {
		t.Errorf("current: %v", got)
	}
	if want := time.Now().Add(30 * day); got.ExpiresAt.AsTime().Sub(want).Abs() > time.Minute {
		t.Errorf("expires at %v, want about %v", got.ExpiresAt.AsTime(), want)
	}

	// Days remaining go negative, and the row reads as lapsed: renewing is the remedy.
	got = r.status(t, "lapsed")
	if got.IsMember || got.IsActive || !got.HasLapsed || got.GetDaysRemaining() != -2 {
		t.Errorf("lapsed: %v", got)
	}

	// Switched off by staff with the term still running is not a lapse, so the renew
	// prompt stays down.
	got = r.status(t, "revoked")
	if got.IsMember || got.IsActive || got.HasLapsed || got.GetDaysRemaining() != 30 {
		t.Errorf("revoked: %v", got)
	}

	// No end date: not active, and no days to count.
	got = r.status(t, "profile")
	if got.IsMember || got.IsActive || got.HasLapsed || got.DaysRemaining != nil || got.ExpiresAt != nil {
		t.Errorf("profile: %v", got)
	}
}

// Days remaining round up, so a term with an hour left has a day.
func TestCheckStatusRoundsDaysUp(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "soon")
	r.member(t, "soon", true, in(time.Hour))
	if got := r.status(t, "soon"); got.GetDaysRemaining() != 1 || !got.IsActive {
		t.Errorf("soon: %v", got)
	}
}

// The answer is kept 30 seconds, under a key of the person alone, and a staff grant
// or any other membership write evicts it.
func TestCheckStatusIsKeptAndEvicted(t *testing.T) {
	t.Parallel()
	r := newCachedRig(t)
	r.staff(t, "staff", "admin")
	r.users(t, "ada")
	if got := r.status(t, "ada"); got.IsMember {
		t.Fatalf("before: %v", got)
	}
	if _, ok := cache.Get[any](r.cache, "member:status:ada"); !ok {
		t.Error("the answer is not under member:status:ada")
	}
	r.member(t, "ada", true, in(30*day))
	if got := r.status(t, "ada"); got.IsMember {
		t.Error("the answer was read again inside its half minute")
	}
	if _, err := r.as("staff").AdminGrant(t.Context(), connect.NewRequest(&queryv1.MemberServiceAdminGrantRequest{UserId: "ada", Months: 1, Note: "x"})); err != nil {
		t.Fatal(err)
	}
	if got := r.status(t, "ada"); !got.IsMember {
		t.Errorf("after the grant: %v", got)
	}
}

func (r *rig) history(t *testing.T, id string) ([]*queryv1.MemberServiceHistoryEntry, error) {
	t.Helper()
	res, err := r.as(id).History(t.Context(), connect.NewRequest(&queryv1.MemberServiceHistoryRequest{}))
	if err != nil {
		return nil, err
	}
	return res.Msg.Items, nil
}

// The caller's history is theirs, newest first, and at most 50 rows. Somebody with
// no profile is not found, which is not the same as a member with nothing yet.
func TestHistoryIsTheCallersLastFiftyNewestFirst(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "ada", "bob", "none")
	r.member(t, "ada", true, in(30*day))
	r.member(t, "bob", true, in(30*day))
	r.exec(t, `INSERT INTO membership_history (member_id, action, start_date, end_date, notes, created_at)
		SELECT m.id, 'renewed', now(), now() + interval '1 year', 'row ' || n, now() - (n * interval '1 hour')
		FROM member m, generate_series(1, 60) AS n WHERE m.user_id = 'ada'`)
	r.exec(t, `INSERT INTO membership_history (member_id, action, start_date) SELECT id, 'joined', now() FROM member WHERE user_id = 'bob'`)

	got, err := r.history(t, "ada")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 50 || got[0].GetNotes() != "row 1" || got[49].GetNotes() != "row 50" || got[0].Action != "renewed" || got[0].EndDate == nil {
		t.Errorf("%d entries, first %v", len(got), got[0])
	}
	if got, err := r.history(t, "bob"); err != nil || len(got) != 1 || got[0].Action != "joined" || got[0].EndDate != nil {
		t.Errorf("bob: %v, %v", got, err)
	}
	r.exec(t, `DELETE FROM membership_history WHERE member_id = (SELECT id FROM member WHERE user_id = 'bob')`)
	if got, err := r.history(t, "bob"); err != nil || len(got) != 0 {
		t.Errorf("a member with no history: %v, %v", got, err)
	}
	_, err = r.history(t, "none")
	rpctest.Refused(t, "no profile", err, connect.CodeNotFound, "Member not found")
}

// The rows only move when a membership does, which every writer evicts, so they are
// kept a minute, "no member" included.
func TestHistoryIsKeptAndAGrantEvictsIt(t *testing.T) {
	t.Parallel()
	r := newCachedRig(t)
	r.staff(t, "staff", "admin")
	r.users(t, "ada")
	if _, err := r.history(t, "ada"); err == nil {
		t.Fatal("history before a profile")
	}
	r.member(t, "ada", true, in(30*day))
	if _, err := r.history(t, "ada"); err == nil {
		t.Error("the miss was not kept")
	}
	if _, err := r.as("staff").AdminGrant(t.Context(), connect.NewRequest(&queryv1.MemberServiceAdminGrantRequest{UserId: "ada", Months: 12, Note: "x"})); err != nil {
		t.Fatal(err)
	}
	got, err := r.history(t, "ada")
	if err != nil || len(got) != 1 || got[0].Action != "renewed" {
		t.Errorf("after the grant: %v, %v", got, err)
	}
}
