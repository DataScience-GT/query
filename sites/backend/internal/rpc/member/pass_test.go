// ports: packages/api/src/routers/member.ts (myPass, rotatePass); no TS test
package member_test

import (
	"errors"
	"testing"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/sites/backend/internal/cache"
	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/rpctest"
)

func (r *rig) myPass(t *testing.T, id string) *queryv1.MemberServicePass {
	t.Helper()
	res, err := r.as(id).MyPass(t.Context(), connect.NewRequest(&queryv1.MemberServiceMyPassRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg.Pass
}

func (r *rig) rotate(t *testing.T, id string) (string, error) {
	t.Helper()
	res, err := r.as(id).RotatePass(t.Context(), connect.NewRequest(&queryv1.MemberServiceRotatePassRequest{}))
	if err != nil {
		return "", err
	}
	return res.Msg.PassCode, nil
}

func TestMyPassIsTheCallersOwnPass(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "ada", "none", "other")
	r.member(t, "ada", true, in(30*day))
	r.member(t, "other", true, in(30*day))
	var want string
	r.scan(t, `SELECT pass_code FROM member WHERE user_id = 'ada'`)(&want)

	if got := r.myPass(t, "ada"); got == nil || got.PassCode != want || got.FirstName != "Ada" || got.LastName != "Lovelace" {
		t.Errorf("pass = %v, want %s", got, want)
	}
	if got := r.myPass(t, "none"); got != nil {
		t.Errorf("a user with no profile has a pass: %v", got)
	}
}

// Rotating kills a pass that was photographed or shared: the old code finds nobody,
// as the scanner at the door looks passes up by value, and the new one finds the
// member. Only the caller's own pass moves.
func TestRotatingThePassKillsTheOldOne(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "ada", "other")
	r.member(t, "ada", true, in(30*day))
	r.member(t, "other", true, in(30*day))
	q := dbq.New(r.pool)
	old := r.myPass(t, "ada").PassCode
	var otherBefore string
	r.scan(t, `SELECT pass_code FROM member WHERE user_id = 'other'`)(&otherBefore)
	if found, err := q.MemberByPass(t.Context(), old); err != nil || found.UserID != "ada" {
		t.Fatalf("the pass before: %v, %v", found, err)
	}

	fresh, err := r.rotate(t, "ada")
	if err != nil {
		t.Fatal(err)
	}
	if fresh == old || fresh == "" {
		t.Fatalf("rotated to %q from %q", fresh, old)
	}
	if _, err := q.MemberByPass(t.Context(), old); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("the old pass still finds somebody: %v", err)
	}
	if found, err := q.MemberByPass(t.Context(), fresh); err != nil || found.UserID != "ada" {
		t.Errorf("the new pass: %v, %v", found, err)
	}
	if got := r.myPass(t, "ada").PassCode; got != fresh {
		t.Errorf("my pass %s, want %s", got, fresh)
	}
	var otherAfter string
	r.scan(t, `SELECT pass_code FROM member WHERE user_id = 'other'`)(&otherAfter)
	if otherAfter != otherBefore {
		t.Error("rotating moved somebody else's pass")
	}

	// Every rotation is a new random pass, not a counter.
	again, err := r.rotate(t, "ada")
	if err != nil || again == fresh || again == old {
		t.Errorf("second rotation %q, %v", again, err)
	}
}

func TestRotatingNeedsAProfile(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "none")
	_, err := r.rotate(t, "none")
	rpctest.Refused(t, "no profile", err, connect.CodeNotFound, "You do not have a member profile yet.")
}

// The member row is cached with its pass, so rotating has to evict it or the old
// code keeps showing as the member's own.
func TestRotatingEvictsTheCachedMember(t *testing.T) {
	t.Parallel()
	r := newCachedRig(t)
	r.users(t, "ada")
	r.member(t, "ada", true, in(30*day))
	old := r.me(t, "ada").PassCode
	if _, ok := cache.Get[any](r.cache, "member:me:ada"); !ok {
		t.Fatal("me was not kept")
	}
	fresh, err := r.rotate(t, "ada")
	if err != nil {
		t.Fatal(err)
	}
	if got := r.me(t, "ada").PassCode; got != fresh || got == old {
		t.Errorf("me shows pass %s, want %s", got, fresh)
	}
}
