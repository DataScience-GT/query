// Package authjs serves query.v1.AuthService: every database touch Auth.js makes,
// for the Next server, which runs the OAuth and email flows and sets the cookies.
// It is mounted on /internal only. Go reads the session rows it writes here
// (internal/auth).
package authjs

import (
	"context"
	"errors"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/photos"
)

// Service is query.v1.AuthService.
type Service struct {
	pool   *pgxpool.Pool
	photos photos.Store // nil when there is no photo bucket
	now    func() time.Time
}

// New reads and writes through pool.
func New(pool *pgxpool.Pool, store photos.Store) *Service {
	return &Service{pool: pool, photos: store, now: time.Now}
}

func userMsg(u dbq.User) *queryv1.AuthUser {
	out := &queryv1.AuthUser{Id: u.ID, Name: u.Name, Email: u.Email, Image: u.Image}
	if u.EmailVerified != nil {
		out.EmailVerified = timestamppb.New(*u.EmailVerified)
	}
	return out
}

func sessionMsg(s dbq.Session) *queryv1.AuthSession {
	return &queryv1.AuthSession{SessionToken: s.SessionToken, UserId: s.UserId, Expires: timestamppb.New(s.Expires)}
}

func tsPtr(t *timestamppb.Timestamp) *time.Time {
	if t == nil {
		return nil
	}
	v := t.AsTime()
	return &v
}

// userOf is a user, or nil when there is none.
func userOf(u dbq.User, err error) (*queryv1.AuthUser, error) {
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return userMsg(u), nil
}

// GetUser is the user with this id.
func (s *Service) GetUser(ctx context.Context, req *connect.Request[queryv1.AuthServiceGetUserRequest]) (*connect.Response[queryv1.AuthServiceGetUserResponse], error) {
	user, err := userOf(dbq.New(s.pool).AuthUserByID(ctx, req.Msg.Id))
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.AuthServiceGetUserResponse{User: user}), nil
}

// GetUserByEmail is the user with this address, whatever its case.
func (s *Service) GetUserByEmail(ctx context.Context, req *connect.Request[queryv1.AuthServiceGetUserByEmailRequest]) (*connect.Response[queryv1.AuthServiceGetUserByEmailResponse], error) {
	user, err := userOf(dbq.New(s.pool).AuthUserByEmail(ctx, req.Msg.Email))
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.AuthServiceGetUserByEmailResponse{User: user}), nil
}

// GetUserByAccount is the user an OAuth account is linked to.
func (s *Service) GetUserByAccount(ctx context.Context, req *connect.Request[queryv1.AuthServiceGetUserByAccountRequest]) (*connect.Response[queryv1.AuthServiceGetUserByAccountResponse], error) {
	user, err := userOf(dbq.New(s.pool).AuthUserByAccount(ctx, dbq.AuthUserByAccountParams{
		Provider: req.Msg.Provider, ProviderAccountId: req.Msg.ProviderAccountId,
	}))
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.AuthServiceGetUserByAccountResponse{User: user}), nil
}

// CreateUser adds a user under an id of the database's own making.
func (s *Service) CreateUser(ctx context.Context, req *connect.Request[queryv1.AuthServiceCreateUserRequest]) (*connect.Response[queryv1.AuthServiceCreateUserResponse], error) {
	m := req.Msg
	user, err := userOf(dbq.New(s.pool).AuthCreateUser(ctx, dbq.AuthCreateUserParams{
		Name: m.Name, Email: m.Email, EmailVerified: tsPtr(m.EmailVerified), Image: m.Image,
	}))
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.AuthServiceCreateUserResponse{User: user}), nil
}

// UpdateUser changes the fields that are sent.
func (s *Service) UpdateUser(ctx context.Context, req *connect.Request[queryv1.AuthServiceUpdateUserRequest]) (*connect.Response[queryv1.AuthServiceUpdateUserResponse], error) {
	m := req.Msg
	q := dbq.New(s.pool)
	// A new image may replace an uploaded photo, whose object then goes too.
	var before *string
	if m.Image != nil && s.photos != nil {
		u, err := q.AuthUserByID(ctx, m.Id)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
		before = u.Image
	}
	user, err := userOf(q.AuthUpdateUser(ctx, dbq.AuthUpdateUserParams{
		ID: m.Id, Name: m.Name, Email: m.Email, EmailVerified: tsPtr(m.EmailVerified), Image: m.Image,
	}))
	if err != nil {
		return nil, err
	}
	if m.Image != nil {
		photos.Release(ctx, s.photos, m.Id, before, *m.Image)
	}
	return connect.NewResponse(&queryv1.AuthServiceUpdateUserResponse{User: user}), nil
}

