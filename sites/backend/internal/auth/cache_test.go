// ports: packages/api/src/middleware/procedures.ts caches (admin row 5 s, staff 60 s, project leader 60 s, hackathon ban 60 s) and packages/api/src/routers/user.ts me (120 s), as tested in packages/api/src/.internal-tests/hot-path-round-trips.db.test.ts (round trips)
package auth_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/sites/backend/internal/auth"
	"github.com/DataScience-GT/query/sites/backend/internal/cache"
	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	"github.com/DataScience-GT/query/sites/backend/internal/testdb"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time          { return c.t }
func (c *clock) advance(d time.Duration) { c.t = c.t.Add(d) }

// cached is a Store that keeps what it reads in a cache on a clock the test moves.
func cached(t *testing.T) (*auth.Store, *cache.Cache, *pgxpool.Pool, *clock) {
	t.Helper()
	pool, _ := testdb.New(t)
	clk := &clock{t: time.Date(2027, 2, 26, 12, 0, 0, 0, time.UTC)}
	c := cache.New(cache.Options{Now: clk.now})
	return auth.NewStore(pool).WithCache(c), c, pool, clk
}

func exec(t *testing.T, pool *pgxpool.Pool, sql string) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), sql); err != nil {
		t.Fatal(err)
	}
}

// The admin row is kept 5 s: long enough that a burst of scans is one lookup, and
// short enough that a removed staff member is not valid for a minute on every
// other instance. Only a row is kept, so a grant shows at once.
func TestAdminRowIsKeptFiveSeconds(t *testing.T) {
	store, c, pool, clk := cached(t)
	user(t, pool, "ada", nil)

	if got, err := store.Admin(t.Context(), "ada"); got != nil || err != nil {
		t.Fatalf("no row: got %+v, %v", got, err)
	}
	exec(t, pool, `INSERT INTO admin (user_id, role) VALUES ('ada', 'admin')`)
	if got, _ := store.Admin(t.Context(), "ada"); got == nil || got.Role != "admin" {
		t.Fatalf("a grant did not show at once: %+v", got)
	}

	exec(t, pool, `UPDATE admin SET is_active = false WHERE user_id = 'ada'`)
	clk.advance(4 * time.Second)
	if got, _ := store.Admin(t.Context(), "ada"); got == nil {
		t.Error("the row was read again inside 5 s")
	}
	clk.advance(2 * time.Second)
	if got, _ := store.Admin(t.Context(), "ada"); got != nil {
		t.Error("the row was kept past 5 s")
	}

	exec(t, pool, `UPDATE admin SET is_active = true WHERE user_id = 'ada'`)
	_, _ = store.Admin(t.Context(), "ada")
	exec(t, pool, `UPDATE admin SET is_active = false WHERE user_id = 'ada'`)
	auth.ForgetAdmin(c, "ada")
	if got, _ := store.Admin(t.Context(), "ada"); got != nil {
		t.Error("ForgetAdmin did not drop the row")
	}
}

// Whether the caller is staff is kept 60 s whichever way it came out, and ForgetAdmin drops it.
func TestStaffAnswerIsKeptAMinuteEitherWay(t *testing.T) {
	store, c, pool, clk := cached(t)
	for _, id := range []string{"staff", "plain", "tester", "volunteer", "expired"} {
		user(t, pool, id, nil)
	}
	for id, role := range map[string]string{"staff": "moderator", "tester": "bug_tester", "volunteer": "volunteer", "expired": "admin"} {
		exec(t, pool, `INSERT INTO admin (user_id, role) VALUES ('`+id+`', '`+role+`')`)
	}
	exec(t, pool, `UPDATE admin SET expires_at = now() - interval '1 hour' WHERE user_id = 'expired'`)
	want := map[string]bool{"staff": true, "plain": false, "tester": false, "volunteer": false, "expired": false}
	for id, w := range want {
		if got, err := store.Staff(t.Context(), id); err != nil || got != w {
			t.Errorf("%s: got %v, %v, want %v", id, got, err, w)
		}
	}

	// Both answers hold when the rows change: the yes, and the no.
	exec(t, pool, `UPDATE admin SET is_active = false WHERE user_id = 'staff'`)
	exec(t, pool, `INSERT INTO admin (user_id, role) VALUES ('plain', 'admin')`)
	clk.advance(59 * time.Second)
	for id, w := range want {
		if got, _ := store.Staff(t.Context(), id); got != w {
			t.Errorf("%s inside the minute: got %v, want %v", id, got, w)
		}
	}
	clk.advance(2 * time.Second)
	if got, _ := store.Staff(t.Context(), "staff"); got {
		t.Error("the demoted staff member was staff past a minute")
	}
	if got, _ := store.Staff(t.Context(), "plain"); !got {
		t.Error("the new admin was not staff past a minute")
	}
	exec(t, pool, `UPDATE admin SET is_active = false WHERE user_id = 'plain'`)
	auth.ForgetAdmin(c, "plain")
	if got, _ := store.Staff(t.Context(), "plain"); got {
		t.Error("ForgetAdmin did not drop the answer")
	}
}

