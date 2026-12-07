// ports: none, new in the Go backend (packages/api/src/middleware/audit.ts had no test)
package audit

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	"github.com/DataScience-GT/query/sites/backend/internal/testdb"
)

type row struct {
	userID, resourceID *string
	action, severity   string
	metadata           string
}

// recorder writes through pool, and the test waits for the prune that a write starts.
func recorder(t *testing.T, pool *pgxpool.Pool) *Recorder {
	t.Helper()
	r := New(pool)
	t.Cleanup(r.wg.Wait)
	return r
}

func rows(t *testing.T, pool *pgxpool.Pool) []row {
	t.Helper()
	res, err := pool.Query(t.Context(), `SELECT user_id, resource_id, action, severity::text, coalesce(metadata::text, '') FROM audit_logs ORDER BY created_at, action`)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Close()
	var out []row
	for res.Next() {
		var r row
		if err := res.Scan(&r.userID, &r.resourceID, &r.action, &r.severity, &r.metadata); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	return out
}

func TestRecordDefaultsToInfoWithEmptyMetadataAndNullIDs(t *testing.T) {
	pool, _ := testdb.New(t)
	recorder(t, pool).Record(t.Context(), Entry{Action: "system.sweep"})
	got := rows(t, pool)
	if len(got) != 1 || got[0].userID != nil || got[0].resourceID != nil || got[0].action != "system.sweep" || got[0].severity != "info" || got[0].metadata != "{}" {
		t.Errorf("rows = %+v", got)
	}
}

func TestRecordStoresEveryField(t *testing.T) {
	pool, _ := testdb.New(t)
	recorder(t, pool).Record(t.Context(), Entry{
		UserID:     "admin_1",
		Action:     "member.delete",
		ResourceID: "member_9",
		Severity:   dbq.SecuritySeverityCritical,
		Metadata:   map[string]any{"reason": "duplicate", "count": 2},
	})
	got := rows(t, pool)
	if len(got) != 1 || got[0].userID == nil || *got[0].userID != "admin_1" || got[0].resourceID == nil || *got[0].resourceID != "member_9" || got[0].severity != "critical" {
		t.Fatalf("rows = %+v", got)
	}
	var metadata map[string]any
	if err := json.Unmarshal([]byte(got[0].metadata), &metadata); err != nil || metadata["reason"] != "duplicate" || metadata["count"] != float64(2) {
		t.Errorf("metadata = %s, %v", got[0].metadata, err)
	}
}

// A delete that succeeded and went unrecorded is bad, but one refused because the
// logging table was busy is worse.
func TestRecordNeverFailsTheAction(t *testing.T) {
	t.Parallel()
	r := New(brokenDB{})
	r.Record(t.Context(), Entry{Action: "member.delete"})
	r.Record(t.Context(), Entry{Action: "member.delete", Metadata: map[string]any{"bad": make(chan int)}})
	r.wg.Wait()
}

type brokenDB struct{}

func (brokenDB) Exec(context.Context, string, ...any) (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, errors.New("table is busy")
}
func (brokenDB) Query(context.Context, string, ...any) (pgx.Rows, error) {
	return nil, errors.New("table is busy")
}
func (brokenDB) QueryRow(context.Context, string, ...any) pgx.Row { panic("not used") }

func insertAged(t *testing.T, pool *pgxpool.Pool, action, severity string, age time.Duration) {
	t.Helper()
	if _, err := pool.Exec(t.Context(),
		`INSERT INTO audit_logs (action, severity, created_at) VALUES ($1, $2::security_severity, now() - make_interval(secs => $3))`,
		action, severity, age.Seconds()); err != nil {
		t.Fatal(err)
	}
}

func actions(t *testing.T, pool *pgxpool.Pool) map[string]bool {
	t.Helper()
	out := map[string]bool{}
	for _, r := range rows(t, pool) {
		out[r.action] = true
	}
	return out
}

const day = 24 * time.Hour

// Routine rows go after 90 days and critical ones after a year.
func TestPruneKeepsCriticalRowsLongerThanRoutineOnes(t *testing.T) {
	pool, _ := testdb.New(t)
	insertAged(t, pool, "routine.old", "info", 91*day)
	insertAged(t, pool, "warn.old", "warn", 91*day)
	insertAged(t, pool, "routine.recent", "info", 89*day)
	insertAged(t, pool, "critical.old", "critical", 200*day)
	insertAged(t, pool, "critical.ancient", "critical", 366*day)
	insertAged(t, pool, "routine.ancient", "info", 400*day)

	r := recorder(t, pool)
	r.MaybePrune()
	r.wg.Wait()

	got := actions(t, pool)
	for _, kept := range []string{"routine.recent", "critical.old"} {
		if !got[kept] {
			t.Errorf("%s was pruned", kept)
		}
	}
	for _, gone := range []string{"routine.old", "warn.old", "critical.ancient", "routine.ancient"} {
		if got[gone] {
			t.Errorf("%s was kept", gone)
		}
	}
}

// Pruning is tied to writes and happens at most once an hour per process.
func TestPruningRunsAtMostOncePerInterval(t *testing.T) {
	pool, _ := testdb.New(t)
	now := time.Now()
	r := recorder(t, pool)
	r.now = func() time.Time { return now }

	insertAged(t, pool, "first", "info", 100*day)
	r.MaybePrune()
	r.wg.Wait()
	if actions(t, pool)["first"] {
		t.Fatal("the first call did not prune")
	}

	insertAged(t, pool, "second", "info", 100*day)
	now = now.Add(59 * time.Minute)
	r.MaybePrune()
	r.wg.Wait()
	if !actions(t, pool)["second"] {
		t.Fatal("pruned again inside the interval")
	}

	now = now.Add(2 * time.Minute)
	r.MaybePrune()
	r.wg.Wait()
	if actions(t, pool)["second"] {
		t.Fatal("did not prune after the interval")
	}
}

// Housekeeping rides along with the write that created the need for it.
func TestRecordPrunesAfterWriting(t *testing.T) {
	pool, _ := testdb.New(t)
	insertAged(t, pool, "expired", "info", 100*day)
	r := recorder(t, pool)
	r.Record(t.Context(), Entry{Action: "fresh"})
	r.wg.Wait()
	got := actions(t, pool)
	if got["expired"] || !got["fresh"] {
		t.Errorf("actions = %v", got)
	}
}
