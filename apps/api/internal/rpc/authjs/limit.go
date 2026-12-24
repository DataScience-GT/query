package authjs

import (
	"context"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
)

// MarkMailLimited records that the mail account refused a send, so the sign-in
// page stops offering an email code for an hour.
func MarkMailLimited(ctx context.Context, pool *pgxpool.Pool) error {
	return dbq.New(pool).AuthMarkMailLimited(ctx, mailLimitedKey)
}

// MarkEmailLimited is MarkMailLimited for the sign-in code, which Next sends.
func (s *Service) MarkEmailLimited(ctx context.Context, _ *connect.Request[queryv1.AuthServiceMarkEmailLimitedRequest]) (*connect.Response[queryv1.AuthServiceMarkEmailLimitedResponse], error) {
	if err := MarkMailLimited(ctx, s.pool); err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.AuthServiceMarkEmailLimitedResponse{}), nil
}

// GetEmailLimit says whether the mail account refused a send in the last hour.
func (s *Service) GetEmailLimit(ctx context.Context, _ *connect.Request[queryv1.AuthServiceGetEmailLimitRequest]) (*connect.Response[queryv1.AuthServiceGetEmailLimitResponse], error) {
	limited, err := dbq.New(s.pool).AuthIsLockedOut(ctx, mailLimitedKey)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.AuthServiceGetEmailLimitResponse{Limited: limited}), nil
}
