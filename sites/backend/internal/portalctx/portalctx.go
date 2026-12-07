// Package portalctx is what the portal shell gates on: a user's staff, judge,
// project leader and membership state, read in one query and kept five minutes.
package portalctx

import (
	"context"
	"math"
	"time"

	"github.com/DataScience-GT/query/sites/backend/internal/auth"
	"github.com/DataScience-GT/query/sites/backend/internal/cache"
	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	"github.com/DataScience-GT/query/sites/backend/internal/jstime"
	"github.com/DataScience-GT/query/sites/backend/internal/membership"
)

// Member is a user's membership as the portal reads it.
type Member struct {
	// IsMember is true only while a year or semester is paid for and unexpired. It
	// used to be true for any member row, so a lapsed member read as active, got
	// into /club, and had the only payment button hidden behind the same flag.
	IsMember  bool
	IsActive  bool
	HasLapsed bool
	// ExpiresAt and DaysRemaining are nil when the row has no end date.
	ExpiresAt     *time.Time
	DaysRemaining *int32
	MemberType    *string
	RenewalCount  int32
}

// Context is what the portal knows about a user.
type Context struct {
	// IsAdmin is full staff. It is false for a volunteer, who holds an admin row but
	// may only scan badges.
	IsAdmin bool
	// IsScanner is any active, unexpired admin row, volunteers included.
	IsScanner   bool
	IsBugTester bool
	Role        *string
	Permissions []string
	IsJudge     bool
	JudgeID     *string
	JudgeName   *string
	// IsProjectLeader runs club initiatives for the current edition. Staff cover
	// for leaders, and the access gate agrees.
	IsProjectLeader bool
	Member          Member
}

// ttl is how long a Context is kept.
const ttl = 5 * time.Minute

// Key is the cache key of a user's context.
func Key(userID string) string { return "user:" + userID + ":portal" }

// Get is the user's context, kept in c for five minutes. The layout's bootstrap
// and the page's prefetch both ask, so a cold key ran the lookups twice.
func Get(ctx context.Context, c *cache.Cache, q *dbq.Queries, userID string) (Context, error) {
	return cache.GetOrSet(ctx, c, Key(userID), ttl, func(ctx context.Context) (Context, error) {
		return Fetch(ctx, q, userID, time.Now())
	})
}

// Fetch reads the context as of now.
func Fetch(ctx context.Context, q *dbq.Queries, userID string, now time.Time) (Context, error) {
	row, err := q.PortalContextRows(ctx, userID)
	if err != nil {
		return Context{}, err
	}
	now = jstime.Millis(now)

	// A lapsed fixed-term appointment counts as no admin row, so nav and the API
	// gates agree on who is staff today.
	var role string
	expired := row.AdminExpiresAt != nil && !jstime.Millis(*row.AdminExpiresAt).After(now)
	staff := row.AdminID != nil && !expired
	if staff {
		role = *row.AdminRole
	}
	c := Context{
		// A volunteer holds an admin row but is not staff: reporting them as admin
		// renders nav that every one of those pages rejects.
		IsAdmin:     staff && auth.IsStaff(role),
		IsScanner:   staff,
		IsBugTester: staff && auth.IsBugTester(role),
		Permissions: []string{},
		IsJudge:     row.JudgeID != nil,
		JudgeID:     row.JudgeID,
		JudgeName:   row.JudgeName,
		Member:      member(row, now),
	}
	if staff {
		c.Role = &role
		c.Permissions = row.AdminPermissions
	}
	// Admins cover for leaders, and the gate agrees. IsStaff, not "has a row": a
	// volunteer is not a leader.
	c.IsProjectLeader = row.IsProjectLeader || c.IsAdmin
	return c, nil
}

// member is the membership of a row, or the empty one for a user with none.
func member(row dbq.PortalContextRowsRow, now time.Time) Member {
	if row.MemberID == nil {
		return Member{}
	}
	m := Member{MemberType: row.MemberType, RenewalCount: *row.MemberRenewalCount}
	if end := row.MemberEndDate; end != nil {
		expires := jstime.Millis(*end)
		const dayMillis = 24 * 60 * 60 * 1000
		days := int32(math.Ceil(float64(expires.UnixMilli()-now.UnixMilli()) / dayMillis))
		m.ExpiresAt, m.DaysRemaining = &expires, &days
		m.IsActive = *row.MemberIsActive && expires.After(now)
		// Paid once, ran out. A row switched off while its date is still future is a
		// staff action, not a lapse.
		m.HasLapsed = !m.IsActive && !expires.After(now)
	}
	m.IsMember = m.IsActive
	return m
}

const currentHackathonKey = "hackathon:current-id"

// ResolveHackathonID is inputID, or the current edition when none is named: the
// one running, else the newest by start date. Every membership read and write
// must agree on it, or a payment lands under one edition while the status lookup
// asks about another. "" means there is none.
//
// The current edition is cached for a minute: it changes about twice a year and
// judge.isJudge reads it whenever no edition is named, so at a running event an
// uncached lookup is a burst of identical queries. It is one key for the whole
// instance, so callers that miss together share one load.
func ResolveHackathonID(ctx context.Context, c *cache.Cache, q *dbq.Queries, inputID string) (string, error) {
	if inputID != "" {
		return inputID, nil
	}
	return cache.GetOrSet(ctx, c, currentHackathonKey, time.Minute, func(ctx context.Context) (string, error) {
		return membership.CurrentHackathonID(ctx, q, time.Now())
	})
}

// ClearMembershipCaches evicts everything that reports a user's membership. The
// context matters most: the sidebar and dashboard gate on it, it lives five
// minutes, and a payment that does not evict it leaves the member told to pay
// again. A write whose method names its eviction in the contract is covered
// there. This is for one that has no such method, such as the sign-in claim.
func ClearMembershipCaches(c *cache.Cache, userID string) {
	c.DeletePattern("member:me:" + userID + "*")
	c.DeletePattern("member:status:" + userID + "*")
	c.DeletePattern("member:history:" + userID + "*")
	// The staff directory lists every member.
	c.DeletePattern("members:list:*")
	c.Delete(Key(userID))
}
