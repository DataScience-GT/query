// ports: packages/api/src/services/portal-context.test.ts, packages/api/src/routers/user/portal-context.test.ts (getPortalContext)
package portalctx

import (
	"context"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/sites/backend/internal/cache"
	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	"github.com/DataScience-GT/query/sites/backend/internal/testdb"
)

const day = 24 * time.Hour

var now = time.Date(2026, time.September, 10, 15, 0, 0, 0, time.UTC)

// A member row as the portal query returns it.
func memberRow(active bool, end *time.Time) dbq.PortalContextRowsRow {
	id, memberType, renewals := "m1", "continuous", int32(1)
	return dbq.PortalContextRowsRow{MemberID: &id, MemberIsActive: &active, MemberEndDate: end, MemberType: &memberType, MemberRenewalCount: &renewals}
}

func TestMemberIsEmptyWhenThereIsNoRow(t *testing.T) {
	t.Parallel()
	if got := member(dbq.PortalContextRowsRow{}, now); got != (Member{}) {
		t.Errorf("got %+v", got)
	}
}

// A row that outlived the year it paid for is not a membership: reporting it as
// one is what greeted a lapsed member as active and hid the only renew button
// behind the same flag.
func TestMemberMarksAnExpiredMembershipLapsedNotCurrent(t *testing.T) {
	t.Parallel()
	past := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	got := member(memberRow(true, &past), now)
	if got.IsMember || got.IsActive || !got.HasLapsed || got.DaysRemaining == nil || *got.DaysRemaining >= 0 {
		t.Errorf("got %+v", got)
	}
}

// Switched off by staff, term still running: renewing is not the fix.
func TestMemberDoesNotCallARevokedButUnexpiredMembershipLapsed(t *testing.T) {
	t.Parallel()
	future := now.Add(30 * day)
	got := member(memberRow(false, &future), now)
	if got.IsActive || got.IsMember || got.HasLapsed {
		t.Errorf("got %+v", got)
	}
}

func TestMemberMarksAnActiveMembershipWithDaysRemaining(t *testing.T) {
	t.Parallel()
	future := now.Add(10 * day)
	got := member(memberRow(true, &future), now)
	if !got.IsActive || !got.IsMember || got.HasLapsed || got.DaysRemaining == nil || *got.DaysRemaining != 10 || !got.ExpiresAt.Equal(future) {
		t.Errorf("got %+v", got)
	}
}

// ports: none, new in the Go backend (Math.ceil of the days left, to the millisecond)
func TestMemberRoundsDaysUpAndIgnoresTheMicroseconds(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		left time.Duration
		want int32
	}{
		{10*day + time.Millisecond, 11},
		{10 * day, 10},
		{time.Millisecond, 1},
		{0, 0},
		{-time.Millisecond, 0}, // Math.ceil(-0.00000001) is -0, which prints as 0
		{-day, -1},
		{-day - time.Millisecond, -1},
		{-2*day + time.Millisecond, -1},
	} {
		end := now.Add(c.left).Add(900 * time.Microsecond) // the database keeps more than a millisecond
		got := member(memberRow(true, &end), now)
		if *got.DaysRemaining != c.want {
			t.Errorf("%s left: %d days, want %d", c.left, *got.DaysRemaining, c.want)
		}
	}
	// A row with no end date has no days and no expiry, and is not active.
	got := member(memberRow(true, nil), now)
	if got.IsActive || got.HasLapsed || got.DaysRemaining != nil || got.ExpiresAt != nil || got.RenewalCount != 1 {
		t.Errorf("no end date: %+v", got)
	}
}

func newDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool, _ := testdb.New(t)
	return pool
}

func exec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func user(t *testing.T, pool *pgxpool.Pool, id string) {
	t.Helper()
	exec(t, pool, `INSERT INTO "user" (id, email) VALUES ($1, $2)`, id, id+"@example.test")
}

