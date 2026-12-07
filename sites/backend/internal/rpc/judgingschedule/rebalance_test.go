// ports: packages/api/src/.internal-tests/schedule-judges.test.ts (re-balancing judges on their own)
package judgingschedule_test

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"

	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/judging"
)

// rebalanceRig has re-balancing on and four judges: Ada, who left, holds P2; Bea is on
// P3 and Grace on P4; Cy is free. Bea and Cy are in G1 and seen half a minute ago.
func rebalanceRig(t *testing.T, opts ...option) (*rig, string) {
	t.Helper()
	r := newRig(t, opts...)
	r.exec(`UPDATE judging_config SET auto_rebalance = true WHERE hackathon_id = $1`, r.hack)
	cy := r.judge(54, "member", "Cy")
	r.give(r.p2, r.ada)
	r.give(r.p3, r.bea)
	r.give(r.p4, r.grace)
	r.leave(r.ada)
	r.here(r.bea)
	r.here(cy)
	return r, cy
}

func (r *rig) here(judge string) {
	r.exec(`DELETE FROM judging_presence WHERE judge_id = $1`, judge)
	r.sit(judge, r.g1, 30*time.Second, nil)
}

func (r *rig) leave(judge string) {
	r.exec(`DELETE FROM judging_presence WHERE judge_id = $1`, judge)
	left := 6 * time.Minute
	r.sit(judge, r.g1, 7*time.Minute, &left)
}

func (r *rig) quiet(judge string, ago time.Duration) {
	r.exec(`DELETE FROM judging_presence WHERE judge_id = $1`, judge)
	r.sit(judge, r.g1, ago, nil)
}

// gives is the judge an appointment holds, "" for none.
func (r *rig) gives(appointment string) string {
	if j := r.judgeOf(appointment); j != nil {
		return *j
	}
	return ""
}

func TestRebalanceMovesAJudgesUpcomingPresentationsToOneWhoIsHereAndNobodyElses(t *testing.T) {
	t.Parallel()
	r, cy := rebalanceRig(t)

	board := r.get(t)

	if got := []string{r.gives(r.p1), r.gives(r.p2), r.gives(r.p3), r.gives(r.p4)}; !slices.Equal(got, []string{"", cy, r.bea, r.grace}) {
		t.Errorf("judges = %v", got)
	}
	j := board.Judging
	if !j.AutoRebalance || !j.LastRebalancedAt.AsTime().Equal(r.now) || j.LastRebalanceChanged != 1 {
		t.Errorf("judging = %v", j)
	}
	rows := r.audits("judging.schedule.rebalance")
	if len(rows) != 1 || rows[0]["userId"].(*string) != nil || *rows[0]["resourceId"].(*string) != r.hack || rows[0]["metadata"].(map[string]any)["changed"] != float64(1) {
		t.Errorf("audit = %v", rows)
	}
}

func TestRebalanceGivesAPresentationWithNoJudgeToOneWhoIsHere(t *testing.T) {
	t.Parallel()
	r, _ := rebalanceRig(t)
	r.exec(`UPDATE judging_appointment SET assigned_judge_id = NULL WHERE id = $1`, r.p3)
	r.here(r.ada)

	r.get(t)

	if r.gives(r.p3) == "" || r.gives(r.p2) != r.ada {
		t.Errorf("P3 = %q, P2 = %q", r.gives(r.p3), r.gives(r.p2))
	}
}

func TestRebalanceLeavesAlonePresentationThatHasStartedOrHasADraft(t *testing.T) {
	t.Parallel()
	r, _ := rebalanceRig(t)
	// Ada's P2 has a draft; her P1 started at 14:00 and is over.
	r.give(r.p1, r.ada)
	r.begun(r.ada, r.e2, r.general, nil)

	r.get(t)

	if r.gives(r.p2) != r.ada || r.gives(r.p1) != r.ada || len(r.audits("judging.schedule.rebalance")) != 0 {
		t.Errorf("P1 = %q, P2 = %q", r.gives(r.p1), r.gives(r.p2))
	}
}

func TestRebalanceTreatsAJudgeQuietFor11MinutesAsGoneOneWhoJustWalkedOffAsHereAndOneNotYetDueAsHere(t *testing.T) {
	t.Parallel()
	r, cy := rebalanceRig(t)
	r.quiet(r.ada, 9*time.Minute)
	r.get(t)
	if r.gives(r.p2) != r.ada {
		t.Errorf("quiet for 9 minutes: P2 = %q", r.gives(r.p2))
	}

	// The next read is half a minute on, so the throttle lets it through.
	r.now = r.now.Add(31 * time.Second)
	r.quiet(r.ada, 11*time.Minute)
	r.get(t)
	if r.gives(r.p2) != cy {
		t.Errorf("quiet for 11 minutes: P2 = %q", r.gives(r.p2))
	}

	// Never seen, but P2 is half an hour away: Ada keeps it.
	r.now = r.now.Add(31 * time.Second)
	r.give(r.p2, r.ada)
	r.exec(`DELETE FROM judging_presence WHERE judge_id = $1`, r.ada)
	r.get(t)
	if r.gives(r.p2) != r.ada {
		t.Errorf("never seen: P2 = %q", r.gives(r.p2))
	}
}