// LinkAccount stores an OAuth account for a user.
func (s *Service) LinkAccount(ctx context.Context, req *connect.Request[queryv1.AuthServiceLinkAccountRequest]) (*connect.Response[queryv1.AuthServiceLinkAccountResponse], error) {
	m := req.Msg
	err := dbq.New(s.pool).AuthLinkAccount(ctx, dbq.AuthLinkAccountParams{
		UserID: m.UserId, Type: m.Type, Provider: m.Provider, ProviderAccountID: m.ProviderAccountId,
		RefreshToken: m.RefreshToken, AccessToken: m.AccessToken, ExpiresAt: m.ExpiresAt, TokenType: m.TokenType,
		Scope: m.Scope, IDToken: m.IdToken, SessionState: m.SessionState,
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.AuthServiceLinkAccountResponse{}), nil
}

// UnlinkAccount removes an OAuth account.
func (s *Service) UnlinkAccount(ctx context.Context, req *connect.Request[queryv1.AuthServiceUnlinkAccountRequest]) (*connect.Response[queryv1.AuthServiceUnlinkAccountResponse], error) {
	err := dbq.New(s.pool).AuthUnlinkAccount(ctx, dbq.AuthUnlinkAccountParams{
		Provider: req.Msg.Provider, ProviderAccountId: req.Msg.ProviderAccountId,
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.AuthServiceUnlinkAccountResponse{}), nil
}

// CreateSession stores a session row. Go reads it from the cookie's value.
func (s *Service) CreateSession(ctx context.Context, req *connect.Request[queryv1.AuthServiceCreateSessionRequest]) (*connect.Response[queryv1.AuthServiceCreateSessionResponse], error) {
	m := req.Msg.Session
	err := dbq.New(s.pool).AuthCreateSession(ctx, dbq.AuthCreateSessionParams{
		SessionToken: m.SessionToken, UserId: m.UserId, Expires: m.Expires.AsTime(),
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.AuthServiceCreateSessionResponse{}), nil
}

// GetSessionAndUser is a session and its user, expired or not: Auth.js judges it.
func (s *Service) GetSessionAndUser(ctx context.Context, req *connect.Request[queryv1.AuthServiceGetSessionAndUserRequest]) (*connect.Response[queryv1.AuthServiceGetSessionAndUserResponse], error) {
	q := dbq.New(s.pool)
	session, err := q.AuthSessionByToken(ctx, req.Msg.SessionToken)
	if errors.Is(err, pgx.ErrNoRows) {
		return connect.NewResponse(&queryv1.AuthServiceGetSessionAndUserResponse{}), nil
	}
	if err != nil {
		return nil, err
	}
	user, err := q.AuthUserByID(ctx, session.UserId)
	if errors.Is(err, pgx.ErrNoRows) {
		return connect.NewResponse(&queryv1.AuthServiceGetSessionAndUserResponse{}), nil
	}
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.AuthServiceGetSessionAndUserResponse{Session: sessionMsg(session), User: userMsg(user)}), nil
}

// UpdateSession moves a session's expiry.
func (s *Service) UpdateSession(ctx context.Context, req *connect.Request[queryv1.AuthServiceUpdateSessionRequest]) (*connect.Response[queryv1.AuthServiceUpdateSessionResponse], error) {
	session, err := dbq.New(s.pool).AuthUpdateSession(ctx, dbq.AuthUpdateSessionParams{
		SessionToken: req.Msg.SessionToken, Expires: tsPtr(req.Msg.Expires),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return connect.NewResponse(&queryv1.AuthServiceUpdateSessionResponse{}), nil
	}
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.AuthServiceUpdateSessionResponse{Session: sessionMsg(session)}), nil
}

// DeleteSession is a sign-out: the session ends on the next call.
func (s *Service) DeleteSession(ctx context.Context, req *connect.Request[queryv1.AuthServiceDeleteSessionRequest]) (*connect.Response[queryv1.AuthServiceDeleteSessionResponse], error) {
	if err := dbq.New(s.pool).AuthDeleteSession(ctx, req.Msg.SessionToken); err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.AuthServiceDeleteSessionResponse{}), nil
}

// CreateVerificationToken stores the token of a sign-in link.
func (s *Service) CreateVerificationToken(ctx context.Context, req *connect.Request[queryv1.AuthServiceCreateVerificationTokenRequest]) (*connect.Response[queryv1.AuthServiceCreateVerificationTokenResponse], error) {
	t := req.Msg.Token
	err := dbq.New(s.pool).AuthCreateToken(ctx, dbq.AuthCreateTokenParams{Identifier: t.Identifier, Token: t.Token, Expires: t.Expires.AsTime()})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.AuthServiceCreateVerificationTokenResponse{}), nil
}

// UseVerificationToken deletes and returns a token in one statement, so two
// requests with the same link cannot both get it.
func (s *Service) UseVerificationToken(ctx context.Context, req *connect.Request[queryv1.AuthServiceUseVerificationTokenRequest]) (*connect.Response[queryv1.AuthServiceUseVerificationTokenResponse], error) {
	row, err := dbq.New(s.pool).AuthUseToken(ctx, dbq.AuthUseTokenParams{Identifier: req.Msg.Identifier, Token: req.Msg.Token})
	if errors.Is(err, pgx.ErrNoRows) {
		return connect.NewResponse(&queryv1.AuthServiceUseVerificationTokenResponse{}), nil
	}
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.AuthServiceUseVerificationTokenResponse{
		Token: &queryv1.AuthVerificationToken{Identifier: row.Identifier, Token: row.Token, Expires: timestamppb.New(row.Expires)},
	}), nil
}
