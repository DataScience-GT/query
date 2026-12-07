// ports: none, the TypeScript tests stubbed the itinerary's re-balance (assigned-judge.test.ts) and never ran it
package judgingschedule_test

import (
	"net/http"
	"testing"
	"time"

	"connectrpc.com/connect"

	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1/queryv1connect"
	"github.com/DataScience-GT/query/sites/backend/internal/jstime"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/judgingdesk"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/rpctest"
)

// A judge reading their itinerary is what moves the presentations of a judge who left,
// through the same re-balance the board runs: the desk is handed the service's.
func TestAJudgesItineraryRebalancesTheEditionThroughTheSchedulesRebalance(t *testing.T) {
	t.Parallel()
	r, cy := rebalanceRig(t)
	// The desk reads the clock itself, so the presence rows are written against it.
	r.now = jstime.Millis(time.Now())
	r.leave(r.ada)
	r.here(r.bea)
	r.here(cy)
	desk := rpctest.Start(t, r.pool, func(opts ...connect.HandlerOption) (string, http.Handler) {
		return queryv1connect.NewJudgingDeskServiceHandler(judgingdesk.New(r.pool, "secret", r.svc.RebalanceIfDue), opts...)
	})
	judge := queryv1connect.NewJudgingDeskServiceClient(http.DefaultClient, desk.URL, rpctest.As(r.admin))

	if _, err := call(t, judge.Itinerary, &queryv1.JudgingDeskServiceItineraryRequest{HackathonId: r.hack}); err != nil {
		t.Fatal(err)
	}

	if r.gives(r.p2) != cy || r.gives(r.p3) != r.bea {
		t.Errorf("P2 = %q, P3 = %q", r.gives(r.p2), r.gives(r.p3))
	}
	if rows := r.audits("judging.schedule.rebalance"); len(rows) != 1 {
		t.Errorf("audit = %v", rows)
	}
}
