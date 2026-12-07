package auth

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	"github.com/DataScience-GT/query/sites/backend/internal/jstext"
)

// User is who a session belongs to.
type User struct {
	ID    string
	Email string
	Name  *string
}

// Store reads sessions and the rows that decide what a caller may do. Every call
// reads the database, so a demotion, or a session row deleted by a sign-out,
// takes effect on the next call.
type Store struct{ q *dbq.Queries }

// NewStore reads through db.
func NewStore(db dbq.DBTX) *Store { return &Store{q: dbq.New(db)} }

// Session is the user a session token names. A missing, unknown or expired token
// is nil, not an error, and so is one that is not UTF-8: Postgres refuses such
// text, and a real token never is. The token is a credential, so it goes to the
// query and nowhere else.
func (s *Store) Session(ctx context.Context, token string) (*User, error) {
	if token == "" || !utf8.ValidString(token) {
		return nil, nil
	}
	row, err := s.q.SessionUser(ctx, token)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("auth: session lookup: %w", err)
	}
	return &User{ID: row.ID, Email: row.Email, Name: row.Name}, nil
}

// Admin is the user's active admin row, or nil. It may be expired: see Expired.
func (s *Store) Admin(ctx context.Context, userID string) (*dbq.Admin, error) {
	admin, err := s.q.ActiveAdmin(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("auth: admin lookup: %w", err)
	}
	return &admin, nil
}

// ProjectLeader reports whether the user has an active project leader row.
func (s *Store) ProjectLeader(ctx context.Context, userID string) (bool, error) {
	leader, err := s.q.IsProjectLeader(ctx, userID)
	if err != nil {
		return false, fmt.Errorf("auth: project leader lookup: %w", err)
	}
	return leader, nil
}

// HackathonBanned reports whether email is banned from hackathons. The ban is by
// email, so it holds across providers and new accounts on the same address, and
// the one matching rule is here: bans are stored trimmed and lowercased.
func (s *Store) HackathonBanned(ctx context.Context, email string) (bool, error) {
	banned, err := s.q.IsHackathonBanned(ctx, strings.ToLower(jstext.Trim(email)))
	if err != nil {
		return false, fmt.Errorf("auth: ban lookup: %w", err)
	}
	return banned, nil
}
