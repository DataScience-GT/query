// Package signin serves query.v1.SignInService, which the Next server calls
// after Auth.js signs someone in. It is mounted on /internal only.
package signin

import (
	"context"
	"errors"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/membership"
	"github.com/DataScience-GT/query/sites/backend/internal/portalctx"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc"
)

// Service is query.v1.SignInService.
type Service struct{ pool *pgxpool.Pool }

// New reads and writes through pool.
func New(pool *pgxpool.Pool) *Service { return &Service{pool: pool} }

// ClaimPayments links the user's own paid payment, found by the email stored on
// their account, and grants the membership it paid for. Nothing in the request
// names an email, so a forged call grants nothing the user's own sign-in would
// not.
func (s *Service) ClaimPayments(ctx context.Context, req *connect.Request[queryv1.SignInServiceClaimPaymentsRequest]) (*connect.Response[queryv1.SignInServiceClaimPaymentsResponse], error) {
	userID := req.Msg.UserId
	user, err := dbq.New(s.pool).UserEmailName(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, rpc.Refuse(connect.CodeNotFound, "User not found")
	}
	if err != nil {
		return nil, err
	}
	out, err := membership.LinkPaidPaymentByVerifiedEmail(ctx, s.pool, userID, user.Email, user.Name, time.Now())
	if err != nil {
		return nil, err
	}
	// The sidebar gates on the portal context, which lives five minutes: without
	// this a member who just paid is told to pay again. An internal method has no
	// evicts of its own.
	if out.Linked {
		portalctx.ClearMembershipCaches(rpc.CacheFrom(ctx), userID)
	}
	return connect.NewResponse(&queryv1.SignInServiceClaimPaymentsResponse{Linked: out.Linked, Reason: out.Reason}), nil
}
