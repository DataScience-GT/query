// ports: packages/api/src/routers/judging/schedule.ts (the reads Promise.all ran together: the board and the preview are polled)
package judgingschedule_test

import (
	"testing"
	"time"

	"connectrpc.com/connect"

	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/testdb"
)

// The board is polled while judging runs, so a read that waited for each query in turn
// would be slower than the TypeScript, which sent the independent ones together.
func TestPreviewAndGetMakeNoMoreRoundTripsThanTheTypeScriptDid(t *testing.T) {
	t.Parallel()
	r := backupRig(t)
	preview := connect.NewRequest(&queryv1.JudgingScheduleServicePreviewRequest{HackathonId: r.hack, Timing: r.window()})
	// A first call opens the connections the reads then share: on a pool with one idle
	// connection, the first of a few reads can end before the others have one to start on.
	if _, err := r.svc.Preview(t.Context(), preview); err != nil {
		t.Fatal(err)
	}

	ctx, trips := testdb.CountQueries(t.Context())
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
	// The re-balance runs at most every 30 seconds, so the next read finds one due.
	saved.now = saved.now.Add(time.Minute)
	ctx, trips = testdb.CountQueries(t.Context())
	if _, err := saved.svc.Get(ctx, get); err != nil {
		t.Fatal(err)
	}
	// The edition, the due drafts, the re-balance switch, the board (schedule, then the
	// rest), the switch again, and the judges with the drafts.
	if got := trips(); got != 7 {
		t.Errorf("get: %d round trips, want 7", got)
	}
}