func fetch(t *testing.T, pool *pgxpool.Pool, id string) Context {
	t.Helper()
	got, err := Fetch(t.Context(), dbq.New(pool), id, now)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestFetchAggregatesAdminJudgeLeaderAndMemberFlags(t *testing.T) {
	t.Parallel()
	pool := newDB(t)
	user(t, pool, "u1")
	exec(t, pool, `INSERT INTO admin (user_id, role, permissions) VALUES ('u1', 'admin', '{events}')`)
	var hackathon string
	if err := pool.QueryRow(t.Context(), `INSERT INTO hackathon (name, start_date, end_date) VALUES ('h', $1, $1) RETURNING id`, now).Scan(&hackathon); err != nil {
		t.Fatal(err)
	}
	exec(t, pool, `INSERT INTO judge (user_id, hackathon_id, name, is_active) VALUES ('u1', $1, 'Alex Judge', true)`, hackathon)
	exec(t, pool, `INSERT INTO project_leader (user_id) VALUES ('u1')`)
	exec(t, pool, `INSERT INTO member (user_id, first_name, last_name, membership_start_date, membership_end_date, renewal_count, member_type)
		VALUES ('u1', 'Ada', 'Lovelace', $1, $2, 2, 'continuous')`, now.Add(-day), now.Add(30*day))

	got := fetch(t, pool, "u1")
	if !got.IsAdmin || !got.IsScanner || got.IsBugTester || got.Role == nil || *got.Role != "admin" || !slices.Equal(got.Permissions, []string{"events"}) {
		t.Errorf("admin: %+v", got)
	}
	if !got.IsJudge || got.JudgeID == nil || got.JudgeName == nil || *got.JudgeName != "Alex Judge" || !got.IsProjectLeader {
		t.Errorf("judge or leader: %+v", got)
	}
	if !got.Member.IsMember || !got.Member.IsActive || got.Member.RenewalCount != 2 || *got.Member.MemberType != "continuous" || *got.Member.DaysRemaining != 30 {
		t.Errorf("member: %+v", got.Member)
	}
}

func TestFetchTreatsALapsedFixedTermAppointmentAsNoAdminRow(t *testing.T) {
	t.Parallel()
	pool := newDB(t)
	user(t, pool, "u1")
	exec(t, pool, `INSERT INTO admin (user_id, role, permissions, expires_at) VALUES ('u1', 'admin', '{events}', $1)`, now.Add(-time.Second))
	got := fetch(t, pool, "u1")
	// Not even a scanner: the appointment is over, not narrowed.
	if got.IsAdmin || got.IsScanner || got.Role != nil || len(got.Permissions) != 0 || got.IsProjectLeader {
		t.Errorf("got %+v", got)
	}
}

func TestFetchKeepsAStaffRoleWhoseTermHasNotRunOut(t *testing.T) {
	t.Parallel()
	pool := newDB(t)
	user(t, pool, "u1")
	user(t, pool, "u2")
	exec(t, pool, `INSERT INTO admin (user_id, role, expires_at) VALUES ('u1', 'admin', $1)`, now.Add(time.Minute))
	// A NULL term is a standing appointment.
	exec(t, pool, `INSERT INTO admin (user_id, role) VALUES ('u2', 'admin')`)
	for _, id := range []string{"u1", "u2"} {
		if got := fetch(t, pool, id); !got.IsAdmin || got.Role == nil || *got.Role != "admin" {
			t.Errorf("%s: %+v", id, got)
		}
	}
	// A term that ends this very millisecond has ended.
	exec(t, pool, `UPDATE admin SET expires_at = $1 WHERE user_id = 'u1'`, now)
	if got := fetch(t, pool, "u1"); got.IsAdmin {
		t.Errorf("a term ending now: %+v", got)
	}
}

func TestFetchReturnsDefaultsForAUserWithNoRoles(t *testing.T) {
	t.Parallel()
	pool := newDB(t)
	user(t, pool, "u1")
	got := fetch(t, pool, "u1")
	if got.IsAdmin || got.IsJudge || got.IsProjectLeader || got.IsScanner || got.IsBugTester || got.Role != nil || got.Permissions == nil || got.Member != (Member{}) {
		t.Errorf("got %+v", got)
	}
}

// ports: none, new in the Go backend (the role rules of types/portal-context.ts and the portal-context mapping)
func TestFetchSeparatesStaffVolunteersAndBugTesters(t *testing.T) {
	t.Parallel()
	pool := newDB(t)
	for _, c := range []struct {
		role                                  string
		admin, scanner, bugTester, leaderRole bool
	}{
		{"super_admin", true, true, false, true},
		{"admin", true, true, false, true},
		{"moderator", true, true, false, true},
		// A volunteer holds an admin row but is not staff: reporting them as admin
		// renders nav that every one of those pages rejects, and they lead nothing.
		{"volunteer", false, true, false, false},
		{"bug_tester", false, true, true, false},
	} {
		user(t, pool, c.role)
		exec(t, pool, `INSERT INTO admin (user_id, role) VALUES ($1, $1)`, c.role)
		got := fetch(t, pool, c.role)
		if got.IsAdmin != c.admin || got.IsScanner != c.scanner || got.IsBugTester != c.bugTester || got.IsProjectLeader != c.leaderRole || *got.Role != c.role {
			t.Errorf("%s: %+v", c.role, got)
		}
	}
	// An inactive admin row, judge row or leader row counts for nothing.
	user(t, pool, "off")
	exec(t, pool, `INSERT INTO admin (user_id, role, is_active) VALUES ('off', 'admin', false)`)
	exec(t, pool, `INSERT INTO project_leader (user_id, is_active) VALUES ('off', false)`)
	if got := fetch(t, pool, "off"); got.IsAdmin || got.IsScanner || got.IsProjectLeader {
		t.Errorf("inactive rows: %+v", got)
	}
}

// ports: none, new in the Go backend (judge.findFirst has no order in TypeScript)
func TestFetchPicksTheEarliestActiveJudgeRow(t *testing.T) {
	t.Parallel()
	pool := newDB(t)
	user(t, pool, "u1")
	var hackathons [3]string
	for i := range hackathons {
		err := pool.QueryRow(t.Context(), `INSERT INTO hackathon (name, start_date, end_date) VALUES ($1, $2, $2) RETURNING id`, "h"+string(rune('a'+i)), now).Scan(&hackathons[i])
		if err != nil {
			t.Fatal(err)
		}
	}
	exec(t, pool, `INSERT INTO judge (user_id, hackathon_id, name, is_active, created_at) VALUES
		('u1', $1, 'Inactive', false, $4), ('u1', $2, 'Second', true, $5), ('u1', $3, 'First', true, $4)`,
		hackathons[0], hackathons[1], hackathons[2], now.Add(-2*day), now.Add(-day))
	if got := fetch(t, pool, "u1"); got.JudgeName == nil || *got.JudgeName != "First" {
		t.Errorf("got %+v", got)
	}
}

// counting counts the statements run through it.
type counting struct {
	dbq.DBTX
	n atomic.Int32
}

func (c *counting) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	c.n.Add(1)
	return c.DBTX.Exec(ctx, sql, args...)
}

