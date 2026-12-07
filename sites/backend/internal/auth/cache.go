package auth

import (
	"context"
	"strings"
	"time"

	"github.com/DataScience-GT/query/sites/backend/internal/cache"
	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	"github.com/DataScience-GT/query/sites/backend/internal/jstext"
)

// The cache keys of what is read about a user. A handler that changes it forgets
// it, so a change shows on the next call instead of after the entry lapses.
func adminKey(userID, what string) string { return "admin:" + userID + ":" + what }
func leaderKey(userID string) string      { return "project-leader:" + userID + ":role" }
func banKey(email string) string          { return "hackathon-ban:" + email }

// ProfileKey is the cache key of a user's profile, which member.update evicts
// with the pattern "user:*:profile".
func ProfileKey(userID string) string { return "user:" + userID + ":profile" }

// profileTTL is how long Me is kept: the layout and the page both ask for it, and
// a cold key ran the query twice.
const profileTTL = 120 * time.Second

// ForgetAdmin drops what is cached of the user's admin row. Call it when an admin
// is granted, changed or removed.
func ForgetAdmin(c *cache.Cache, userID string) { c.DeletePattern(adminKey(userID, "*")) }

// ForgetLeader drops what is cached of whether the user leads a project. Call it
// when a leader is appointed or removed.
func ForgetLeader(c *cache.Cache, userID string) { c.DeletePattern(leaderKey(userID)) }

// ForgetBan drops what is cached of whether the email is banned. Call it when a
// ban is added or lifted.
func ForgetBan(c *cache.Cache, email string) {
	c.Delete(banKey(strings.ToLower(jstext.Trim(email))))
}

// Me is the user's profile row, kept in c for two minutes. A user who is gone is
// an error, which is not kept.
func Me(ctx context.Context, c *cache.Cache, q *dbq.Queries, userID string) (dbq.UserMeRow, error) {
	return cache.GetOrSet(ctx, c, ProfileKey(userID), profileTTL, func(ctx context.Context) (dbq.UserMeRow, error) {
		return q.UserMe(ctx, userID)
	})
}
