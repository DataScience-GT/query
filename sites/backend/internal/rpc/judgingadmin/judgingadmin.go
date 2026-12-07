// Package judgingadmin serves query.v1.JudgingAdminService: how organisers set up and
// run room judging. Getting projects in, shaping challenges, rooms and the rubric,
// the switches flipped on judging day and the resets live here; the rules they
// apply live in internal/judging and its grade and intake packages.
package judgingadmin

import (
	"cmp"
	"context"
	"strconv"
	"sync"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/DataScience-GT/query/sites/backend/internal/audit"
	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	"github.com/DataScience-GT/query/sites/backend/internal/fanout"
	"github.com/DataScience-GT/query/sites/backend/internal/jstime"
	"github.com/DataScience-GT/query/sites/backend/internal/judging"
	"github.com/DataScience-GT/query/sites/backend/internal/judging/intake"
	"github.com/DataScience-GT/query/sites/backend/internal/mail"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc"
)

// Service is query.v1.JudgingAdminService.
type Service struct {
	pool    *pgxpool.Pool
	audit   *audit.Recorder
	checker *intake.RepoChecker
	notice  *judging.Notifier
	getenv  func(string) string
	now     func() time.Time
	// background is the notices sent after a response, which a test waits for.
	background sync.WaitGroup
}

// New reads and writes through pool, mails through sender and reads its settings from
// getenv: AUTH_SECRET signs room links, AUTH_URL is where they point, and
// GITHUB_TOKEN lifts the rate limit of the late-push check. The service holds the
// one check this process runs.
func New(pool *pgxpool.Pool, sender mail.Sender, getenv func(string) string) *Service {
	return &Service{
		pool: pool, audit: audit.New(pool), getenv: getenv, now: time.Now,
		checker: intake.NewRepoChecker(pool, getenv("GITHUB_TOKEN")),
		notice: &judging.Notifier{
			DB: pool, Mail: sender, Origin: judging.PortalOrigin(siteURL(getenv)),
			Concurrency: fanout.EmailConcurrency(getenv),
		},
	}
}

func siteURL(getenv func(string) string) string {
	return cmp.Or(getenv("NEXTAUTH_URL"), getenv("AUTH_URL"))
}

// clock is the time a JavaScript Date would hold now: milliseconds.
func (s *Service) clock() time.Time { return jstime.Millis(s.now()) }

// userID is who is calling. Every method needs a signed-in admin.
func userID(ctx context.Context) string { return rpc.CallerFrom(ctx).ID }

// record writes an audit row after a change has committed.
func (s *Service) record(ctx context.Context, action, resourceID string, severity dbq.SecuritySeverity, metadata map[string]any) {
	s.audit.Record(ctx, audit.Entry{UserID: userID(ctx), Action: action, ResourceID: resourceID, Severity: severity, Metadata: metadata})
}

// evictResults drops the public results of an edition: anything that changes what
// they show calls it.
func evictResults(ctx context.Context, hackathonID string) {
	rpc.CacheFrom(ctx).Delete("hackathon:" + hackathonID + ":results")
}

// The refusals an organiser reads, by the tRPC code they carried.
func notFound(message string) error   { return rpc.Refuse(connect.CodeNotFound, message) }
func badRequest(message string) error { return rpc.Refuse(connect.CodeInvalidArgument, message) }
func conflict(message string) error   { return rpc.Refuse(connect.CodeAlreadyExists, message) }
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

// plural is "1 room", "2 rooms".
func plural(n int, one string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + one + "s"
}

// n32 is a count of rows of one edition, which fits int32 by a wide margin.
func n32(n int) int32 { return int32(n) } //nolint:gosec // The rows of one edition fit int32 by a wide margin.
