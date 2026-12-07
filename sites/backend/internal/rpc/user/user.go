// Package user serves query.v1.UserService.
package user

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/sites/backend/internal/auth"
	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc"
)

// Service is query.v1.UserService.
type Service struct{ q *dbq.Queries }

// New reads through db.
func New(db dbq.DBTX) *Service { return &Service{q: dbq.New(db)} }

// Me is the signed-in user with their profile, kept for two minutes. A column
// that is NULL, or a user with no profile row, is an absent field.
func (s *Service) Me(ctx context.Context, _ *connect.Request[queryv1.UserServiceMeRequest]) (*connect.Response[queryv1.UserServiceMeResponse], error) {
	row, err := auth.Me(ctx, rpc.CacheFrom(ctx), s.q, rpc.CallerFrom(ctx).ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, rpc.Refuse(connect.CodeNotFound, "User not found")
	}
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.UserServiceMeResponse{
		Id:       row.ID,
		Email:    row.Email,
		Name:     row.Name,
		Image:    row.Image,
		Bio:      row.Bio,
		Website:  row.Website,
		Location: row.Location,
		GtEmail:  row.GtEmail,
	}), nil
}
