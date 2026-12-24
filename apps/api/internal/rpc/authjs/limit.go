package authjs

import (
	"context"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
)

// How long a refusal keeps the email code off the sign-in page.
const (
	dailyQuotaPause = time.Hour
	// deferralPause is for the refusals that pass quickly.
	deferralPause = 5 * time.Minute
)

// MarkMailLimited records that the mail account refused a send, so the sign-in
// page stops offering an email code for a while: longer when daily says the day's
// quota is spent.
func MarkMailLimited(ctx context.Context, pool *pgxpool.Pool, daily bool) error {
	pause := deferralPause
	if daily {
		pause = dailyQuotaPause
	}
	return dbq.New(pool).AuthMarkMailLimited(ctx, dbq.AuthMarkMailLimitedParams{Key: mailLimitedKey, Seconds: int32(pause.Seconds())})
}

// MarkEmailLimited is MarkMailLimited for the sign-in code, which Next sends.
func (s *Service) MarkEmailLimited(ctx context.Context, req *connect.Request[queryv1.AuthServiceMarkEmailLimitedRequest]) (*connect.Response[queryv1.AuthServiceMarkEmailLimitedResponse], error) {
	if err := MarkMailLimited(ctx, s.pool, req.Msg.Daily); err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.AuthServiceMarkEmailLimitedResponse{}), nil
}

// GetEmailLimit says whether no email code can be sent: the mail account is
// refusing sends, or the day's codes are spent. The share for new addresses does
// not count, since made-up addresses can spend it.
func (s *Service) GetEmailLimit(ctx context.Context, _ *connect.Request[queryv1.AuthServiceGetEmailLimitRequest]) (*connect.Response[queryv1.AuthServiceGetEmailLimitResponse], error) {
	limited, err := dbq.New(s.pool).AuthEmailPaused(ctx, dbq.AuthEmailPausedParams{
		LimitedKey: mailLimitedKey, DailyKey: dailyKey, DailyMax: dailyCodesPerDay,
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.AuthServiceGetEmailLimitResponse{Limited: limited}), nil
}
