package auth

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/sites/backend/internal/cache"
	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	"github.com/DataScience-GT/query/sites/backend/internal/jstext"
)

// User is who a session belongs to.
type User struct {
	ID    string
	Email string
	Name  *string
}

// How long a role lookup is kept, when the Store has a cache. A session is never
// cached, so a sign-out ends the session on the next call.
//
// The admin row is short, because a removed staff member stays valid on every
// other instance until the entry lapses, and 5 s bounds that while a burst of
// scans still costs one lookup. The staff, leader and ban answers are cached
// whichever way they came out: most callers are not staff or leaders, and
// caching only the yes answers made each of their calls a round trip.
const (
	adminRowTTL = 5 * time.Second
	roleTTL     = time.Minute
	banTTL      = time.Minute
)

// Store reads sessions and the rows that decide what a caller may do. A session
// is read from the database on every call. A role is too, unless the Store has a
// cache (see WithCache), and then a change shows after the entry lapses or is
// forgotten (ForgetAdmin, ForgetLeader, ForgetBan).
type Store struct {
	q     *dbq.Queries
	cache *cache.Cache
}

// NewStore reads through db.
func NewStore(db dbq.DBTX) *Store { return &Store{q: dbq.New(db)} }

// WithCache is the Store that keeps the roles it reads in c. A nil Store stays nil.
func (s *Store) WithCache(c *cache.Cache) *Store {
	if s == nil {
		return nil
	}
	return &Store{q: s.q, cache: c}
}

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

// Admin is the user's active admin row, or nil. It may be expired: see Expired,
// which a caller applies to a row that came from the cache too, because a fixed
// term can lapse inside the time a row is held. Only a row is cached, not its
// absence, so a grant shows at once.
func (s *Store) Admin(ctx context.Context, userID string) (*dbq.Admin, error) {
	if admin, ok := cache.Get[dbq.Admin](s.cache, adminKey(userID, "role")); ok {
		return &admin, nil
	}
	admin, err := s.q.ActiveAdmin(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("auth: admin lookup: %w", err)
	}
	s.cache.Set(adminKey(userID, "role"), admin, adminRowTTL)
	return &admin, nil
}

// Staff reports whether the user holds a full staff role that has not expired. A
// bug tester and a volunteer do not: this widens what a caller may see and, for a
// project leader gate, lets them act on other leaders' initiatives.
func (s *Store) Staff(ctx context.Context, userID string) (bool, error) {
	return cache.GetOrSet(ctx, s.cache, adminKey(userID, "is-admin"), roleTTL, func(ctx context.Context) (bool, error) {
		admin, err := s.q.ActiveAdmin(ctx, userID)
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		if err != nil {
			return false, fmt.Errorf("auth: admin lookup: %w", err)
		}
		return IsStaff(admin.Role) && !Expired(&admin, time.Now()), nil
	})
}

// ProjectLeader reports whether the user has an active project leader row.
func (s *Store) ProjectLeader(ctx context.Context, userID string) (bool, error) {
	return cache.GetOrSet(ctx, s.cache, leaderKey(userID), roleTTL, func(ctx context.Context) (bool, error) {
		leader, err := s.q.IsProjectLeader(ctx, userID)
		if err != nil {
			return false, fmt.Errorf("auth: project leader lookup: %w", err)
		}
		return leader, nil
	})
}

// HackathonBanned reports whether email is banned from hackathons. The ban is by
// email, so it holds across providers and new accounts on the same address, and
// the one matching rule is here: bans are stored trimmed and lowercased.
func (s *Store) HackathonBanned(ctx context.Context, email string) (bool, error) {
	email = strings.ToLower(jstext.Trim(email))
	return cache.GetOrSet(ctx, s.cache, banKey(email), banTTL, func(ctx context.Context) (bool, error) {
		banned, err := s.q.IsHackathonBanned(ctx, email)
		if err != nil {
			return false, fmt.Errorf("auth: ban lookup: %w", err)
		}
		return banned, nil
	})
}