func TestRebalanceGivesFreedWorkOnlyToMembersWhoAreHereNotOneWhoNeverArrived(t *testing.T) {
	t.Parallel()
	r, cy := rebalanceRig(t)
	// Cy never checked in and holds nothing near; Bea is here and now free.
	r.exec(`UPDATE judging_appointment SET assigned_judge_id = NULL WHERE id = $1`, r.p3)
	r.exec(`DELETE FROM judging_presence WHERE judge_id = $1`, cy)

	r.get(t)

	got := []string{r.gives(r.p2), r.gives(r.p3)}
	if !slices.Contains(got, r.bea) || slices.Contains(got, cy) {
		t.Errorf("P2 and P3 = %v", got)
	}
}

func TestRebalanceLeavesWhatAMemberWhoNeverArrivedHoldsAndGivesThemNothingMore(t *testing.T) {
	t.Parallel()
	r, cy := rebalanceRig(t)
	// Cy never checked in but holds P3, which is not due for half an hour.
	r.give(r.p3, cy)
	r.exec(`DELETE FROM judging_presence WHERE judge_id = $1`, cy)

	r.get(t)

	if r.gives(r.p3) != cy || r.gives(r.p2) != r.bea {
		t.Errorf("P3 = %q, P2 = %q", r.gives(r.p3), r.gives(r.p2))
	}
}

func TestRebalanceFreesWhatAGuestHoldsOnceTheirSessionHasLapsedAndGivesThemNothing(t *testing.T) {
	t.Parallel()
	r, cy := rebalanceRig(t)
	// Grace's 8 hours ran out a minute ago; a member takes the sponsor's presentation.
	r.exec(`UPDATE judging_guest_session SET created_at = $1, expires_at = $2`, r.now.Add(-8*time.Hour-time.Minute), r.now.Add(-time.Minute))

	r.get(t)

	if p4 := r.gives(r.p4); p4 == "" || p4 == r.grace || r.gives(r.p2) != cy {
		t.Errorf("P4 = %q, P2 = %q", p4, r.gives(r.p2))
	}
}

func TestRebalanceGivesNothingToAGuestNoOrganizerHasLetIn(t *testing.T) {
	t.Parallel()
	r, cy := rebalanceRig(t)
	// Grace scanned the room's code and gave a name, and is waiting at the door.
	r.exec(`UPDATE judging_guest_session SET admitted_at = NULL`)

	r.get(t)

	if p4 := r.gives(r.p4); p4 == "" || p4 == r.grace || r.gives(r.p2) != cy {
		t.Errorf("P4 = %q, P2 = %q", p4, r.gives(r.p2))
	}
}

func TestRebalanceGivesUpQuietlyWhenPresenceChangedUnderTheLock(t *testing.T) {
	t.Parallel()
	var r *rig
	var once sync.Once
	r, _ = rebalanceRig(t, withDB(func(pool *pgxpool.Pool) judging.DB {
		// Ada was gone on the first read and has heartbeated by the second.
		return hookDB{Pool: pool, before: func() {
			once.Do(func() { r.here(r.ada) })
		}}
	}))

	r.get(t)

	if r.gives(r.p2) != r.ada || len(r.audits("judging.schedule.rebalance")) != 0 {
		t.Errorf("P2 = %q", r.gives(r.p2))
	}
}

func TestRebalanceDoesNothingWhenTheOrganiserTurnedItOffAndSaysSo(t *testing.T) {
	t.Parallel()
	r, _ := rebalanceRig(t)
	res, err := call(t, r.as(r.admin).SetAutoRebalance, &queryv1.JudgingScheduleServiceSetAutoRebalanceRequest{HackathonId: r.hack, Enabled: false})
	if err != nil || res.Enabled {
		t.Fatalf("switch = %v, %v", res, err)
	}
	rows := r.audits("judging.schedule.setAutoRebalance")
	if len(rows) != 1 || rows[0]["metadata"].(map[string]any)["enabled"] != false {
		t.Errorf("audit = %v", rows)
	}

	board := r.get(t)

	if r.gives(r.p2) != r.ada || board.Judging.AutoRebalance {
		t.Errorf("P2 = %q, auto %v", r.gives(r.p2), board.Judging.AutoRebalance)
	}
}

func TestSetAutoRebalanceRefusesAnyoneButAnAdminToSwitchIt(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	_, err := call(t, r.stranger().SetAutoRebalance, &queryv1.JudgingScheduleServiceSetAutoRebalanceRequest{HackathonId: r.hack})
	refused(t, err, connect.CodePermissionDenied, "Admin access required")
}

func TestRebalanceIfDueNeverFailsTheReadItRidesOn(t *testing.T) {
	t.Parallel()
	r, _ := rebalanceRig(t)
	// The database is out of reach: a cancelled request is how a read of it fails.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	r.svc.RebalanceIfDue(ctx, r.hack, r.now)

	if r.gives(r.p2) != r.ada {
		t.Errorf("P2 = %q", r.gives(r.p2))
	}
}

// Last in the file's order of play: it moves the clock on.
func TestRebalanceRunsAtMostOnceEvery30Seconds(t *testing.T) {
	t.Parallel()
	r, cy := rebalanceRig(t)
	r.get(t)
	if r.gives(r.p2) != cy {
		t.Fatalf("P2 = %q", r.gives(r.p2))
	}

	// Cy leaves too and P2 is Cy's now.
	r.leave(cy)
	r.now = r.now.Add(10 * time.Second)
	r.get(t)
	if r.gives(r.p2) != cy {
		t.Errorf("10 seconds on: P2 = %q", r.gives(r.p2))
	}

	// Bea holds P3 at the same time, so nobody can take it: it is freed.
	r.now = r.now.Add(21 * time.Second)
	r.get(t)
	if r.gives(r.p2) == cy {
		t.Errorf("31 seconds on: P2 is still Cy's")
	}
}
