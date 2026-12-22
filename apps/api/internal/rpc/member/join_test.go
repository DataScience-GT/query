package member_test

import (
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/DataScience-GT/query/apps/api/internal/cache"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/membership"
	"github.com/DataScience-GT/query/apps/api/internal/portalctx"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/rpctest"
)

func (r *rig) join(t *testing.T, id string, bootcamp bool) (time.Time, error) {
	t.Helper()
	res, err := r.as(id).Join(t.Context(), connect.NewRequest(&queryv1.MemberServiceJoinRequest{Bootcamp: bootcamp}))
	if err != nil {
		return time.Time{}, err
	}
	return res.Msg.MembershipEndDate.AsTime(), nil
}

// membership.Join has the rules; this is the caller's own row, and nobody else's.
func TestJoinMakesTheCallerAMember(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "ada", "bob")

	before := time.Now()
	end, err := r.join(t, "ada", true)
	if err != nil {
		t.Fatal(err)
	}
	if want := before.AddDate(1, 0, 0); end.Sub(want).Abs() > time.Minute {
		t.Errorf("ends %v, want about %v", end, want)
	}
	m := r.me(t, "ada")
	if m == nil || !m.IsActive || !m.MembershipEndDate.AsTime().Equal(end) || !m.BootcampMember || m.GetBootcampTerm() != membership.CurrentTerm(time.Now()) {
		t.Errorf("member = %+v", m)
	}
	if n := r.count(t, `SELECT count(*) FROM member`); n != 1 {
		t.Errorf("%d member rows", n)
	}
	// A repeat answers with the year already held.
	if again, err := r.join(t, "ada", false); err != nil || !again.Equal(end) {
		t.Errorf("again = %v, %v", again, err)
	}
	if m := r.me(t, "ada"); !m.BootcampMember {
		t.Error("joining without the bootcamp took it off")
	}
}

func TestJoinRefusesAMembershipAnOfficerEnded(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "ada")
	r.member(t, "ada", false, in(-day))
	_, err := r.join(t, "ada", false)
	rpctest.Refused(t, "ended", err, connect.CodePermissionDenied, "An officer ended this membership. Contact an officer to rejoin.")
}

// The portal context gates the sidebar and lives five minutes: left in place, a
// member who just joined is told to join.
func TestJoinEvictsWhatReportsTheMembership(t *testing.T) {
	t.Parallel()
	r := newCachedRig(t)
	r.users(t, "ada")
	keys := []string{"member:me:ada", "member:status:ada", "member:history:ada", portalctx.Key("ada"), "members:list:all:50:0"}
	for _, key := range keys {
		r.cache.Set(key, "stale", time.Minute)
	}
	if _, err := r.join(t, "ada", false); err != nil {
		t.Fatal(err)
	}
	for _, key := range keys {
		if _, ok := cache.Get[string](r.cache, key); ok {
			t.Errorf("%s was kept", key)
		}
	}
}