func (c *counting) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	c.n.Add(1)
	return c.DBTX.Query(ctx, sql, args...)
}

func (c *counting) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	c.n.Add(1)
	return c.DBTX.QueryRow(ctx, sql, args...)
}

func TestGetCachesTheResult(t *testing.T) {
	t.Parallel()
	pool := newDB(t)
	user(t, pool, "u1")
	exec(t, pool, `INSERT INTO admin (user_id, role) VALUES ('u1', 'admin')`)
	db := &counting{DBTX: pool}
	q, c := dbq.New(db), cache.New(cache.Options{})

	first, err := Get(t.Context(), c, q, "u1")
	if err != nil {
		t.Fatal(err)
	}
	afterFirst := db.n.Load()
	second, err := Get(t.Context(), c, q, "u1")
	if err != nil {
		t.Fatal(err)
	}
	if !first.IsAdmin || first.JudgeID != second.JudgeID || second.IsAdmin != first.IsAdmin {
		t.Errorf("first %+v, second %+v", first, second)
	}
	// The point is the cache, not the exact fan-out: the second call must reach the
	// database zero times.
	if afterFirst == 0 || db.n.Load() != afterFirst {
		t.Errorf("queries after the first call %d, after the second %d", afterFirst, db.n.Load())
	}

	// A membership change evicts it, so a member who just paid is not told to pay.
	ClearMembershipCaches(c, "u1")
	if _, err := Get(t.Context(), c, q, "u1"); err != nil || db.n.Load() == afterFirst {
		t.Errorf("queries after the clear %d, err %v", db.n.Load(), err)
	}
}

