// Package judginghacker serves query.v1.JudgingHackerService: a hacker's side of
// judging (claiming a place on a project's team, the itinerary, the feedback judges
// shared) and the organiser's view of claims and the emails that send them. The
// rules live in internal/judging; the handlers here check who is calling, call them
// and shape the answer. It ports packages/api/src/routers/judging/hacker.ts.
package judginghacker

import (
	"cmp"
	"context"
	"strconv"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/apps/api/internal/audit"
	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	"github.com/DataScience-GT/query/apps/api/internal/fanout"
	"github.com/DataScience-GT/query/apps/api/internal/jstext"
	"github.com/DataScience-GT/query/apps/api/internal/judging"
	"github.com/DataScience-GT/query/apps/api/internal/mail"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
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

// userID is who is calling. Every method needs a signed-in user.
func userID(ctx context.Context) string { return rpc.CallerFrom(ctx).ID }

// record writes an audit row after a change has committed.
func (s *Service) record(ctx context.Context, action, resourceID string, severity dbq.SecuritySeverity, metadata map[string]any) {
	s.audit.Record(context.WithoutCancel(ctx), audit.Entry{UserID: userID(ctx), Action: action, ResourceID: resourceID, Severity: severity, Metadata: metadata})
}

// claimURL is where a claim link lands.
func (s *Service) claimURL(hackathonID, token string) string {
	return s.origin + judging.ClaimLinkPath(hackathonID, token)
}

// trimmed is z.string().trim().min(least).max(most): the value trimmed, or the
// invalid-argument error of field.
func trimmed(field, raw string, least, most int) (string, error) {
	value := jstext.Trim(raw)
	switch n := jstext.UTF16Len(value); {
	case n < least:
		return "", rpc.Invalid(rpc.Violation{Field: field, Message: "value length must be at least " + strconv.Itoa(least) + " characters"})
	case n > most:
		return "", rpc.Invalid(rpc.Violation{Field: field, Message: "value length must be at most " + strconv.Itoa(most) + " characters"})
	}
	return value, nil
}
