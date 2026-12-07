// ports: packages/api/src/.internal-tests/judge-edge.test.ts (3. Removing a judge, isJudge and its cache); no TS test for the rest of judge.isJudge
package judge_test

import (
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/DataScience-GT/query/sites/backend/internal/cache"
	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
)

func (r *rig) isJudge(t *testing.T, user string, hackathon *string) *queryv1.JudgeServiceIsJudgeResponse {
	t.Helper()
	res, err := r.as(user).IsJudge(t.Context(), connect.NewRequest(&queryv1.JudgeServiceIsJudgeRequest{HackathonId: hackathon}))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg
}

func TestIsJudgeIsTrueOnlyForAnApprovedJudgeOfThatEdition(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, other := r.edition(t, "is-judge"), r.edition(t, "is-judge-other")
	approved, waiting, nobody := r.user(t, "approved"), r.user(t, "waiting"), r.user(t, "nobody")
	id := r.rostered(t, approved, h, true)
	r.rostered(t, waiting, h, false)

	if got := r.isJudge(t, approved, &h); !got.IsJudge || got.GetJudgeId() != id || got.GetName() != "Judge approved" || got.GetHackathonId() != h {
		t.Errorf("approved: %+v", got)
	}
	for who, edition := range map[string]string{waiting: h, nobody: h, approved: other} {
		if got := r.isJudge(t, who, &edition); got.IsJudge || got.JudgeId != nil || got.Name != nil || got.GetHackathonId() != edition {
			t.Errorf("%s at %s: %+v", who, edition, got)
		}
	}
}

func TestIsJudgeWithNoEditionNamedIsAboutTheCurrentEdition(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	u := r.user(t, "judge")

	// No edition at all: there is nothing to be a judge of.
	if got := r.isJudge(t, u, nil); got.IsJudge || got.HackathonId != nil || got.JudgeId != nil {
		t.Errorf("no edition: %+v", got)
	}

	h := r.edition(t, "current")
	r.rostered(t, u, h, true)
	if got := r.isJudge(t, u, nil); !got.IsJudge || got.GetHackathonId() != h {
		t.Errorf("current: %+v", got)
	}
}

func TestIsJudgeIsKeptForAMinuteAndEveryWriteHereForgetsIt(t *testing.T) {
	t.Parallel()
	r := cached(t)
	h, admin, u := r.edition(t, "kept"), r.user(t, "admin", "admin"), r.user(t, "judge")
	id := r.rostered(t, u, h, true)

	if !r.isJudge(t, u, &h).IsJudge {
		t.Fatal("not a judge")
	}
	// Behind the cache's back: the answer is the kept one.
	r.exec(t, `UPDATE judge SET is_active = false WHERE id = $1`, id)
	if !r.isJudge(t, u, &h).IsJudge {
		t.Error("the answer was read again")
	}

	// A write of the service evicts judge:*, so the change shows on the next call.
	if err := r.setActive(t, admin, id, false); err != nil {
		t.Fatal(err)
	}
	if r.isJudge(t, u, &h).IsJudge {
		t.Error("still a judge after the approval was taken away")
	}
	if err := r.setActive(t, admin, id, true); err != nil {
		t.Fatal(err)
	}
	if !r.isJudge(t, u, &h).IsJudge {
		t.Error("not a judge after approval")
	}
}

func TestAReadDoesNotEvictAndAWriteEvictsTheJudgeNamespaceOnly(t *testing.T) {
	t.Parallel()
	r := cached(t)
	h, admin, u := r.edition(t, "namespace"), r.user(t, "admin", "admin"), r.user(t, "judge")
	id := r.rostered(t, u, h, true)
	r.cache.Set("judge:other:list", "kept", time.Minute)
	r.cache.Set("hackathon:list", "kept", time.Minute)

	r.list(t, admin, nil)
	if _, ok := cache.Get[string](r.cache, "judge:other:list"); !ok {
		t.Fatal("a read evicted the namespace")
	}
	if err := r.setActive(t, admin, id, false); err != nil {
		t.Fatal(err)
	}
	if _, ok := cache.Get[string](r.cache, "judge:other:list"); ok {
		t.Error("the write left judge:* in the cache")
	}
	if _, ok := cache.Get[string](r.cache, "hackathon:list"); !ok {
		t.Error("the write evicted another namespace")
	}
}