func TestGetRunsTheLookupOnceForCallersThatMissTogether(t *testing.T) {
	t.Parallel()
	pool := newDB(t)
	user(t, pool, "u1")
	db := &counting{DBTX: pool}
	q := dbq.New(db)
	if _, err := Fetch(t.Context(), q, "u1", now); err != nil {
		t.Fatal(err)
	}
	lookupsForOne := db.n.Load()
	db.n.Store(0)

	c := cache.New(cache.Options{})
	var wg sync.WaitGroup
	results := make([]Context, 2)
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var err error
			if results[i], err = Get(t.Context(), c, q, "u1"); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if db.n.Load() != lookupsForOne || results[0].IsAdmin != results[1].IsAdmin {
		t.Errorf("%d queries for two callers, %d for one", db.n.Load(), lookupsForOne)
	}
}

func TestClearMembershipCachesEvictsWhatReportsMembership(t *testing.T) {
	t.Parallel()
	c := cache.New(cache.Options{})
	keep := []string{"member:me:other", "user:u2:portal", "hackathon:current-id"}
	drop := []string{"member:me:u1", "member:status:u1:2026", "member:history:u1", "members:list:all", Key("u1")}
	for _, k := range append(slices.Clone(keep), drop...) {
		c.Set(k, 1, time.Minute)
	}
	ClearMembershipCaches(c, "u1")
	for _, k := range keep {
		if _, ok := cache.Get[int](c, k); !ok {
			t.Errorf("%s was evicted", k)
		}
	}
	for _, k := range drop {
		if _, ok := cache.Get[int](c, k); ok {
			t.Errorf("%s survived", k)
		}
	}
}

// ports: none, new in the Go backend (resolveHackathonId in services/portal-context.ts has no TS test)
func TestResolveHackathonIDKeepsANamedEditionAndCachesTheCurrentOne(t *testing.T) {
	t.Parallel()
	pool := newDB(t)
	db := &counting{DBTX: pool}
	q, c := dbq.New(db), cache.New(cache.Options{})
	exec(t, pool, `INSERT INTO hackathon (name, status, start_date, end_date) VALUES ('open', 'open', $1, $2)`, time.Now().Add(-day), time.Now().Add(day))

	if got, err := ResolveHackathonID(t.Context(), c, q, "named"); err != nil || got != "named" || db.n.Load() != 0 {
		t.Errorf("a named edition: %q, %v, %d queries", got, err, db.n.Load())
	}
	first, err := ResolveHackathonID(t.Context(), c, q, "")
	if err != nil || first == "" {
		t.Fatalf("current edition: %q, %v", first, err)
	}
	queries := db.n.Load()
	if again, err := ResolveHackathonID(t.Context(), c, q, ""); err != nil || again != first || db.n.Load() != queries {
		t.Errorf("second ask: %q, %v, %d queries after %d", again, err, db.n.Load(), queries)
	}
	// "" is cached too: a miss also reads as none.
	exec(t, pool, `DELETE FROM hackathon`)
	c.Delete(currentHackathonKey)
	if got, err := ResolveHackathonID(t.Context(), c, q, ""); err != nil || got != "" {
		t.Errorf("no editions: %q, %v", got, err)
	}
}
