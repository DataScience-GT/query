// Package judginghacker serves query.v1.JudgingHackerService: a hacker's side of
// judging (claiming a place on a project's team, the itinerary, the feedback judges
// shared) and the organiser's view of claims and the emails that send them. The
// rules live in internal/judging; the handlers here check who is calling, call them
// and shape the answer. It ports packages/api/src/routers/judging/hacker.ts.
package judginghacker

import (
	"cmp"
	"context"
	"regexp"
	"strconv"
	"time"
	"unicode/utf16"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/DataScience-GT/query/sites/backend/internal/audit"
	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	"github.com/DataScience-GT/query/sites/backend/internal/fanout"
	"github.com/DataScience-GT/query/sites/backend/internal/jstext"
	"github.com/DataScience-GT/query/sites/backend/internal/jstime"
	"github.com/DataScience-GT/query/sites/backend/internal/judging"
	"github.com/DataScience-GT/query/sites/backend/internal/mail"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc"
)

// Service is query.v1.JudgingHackerService.
type Service struct {
	pool  *pgxpool.Pool
	audit *audit.Recorder
	mail  mail.Sender
	// origin is the portal origin the claim links in the mail point at.
	origin string
	// concurrency is how many claim emails go out at once.
	concurrency int
}

// New reads and writes through pool and mails through sender. getenv gives AUTH_URL
// (or NEXTAUTH_URL), which the claim links point at, and EMAIL_MAX_CONNECTIONS.
func New(pool *pgxpool.Pool, sender mail.Sender, getenv func(string) string) *Service {
	return &Service{
		pool: pool, audit: audit.New(pool), mail: sender,
		origin:      judging.PortalOrigin(cmp.Or(getenv("NEXTAUTH_URL"), getenv("AUTH_URL"))),
		concurrency: fanout.EmailConcurrency(getenv),
	}
}

// What a hacker is told when a claim link cannot be used, and an organiser when a
// link cannot be made, word for word.
const (
	linkUnusable = "This claim link has been used or has expired. Ask an organizer at the help desk for a new one."
	linksClosed  = "The event has ended, so claim links no longer work. Move the event's end date first if judging is still running."
)

// now is the time a JavaScript Date would hold now: milliseconds.
func now() time.Time { return jstime.Millis(time.Now()) }

func ts(t time.Time) *timestamppb.Timestamp { return timestamppb.New(jstime.Millis(t)) }

func tsp(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}
	return ts(*t)
}

// n32 is a count of rows of one edition, which fits int32 by a wide margin.
func n32(n int) int32 { return int32(n) } //nolint:gosec // The rows of one edition fit int32 by a wide margin.

// userID is who is calling. Every method needs a signed-in user.
func userID(ctx context.Context) string { return rpc.CallerFrom(ctx).ID }

func notFound(message string) error { return rpc.Refuse(connect.CodeNotFound, message) }
func badRequest(message string) error {
	return rpc.Refuse(connect.CodeInvalidArgument, message)
}
func forbidden(message string) error { return rpc.Refuse(connect.CodePermissionDenied, message) }
func preconditionFailed(message string) error {
	return rpc.Refuse(connect.CodeFailedPrecondition, message)
}

// record writes an audit row after a change has committed.
func (s *Service) record(ctx context.Context, action, resourceID string, severity dbq.SecuritySeverity, metadata map[string]any) {
	s.audit.Record(context.WithoutCancel(ctx), audit.Entry{UserID: userID(ctx), Action: action, ResourceID: resourceID, Severity: severity, Metadata: metadata})
}

// claimURL is where a claim link lands.
func (s *Service) claimURL(hackathonID, token string) string {
	return s.origin + judging.ClaimLinkPath(hackathonID, token)
}

// utf16Len is the length JavaScript gives a string, which zod's length rules count.
func utf16Len(s string) int { return len(utf16.Encode([]rune(s))) }

// trimmed is z.string().trim().min(least).max(most): the value trimmed, or the
// invalid-argument error of field.
func trimmed(field, raw string, least, most int) (string, error) {
	value := jstext.Trim(raw)
	switch n := utf16Len(value); {
	case n < least:
		return "", rpc.Invalid(rpc.Violation{Field: field, Message: "value length must be at least " + strconv.Itoa(least) + " characters"})
	case n > most:
		return "", rpc.Invalid(rpc.Violation{Field: field, Message: "value length must be at most " + strconv.Itoa(most) + " characters"})
	}
	return value, nil
}

// emailPattern is zod's email pattern, which is stricter than the HTML one.
var emailPattern = regexp.MustCompile(`^(?:[A-Za-z0-9_'+\-]+\.)*[A-Za-z0-9_'+\-]*[A-Za-z0-9_+-]@(?:[A-Za-z0-9][A-Za-z0-9\-]*\.)+[A-Za-z]{2,}$`)
