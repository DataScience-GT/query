// Package cleanup is the daily removal of data with no further use, so the
// database runs for years with nobody tending it.
// docs/operations/data-retention.md says what is kept, how long and why.
package cleanup

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
)

// The ages: how long a row is kept past the moment it stopped being used. The
// SQL of each rule is in db/queries/cleanup.sql.
const (
	day = 24 * time.Hour

	sessionAge = 7 * day // past its expiry
	codeAge    = 7 * day // past its expiry
	// throttleAge is past the last window or lock of the row. It has to stay
	// longer than the longest window, the 24 hours of failures.
	throttleAge = 7 * day
	resumeAge   = 365 * day // past the decision, the withdrawal or the archiving
	draftAge    = 365 * day // past the end of the hackathon
)

// The bounds of one run. What it does not reach waits for the next day.
const (
	batch = 500
	// resumeBatch is smaller: clearing a PDF also deletes its TOAST chunks, up to
	// about a thousand a row, and a statement that outlasts its rule's time rolls
	// back, so it would never get anywhere.
	resumeBatch = 50
	// batches is the most statements one rule runs.
	batches = 20
	// budget is the wall-clock time of one run.
	budget = 20 * time.Second
)

type rule struct {
	name  string
	age   time.Duration
	batch int32
	// remove takes up to batch rows last used before the time, each call its own
	// transaction, and says how many it took.
	remove func(*dbq.Queries, context.Context, time.Time, int32) (int64, error)
	// due counts what remove would take, however many runs that needs.
	due func(*dbq.Queries, context.Context, time.Time) (int64, error)
}

var rules = []rule{
	{"sessions", sessionAge, batch,
		func(q *dbq.Queries, ctx context.Context, before time.Time, n int32) (int64, error) {
			return q.CleanupSessions(ctx, dbq.CleanupSessionsParams{Before: before, Batch: n})
		}, (*dbq.Queries).CleanupSessionsDue},
	{"codes", codeAge, batch,
		func(q *dbq.Queries, ctx context.Context, before time.Time, n int32) (int64, error) {
			return q.CleanupCodes(ctx, dbq.CleanupCodesParams{Before: before, Batch: n})
		}, (*dbq.Queries).CleanupCodesDue},
	{"throttles", throttleAge, batch,
		func(q *dbq.Queries, ctx context.Context, before time.Time, n int32) (int64, error) {
			return q.CleanupThrottles(ctx, dbq.CleanupThrottlesParams{Before: before, Batch: n})
		}, (*dbq.Queries).CleanupThrottlesDue},
	{"resumes", resumeAge, resumeBatch,
		func(q *dbq.Queries, ctx context.Context, before time.Time, n int32) (int64, error) {
			return q.CleanupResumes(ctx, dbq.CleanupResumesParams{Before: before, Batch: n})
		}, (*dbq.Queries).CleanupResumesDue},
	{"drafts", draftAge, batch,
		func(q *dbq.Queries, ctx context.Context, before time.Time, n int32) (int64, error) {
			return q.CleanupDrafts(ctx, dbq.CleanupDraftsParams{Before: before, Batch: n})
		}, (*dbq.Queries).CleanupDraftsDue},
}

// Run removes what each rule no longer keeps as of now, logs one line and
// returns the rows removed by rule. It never fails: a rule that does is logged
// and the others still run. Safe to repeat and to overlap.
func Run(ctx context.Context, pool *pgxpool.Pool, now time.Time) map[string]int64 {
	q := dbq.New(pool)
	removed := make(map[string]int64, len(rules))
	line := make([]any, 0, 2*len(rules))
	for _, r := range rules {
		// An equal share of the run each, so a rule that hangs cannot use up the
		// time of the rest.
		ruleCtx, cancel := context.WithTimeout(ctx, budget/time.Duration(len(rules)))
		var total int64
		for range batches {
			n, err := r.remove(q, ruleCtx, now.Add(-r.age), r.batch)
			if err != nil {
				slog.ErrorContext(ctx, "cleanup rule failed", "rule", r.name, "err", err)
				break
			}
			total += n
			if n < int64(r.batch) {
				break
			}
		}
		cancel()
		removed[r.name] = total
		line = append(line, r.name, total)
	}
	slog.InfoContext(ctx, "cleanup run", line...)
	return removed
}

// Preview counts what each rule would remove as of now. It changes nothing: the
// transaction is read only.
func Preview(ctx context.Context, pool *pgxpool.Pool, now time.Time) (map[string]int64, error) {
	due := make(map[string]int64, len(rules))
	err := pgx.BeginTxFunc(ctx, pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		for _, r := range rules {
			n, err := r.due(q, ctx, now.Add(-r.age))
			if err != nil {
				return fmt.Errorf("count %s: %w", r.name, err)
			}
			due[r.name] = n
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return due, nil
}
