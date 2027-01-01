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
	"github.com/DataScience-GT/query/apps/api/internal/resumefiles"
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
	// Deleting the objects of a batch runs past its rule's time, by this at most.
	deleteTime = 5 * time.Second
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

// rules are the removals. pool and bucket are only used to remove, and bucket
// is nil when none is configured.
func rules(pool *pgxpool.Pool, bucket resumefiles.Deleter) []rule {
	return []rule{
		{"sessions", sessionAge, batch, batched((*dbq.Queries).CleanupSessions), (*dbq.Queries).CleanupSessionsDue},
		{"codes", codeAge, batch, batched((*dbq.Queries).CleanupCodes), (*dbq.Queries).CleanupCodesDue},
		{"throttles", throttleAge, batch, batched((*dbq.Queries).CleanupThrottles), (*dbq.Queries).CleanupThrottlesDue},
		{"resumes", resumeAge, resumeBatch, resumes(pool, bucket), (*dbq.Queries).CleanupResumesDue},
		{"drafts", draftAge, batch, batched((*dbq.Queries).CleanupDrafts), (*dbq.Queries).CleanupDraftsDue},
	}
}

// resumes clears a batch of resumes, then deletes their objects. The rows go
// first, so a failure leaves an object nothing points at, never a row pointing
// at nothing. The log line is then the only record of the key.
func resumes(pool *pgxpool.Pool, bucket resumefiles.Deleter) func(*dbq.Queries, context.Context, time.Time, int32) (int64, error) {
	return func(_ *dbq.Queries, ctx context.Context, before time.Time, n int32) (int64, error) {
		// A transaction of our own, so the keys are in hand before the commit.
		var keys []*string
		err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) (err error) {
			keys, err = dbq.New(tx).CleanupResumes(ctx, dbq.CleanupResumesParams{Bucket: bucket != nil, Before: before, Batch: n})
			return err
		})
		if err != nil {
			// The commit may have happened all the same.
			for _, key := range keys {
				if key != nil {
					slog.ErrorContext(ctx, "cleanup: resume object may be left behind", "key", *key)
				}
			}
			return 0, err
		}
		// Not the rule's deadline: these rows are already cleared.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), deleteTime)
		defer cancel()
		failed := 0
		for _, key := range keys {
			if key == nil {
				continue
			}
			if err := resumefiles.DeleteProjectKey(ctx, bucket, *key); err != nil {
				failed++
				slog.ErrorContext(ctx, "cleanup: resume object not deleted", "key", *key, "err", err)
			}
		}
		// Failing stops the rule, so a bucket that is down does not orphan more.
		if failed > 0 {
			err = fmt.Errorf("%d resume objects not deleted", failed)
		}
		return int64(len(keys)), err
	}
}

// Run removes what is past its age as of now, logs one line and returns the rows
// removed by rule. It never fails: a rule that does is logged and the others
// still run. Safe to repeat and to overlap.
func Run(ctx context.Context, pool *pgxpool.Pool, bucket resumefiles.Deleter, now time.Time) map[string]int64 {
	q, all := dbq.New(pool), rules(pool, bucket)
	removed := make(map[string]int64, len(all))
	for _, r := range all {
		// An equal share each, so a rule that hangs cannot use up the rest's time.
		ruleCtx, cancel := context.WithTimeout(ctx, budget/time.Duration(len(all)))
		removed[r.name] = 0
		for range batches {
			n, err := r.remove(q, ruleCtx, now.Add(-r.age), r.batch)
			// A rule can remove rows and still fail.
			removed[r.name] += n
			if err != nil {
				slog.ErrorContext(ctx, "cleanup rule failed", "rule", r.name, "err", err)
				break
			}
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
	all := rules(nil, nil)
	due := make(map[string]int64, len(all))
	err := pgx.BeginTxFunc(ctx, pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		for _, r := range all {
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
