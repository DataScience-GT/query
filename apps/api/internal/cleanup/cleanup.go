// Package cleanup is the daily removal of data with no further use.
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

// The ages: how long a row is kept past the moment it stopped being used.
const (
	day = 24 * time.Hour

	sessionAge  = 7 * day   // past its expiry
	codeAge     = 7 * day   // past its expiry
	throttleAge = 7 * day   // past the last window or lock; over the 24 hours of the longest window
	resumeAge   = 365 * day // past the decision, the withdrawal or the archiving
	draftAge    = 365 * day // past the end of the hackathon and the last save
)

// The bounds of one run. What it does not reach waits for the next day.
const (
	batch = 500
	// Clearing a PDF also deletes its TOAST chunks, up to about a thousand a row.
	// A statement that outlasts its rule's time on a cold database rolls back, so
	// a large one would never get anywhere.
	resumeBatch = 10
	batches     = 20 // statements a rule
	budget      = 20 * time.Second
)

type rule struct {
	name  string
	age   time.Duration
	batch int32
	// remove takes up to batch rows in a transaction of its own.
	remove func(*dbq.Queries, context.Context, time.Time, int32) (int64, error)
	// due counts all that remove would take, however many runs that needs.
	due func(*dbq.Queries, context.Context, time.Time) (int64, error)
}

// batched adapts a removal query to rule.remove: they all take the same two
// arguments.
func batched[P ~struct {
	Before time.Time
	Batch  int32
}](query func(*dbq.Queries, context.Context, P) (int64, error)) func(*dbq.Queries, context.Context, time.Time, int32) (int64, error) {
	return func(q *dbq.Queries, ctx context.Context, before time.Time, n int32) (int64, error) {
		return query(q, ctx, P{Before: before, Batch: n})
	}
}

var rules = []rule{
	{"sessions", sessionAge, batch, batched((*dbq.Queries).CleanupSessions), (*dbq.Queries).CleanupSessionsDue},
	{"codes", codeAge, batch, batched((*dbq.Queries).CleanupCodes), (*dbq.Queries).CleanupCodesDue},
	{"throttles", throttleAge, batch, batched((*dbq.Queries).CleanupThrottles), (*dbq.Queries).CleanupThrottlesDue},
	{"resumes", resumeAge, resumeBatch, batched((*dbq.Queries).CleanupResumes), (*dbq.Queries).CleanupResumesDue},
	{"drafts", draftAge, batch, batched((*dbq.Queries).CleanupDrafts), (*dbq.Queries).CleanupDraftsDue},
}

// Run removes what is past its age as of now, logs one line and returns the rows
// removed by rule. It never fails: a rule that does is logged and the others
// still run. Safe to repeat and to overlap.
func Run(ctx context.Context, pool *pgxpool.Pool, now time.Time) map[string]int64 {
	q := dbq.New(pool)
	removed := make(map[string]int64, len(rules))
	for _, r := range rules {
		// An equal share each, so a rule that hangs cannot use up the rest's time.
		ruleCtx, cancel := context.WithTimeout(ctx, budget/time.Duration(len(rules)))
		removed[r.name] = 0
		for range batches {
			n, err := r.remove(q, ruleCtx, now.Add(-r.age), r.batch)
			if err != nil {
				slog.ErrorContext(ctx, "cleanup rule failed", "rule", r.name, "err", err)
				break
			}
			removed[r.name] += n
			if n < int64(r.batch) {
				break
			}
		}
		cancel()
	}
	slog.InfoContext(ctx, "cleanup run", "removed", removed)
	return removed
}

// Preview counts what each rule would remove as of now, in a read-only
// transaction so it cannot change anything.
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
	return due, err
}
