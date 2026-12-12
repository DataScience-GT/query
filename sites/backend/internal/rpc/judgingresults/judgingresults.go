// Package judgingresults serves query.v1.JudgingResultsService: how organisers compute
// and publish the placings of room judging, and read what each judge submitted. The
// ranking itself (calibration, scores, ties) lives in internal/judging/grade; here the
// edition is read, the placings written and the answers put into words.
package judgingresults

import (
	"cmp"
	"context"
	"sync"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/text/collate"
	"golang.org/x/text/language"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/DataScience-GT/query/sites/backend/internal/audit"
	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	"github.com/DataScience-GT/query/sites/backend/internal/fanout"
	"github.com/DataScience-GT/query/sites/backend/internal/jstime"
	"github.com/DataScience-GT/query/sites/backend/internal/judging"
	"github.com/DataScience-GT/query/sites/backend/internal/judging/grade"
	"github.com/DataScience-GT/query/sites/backend/internal/mail"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc"
)

// Service is query.v1.JudgingResultsService.
type Service struct {
	pool   *pgxpool.Pool
	audit  *audit.Recorder
	notice *judging.Notifier
	now    func() time.Time
	// background is the notices sent after a response, which a test waits for.
	background sync.WaitGroup
}

// New reads and writes through pool and mails through sender. getenv gives the portal
// address the notice links to.
func New(pool *pgxpool.Pool, sender mail.Sender, getenv func(string) string) *Service {
	return &Service{
		pool: pool, audit: audit.New(pool), now: time.Now,
		notice: &judging.Notifier{
			DB: pool, Mail: sender, Origin: judging.PortalOrigin(cmp.Or(getenv("NEXTAUTH_URL"), getenv("AUTH_URL"))),
			Concurrency: fanout.EmailConcurrency(getenv),
		},
	}
}

// clock is the time a JavaScript Date would hold now: milliseconds.
func (s *Service) clock() time.Time { return jstime.Millis(s.now()) }

// record writes an audit row after a change has committed.
func (s *Service) record(ctx context.Context, action, hackathonID string, severity dbq.SecuritySeverity, metadata map[string]any) {
	s.audit.Record(context.WithoutCancel(ctx), audit.Entry{UserID: rpc.CallerFrom(ctx).ID, Action: action, ResourceID: hackathonID, Severity: severity, Metadata: metadata})
}

func notFound(message string) error { return rpc.Refuse(connect.CodeNotFound, message) }
func preconditionFailed(message string) error {
	return rpc.Refuse(connect.CodeFailedPrecondition, message)
}

func ts(t time.Time) *timestamppb.Timestamp { return timestamppb.New(jstime.Millis(t)) }

func tsp(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}
	return ts(*t)
}

// n32 is a count of rows of one edition, which fits int32 by a wide margin.
func n32(n int) int32 { return int32(n) } //nolint:gosec // The rows of one edition fit int32 by a wide margin.

// root is a.localeCompare(b): ICU's root collation at tertiary strength, the order
// judges' names and scope labels were sorted by. A Collator keeps scratch buffers, so
// calls share it under a lock.
var (
	collatorMu sync.Mutex
	root       = collate.New(language.Und)
)

func localeCompare(a, b string) int {
	collatorMu.Lock()
	defer collatorMu.Unlock()
	return root.CompareString(a, b)
}

// ratingItemCount is how many rating items the rubric has: an evaluation counts once
// it rates them all.
func ratingItemCount(ctx context.Context, q *dbq.Queries, hackathonID string) (int, error) {
	n, err := q.JudgingRatingItemCount(ctx, hackathonID)
	return int(n), err
}

// evaluationsForScoring is every evaluation in the edition with its ratings, and
// whether it rated every rating item: what compute ranks and the judge calibration
// summary reads. Scoring and calibration count the ones that did, whether or not a
// written response was left empty, which is how a draft submitted at the hard end
// reads.
func evaluationsForScoring(ctx context.Context, q *dbq.Queries, hackathonID string) ([]grade.Evaluation, error) {
	rows, err := q.JudgingResultsEvaluations(ctx, hackathonID)
	if err != nil {
		return nil, err
	}
	items, err := ratingItemCount(ctx, q, hackathonID)
	if err != nil {
		return nil, err
	}
	evaluations := make([]grade.Evaluation, len(rows))
	for i, r := range rows {
		ratings := make([]float64, len(r.Ratings))
		for j, value := range r.Ratings {
			ratings[j] = float64(value)
		}
		evaluations[i] = grade.Evaluation{
			ID: r.ID, JudgeID: r.JudgeID, ChallengeID: r.ChallengeID, EntryID: r.EntryID, SubmittedAt: r.SubmittedAt,
			RatingsComplete: grade.HasEveryRating(len(ratings), items), Ratings: ratings,
		}
	}
	return evaluations, nil
}
