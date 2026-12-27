// Package hackathonadmin serves query.v1.HackathonAdminService: how staff run an
// edition's applicants. Statuses move through here, seats are counted from the
// participant rows, and every move owes the linked Discord account a sync.
package hackathonadmin

import (
	"cmp"
	"context"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/DataScience-GT/query/apps/api/internal/audit"
	domain "github.com/DataScience-GT/query/apps/api/internal/discord"
	"github.com/DataScience-GT/query/apps/api/internal/fanout"
	"github.com/DataScience-GT/query/apps/api/internal/mail"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
)

// Service is query.v1.HackathonAdminService.
type Service struct {
	pool    *pgxpool.Pool
	discord *domain.Discord
	mail    mail.Sender
	audit   *audit.Recorder
	// host is the site origin the mail links to; empty is the production site.
	host string
	// mailWidth is how many acceptance mails go out at once: the SMTP pool.
	mailWidth int
}

// New reads and writes through pool, syncs Discord through d and mails through
// sender.
func New(pool *pgxpool.Pool, d *domain.Discord, sender mail.Sender, getenv func(string) string) *Service {
	return &Service{
		pool: pool, discord: d, mail: sender, audit: audit.New(pool),
		host:      cmp.Or(getenv("NEXTAUTH_URL"), getenv("AUTH_URL")),
		mailWidth: fanout.EmailConcurrency(getenv),
	}
}

// warn records an admin action that cannot be undone, such as a ban or thousands
// of emails, after the change has committed.
func (s *Service) warn(ctx context.Context, action, resourceID string, metadata map[string]any) {
	s.audit.Record(ctx, audit.Entry{
		UserID: rpc.CallerFrom(ctx).ID, Action: action, ResourceID: resourceID,
		Severity: "warn", Metadata: metadata,
	})
}

func timestamp(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}
	return timestamppb.New(*t)
}
