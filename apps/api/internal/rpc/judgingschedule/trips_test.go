// ports: packages/api/src/routers/judging/schedule.ts (the reads Promise.all ran together: the board and the preview are polled)
package judgingschedule_test

import (
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"

	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/testdb"
)

// warmPool opens n idle connections up front so every query in a parallel wave
// starts immediately instead of waiting on a fresh TCP/SCRAM dial while faster
// siblings finish.
func warmPool(t *testing.T, pool *pgxpool.Pool, n int) {
	t.Helper()
	conns := make([]*pgxpool.Conn, n)
	for i := range conns {
		c, err := pool.Acquire(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		conns[i] = c
	}
	for _, c := range conns {
		c.Release()
	}
}

// The board is polled while judging runs, so a read that waited for each query in turn
// would be slower than the TypeScript, which sent the independent ones together.
func TestPreviewAndGetMakeNoMoreRoundTripsThanTheTypeScriptDid(t *testing.T) {
	t.Parallel()
	const simulatedRTT = 25 * time.Millisecond

	r := backupRig(t)
	preview := connect.NewRequest(&queryv1.JudgingScheduleServicePreviewRequest{HackathonId: r.hack, Timing: r.window()})
	warmPool(t, r.pool, 5)

	ctx, trips := testdb.CountQueriesWithDelay(t.Context(), simulatedRTT)
	if _, err := r.svc.Preview(ctx, preview); err != nil {
		t.Fatal(err)
	}
	// The edition, whether a schedule is saved, then the inventory and the roster.
	if got := trips(); got != 4 {
		t.Errorf("preview: %d round trips, want 4", got)
	}

	saved := newRig(t)
	get := connect.NewRequest(&queryv1.JudgingScheduleServiceGetRequest{HackathonId: saved.hack})
	if _, err := saved.svc.Get(t.Context(), get); err != nil {
		t.Fatal(err)
	}
	warmPool(t, saved.pool, 6)
	// The re-balance runs at most every 30 seconds, so the next read finds one due.
	saved.now = saved.now.Add(time.Minute)
	ctx, trips = testdb.CountQueriesWithDelay(t.Context(), simulatedRTT)
	if _, err := saved.svc.Get(ctx, get); err != nil {
		t.Fatal(err)
	}
	// The edition, the due drafts, the re-balance switch, the board (schedule, then the
	// rest), the switch again, and the judges with the drafts.
	if got := trips(); got != 7 {
		t.Errorf("get: %d round trips, want 7", got)
	}
}
