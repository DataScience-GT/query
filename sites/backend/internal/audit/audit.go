// Package audit writes audit_logs: who did what to what, for the admin actions
// and the security events worth keeping.
package audit

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"time"

	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
)

const (
	// pruneInterval is how often a process prunes, however many rows it writes.
	pruneInterval = time.Hour
	// retainRoutine is how long an event is kept. Retention used to run from a cron
	// that hit a public route with a bearer secret, and stopped silently if the
	// workflow was disabled or the secret rotated. It is tied to writes now: rows
	// only accumulate when something writes them, so pruning on write is
	// self-regulating.
	retainRoutine = 90 * 24 * time.Hour
	// retainCritical is how long a critical event is kept: the ones worth keeping.
	retainCritical = 365 * 24 * time.Hour
	pruneTimeout   = 30 * time.Second
)

// Entry is one row.
type Entry struct {
	// UserID is who acted. Empty is NULL, for a system action.
	UserID string
	Action string
	// ResourceID is what was acted on. Empty is NULL.
	ResourceID string
	// Severity is critical for anything irreversible or forced past a refusal.
	// Empty is info.
	Severity dbq.SecuritySeverity
	// Metadata is stored as jsonb. Nil is {}.
	Metadata map[string]any
}

// Recorder writes the rows and prunes the old ones.
type Recorder struct {
	q   *dbq.Queries
	now func() time.Time

	mu        sync.Mutex
	lastPrune time.Time
	wg        sync.WaitGroup // the prune goroutine, for a test to wait on
}

// New writes through db, which is a pool: see Record.
func New(db dbq.DBTX) *Recorder { return &Recorder{q: dbq.New(db), now: time.Now} }

// Record writes an entry and never fails. A delete that succeeded and went
// unrecorded is bad, but one refused because the logging table was busy is worse,
// and would be indistinguishable from the guard doing its job. If the trail
// cannot be written, the log is the only remaining record that it was tried.
//
// Call it after the change commits, never inside the change's transaction: a
// failed insert there aborts the session and turns COMMIT into a silent ROLLBACK.
func (r *Recorder) Record(ctx context.Context, e Entry) {
	metadata := []byte("{}")
	if e.Metadata != nil {
		var err error
		if metadata, err = json.Marshal(e.Metadata); err != nil {
			slog.Error("audit: encode metadata", "action", e.Action, "err", err)
			return
		}
	}
	row := dbq.InsertAuditLogParams{Action: e.Action, Severity: severityOrInfo(e.Severity), Metadata: metadata}
	if e.UserID != "" {
		row.UserID = &e.UserID
	}
	if e.ResourceID != "" {
		row.ResourceID = &e.ResourceID
	}
	if err := r.q.InsertAuditLog(ctx, row); err != nil {
		slog.Error("audit: record failed", "action", e.Action, "err", err)
		return
	}
	// Housekeeping rides along with the write that created the need for it.
	r.MaybePrune()
}

func severityOrInfo(s dbq.SecuritySeverity) dbq.SecuritySeverity {
	if s == "" {
		return dbq.SecuritySeverityInfo
	}
	return s
}

// MaybePrune deletes expired rows, at most once an hour per process. It does not
// wait and says nothing on success: a full audit table is a much smaller problem
// than an admin action that fails because housekeeping did. The high-volume
// writer calls it too, so rate-limit and injection events are pruned without any
// admin taking an action.
func (r *Recorder) MaybePrune() {
	now := r.now()
	r.mu.Lock()
	// Stamped before the delete, so concurrent calls do not all decide to prune.
	due := now.Sub(r.lastPrune) >= pruneInterval
	if due {
		r.lastPrune = now
	}
	r.mu.Unlock()
	if due {
		r.wg.Go(func() { r.prune(now) })
	}
}

func (r *Recorder) prune(now time.Time) {
	ctx, cancel := context.WithTimeout(context.Background(), pruneTimeout)
	defer cancel()
	if err := r.q.PruneRoutineAuditLogs(ctx, now.Add(-retainRoutine)); err != nil {
		slog.Error("audit: retention prune failed", "err", err)
		return
	}
	if err := r.q.PruneAllAuditLogs(ctx, now.Add(-retainCritical)); err != nil {
		slog.Error("audit: retention prune failed", "err", err)
	}
}