func TestProjectLeaderAnswerIsKeptAMinuteEitherWay(t *testing.T) {
	store, c, pool, clk := cached(t)
	user(t, pool, "lead", nil)
	user(t, pool, "newbie", nil)
	exec(t, pool, `INSERT INTO project_leader (user_id) VALUES ('lead')`)
	for id, w := range map[string]bool{"lead": true, "newbie": false} {
		if got, _ := store.ProjectLeader(t.Context(), id); got != w {
			t.Fatalf("%s: got %v", id, got)
		}
	}
	exec(t, pool, `DELETE FROM project_leader`)
	exec(t, pool, `INSERT INTO project_leader (user_id) VALUES ('newbie')`)
	clk.advance(30 * time.Second)
	if got, _ := store.ProjectLeader(t.Context(), "lead"); !got {
		t.Error("the yes was read again inside a minute")
	}
	if got, _ := store.ProjectLeader(t.Context(), "newbie"); got {
		t.Error("the no was read again inside a minute")
	}
	auth.ForgetLeader(c, "newbie")
	if got, _ := store.ProjectLeader(t.Context(), "newbie"); !got {
		t.Error("ForgetLeader did not drop the answer")
	}
	clk.advance(31 * time.Second)
	if got, _ := store.ProjectLeader(t.Context(), "lead"); got {
		t.Error("the answer was kept past a minute")
	}
}

// The ban is kept by the address, not its spelling, and is dropped by the address too.
func TestBanAnswerIsKeptAMinuteByAddress(t *testing.T) {
	store, c, pool, clk := cached(t)
	if got, _ := store.HackathonBanned(t.Context(), "Person@Example.com"); got {
		t.Fatal("banned before the ban")
	}
	exec(t, pool, `INSERT INTO hackathon_ban (email, reason) VALUES ('person@example.com', 'test')`)
	clk.advance(30 * time.Second)
	if got, _ := store.HackathonBanned(t.Context(), " person@example.com "); got {
		t.Error("the answer was read again inside a minute")
	}
	auth.ForgetBan(c, "  PERSON@example.com")
	if got, _ := store.HackathonBanned(t.Context(), "person@example.com"); !got {
		t.Error("ForgetBan did not drop the answer")
	}
	exec(t, pool, `DELETE FROM hackathon_ban`)
	clk.advance(61 * time.Second)
	if got, _ := store.HackathonBanned(t.Context(), "person@example.com"); got {
		t.Error("the answer was kept past a minute")
	}
}

// A second call inside the TTL makes no round trip, which is the point of the cache.
func TestAKeptRoleCostsNoRoundTrip(t *testing.T) {
	store, _, pool, _ := cached(t)
	user(t, pool, "ada", nil)
	exec(t, pool, `INSERT INTO admin (user_id, role) VALUES ('ada', 'admin')`)
	for name, call := range map[string]func(ctx context.Context) error{
		"Admin":           func(ctx context.Context) error { _, err := store.Admin(ctx, "ada"); return err },
		"Staff":           func(ctx context.Context) error { _, err := store.Staff(ctx, "ada"); return err },
		"ProjectLeader":   func(ctx context.Context) error { _, err := store.ProjectLeader(ctx, "ada"); return err },
		"HackathonBanned": func(ctx context.Context) error { _, err := store.HackathonBanned(ctx, "ada@gatech.edu"); return err },
	} {
		ctx, trips := testdb.CountQueries(t.Context())
		for range 3 {
			if err := call(ctx); err != nil {
				t.Fatal(err)
			}
		}
		if got := trips(); got != 1 {
			t.Errorf("%s: %d round trips for 3 calls, want 1", name, got)
		}
	}
}

// Me is kept two minutes. A user who is gone is an error, which is not kept, and
// member.update drops it with the pattern user:*:profile.
func TestMeIsKeptTwoMinutes(t *testing.T) {
	_, c, pool, clk := cached(t)
	q := dbq.New(pool)
	ctx := t.Context()
	if _, err := auth.Me(ctx, c, q, "ada"); err == nil {
		t.Fatal("a user who is not there was found")
	}
	name := "Ada"
	user(t, pool, "ada", &name)
	if got, err := auth.Me(ctx, c, q, "ada"); err != nil || got.ID != "ada" || got.Name == nil || *got.Name != "Ada" {
		t.Fatalf("got %+v, %v: the failure was kept", got, err)
	}
	exec(t, pool, `UPDATE "user" SET name = 'Ada L.' WHERE id = 'ada'`)
	clk.advance(119 * time.Second)
	if got, _ := auth.Me(ctx, c, q, "ada"); *got.Name != "Ada" {
		t.Error("read again inside 2 minutes")
	}
	clk.advance(2 * time.Second)
	if got, _ := auth.Me(ctx, c, q, "ada"); *got.Name != "Ada L." {
		t.Error("kept past 2 minutes")
	}
	exec(t, pool, `UPDATE "user" SET name = 'Ada M.' WHERE id = 'ada'`)
	c.DeletePattern("user:*:profile")
	if got, _ := auth.Me(ctx, c, q, "ada"); *got.Name != "Ada M." {
		t.Error("user:*:profile did not drop it")
	}
	if auth.ProfileKey("ada") != "user:ada:profile" {
		t.Errorf("key %q", auth.ProfileKey("ada"))
	}
}

// Without a cache every call reads the database, as before.
func TestAStoreWithoutACacheReadsEveryTime(t *testing.T) {
	pool, _ := testdb.New(t)
	store := auth.NewStore(pool)
	user(t, pool, "ada", nil)
	exec(t, pool, `INSERT INTO admin (user_id, role) VALUES ('ada', 'admin')`)
	_, _ = store.Admin(t.Context(), "ada")
	exec(t, pool, `UPDATE admin SET is_active = false WHERE user_id = 'ada'`)
	if got, _ := store.Admin(t.Context(), "ada"); got != nil {
		t.Error("a store without a cache kept a row")
	}
	var none *auth.Store
	if none.WithCache(nil) != nil {
		t.Error("a nil store grew a cache")
	}
}
