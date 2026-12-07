// ports: packages/api/src/middleware/procedures.ts role rules, as tested in packages/api/src/.internal-tests/hackathon-admin-edge.test.ts (Bug tester tier, Hackathon bans)
package auth_test

import (
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/sites/backend/internal/auth"
	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	"github.com/DataScience-GT/query/sites/backend/internal/testdb"
)

// session gives userID a session that expires after ttl (negative: already).
func session(t *testing.T, pool *pgxpool.Pool, token, userID string, ttl time.Duration) {
	t.Helper()
	_, err := pool.Exec(t.Context(),
		`INSERT INTO session ("sessionToken", "userId", expires) VALUES ($1, $2, now() + $3 * interval '1 second')`,
		token, userID, ttl.Seconds())
	if err != nil {
		t.Fatal(err)
	}
}

func user(t *testing.T, pool *pgxpool.Pool, id string, name *string) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), `INSERT INTO "user" (id, email, name) VALUES ($1, $2, $3)`, id, id+"@gatech.edu", name); err != nil {
		t.Fatal(err)
	}
}

// A session names its user, name and all, and nothing else: a missing, unknown,
// expired or malformed token is anonymous, not an error. Deleting the row, which
// is what a sign-out does, ends the session on the next call.
func TestSession(t *testing.T) {
	pool, _ := testdb.New(t)
	ctx := t.Context()
	store := auth.NewStore(pool)
	ada := "Ada"
	user(t, pool, "ada", &ada)
	user(t, pool, "grace", nil)
	session(t, pool, "ada-token", "ada", time.Hour)
	session(t, pool, "grace-token", "grace", time.Hour)
	session(t, pool, "old-token", "ada", -time.Second)

	got, err := store.Session(ctx, "ada-token")
	if err != nil || got == nil || got.ID != "ada" || got.Email != "ada@gatech.edu" || got.Name == nil || *got.Name != "Ada" {
		t.Errorf("ada: got %+v, %v", got, err)
	}
	if got, err = store.Session(ctx, "grace-token"); err != nil || got == nil || got.ID != "grace" || got.Name != nil {
		t.Errorf("grace, who has no name: got %+v, %v", got, err)
	}
	for name, token := range map[string]string{"no token": "", "unknown token": "nope", "not UTF-8": "\xff", "expired": "old-token"} {
		if got, err := store.Session(ctx, token); got != nil || err != nil {
			t.Errorf("%s: got %+v, %v, want anonymous", name, got, err)
		}
	}

	if _, err := pool.Exec(ctx, `DELETE FROM session WHERE "sessionToken" = 'ada-token'`); err != nil {
		t.Fatal(err)
	}
	if got, err := store.Session(ctx, "ada-token"); got != nil || err != nil {
		t.Errorf("after the row is deleted: got %+v, %v, want anonymous", got, err)
	}
	if got, _ := store.Session(ctx, "grace-token"); got == nil {
		t.Error("another user's session did not survive")
	}
}

// A database that cannot answer is not "anonymous": the caller gets an error,
// and the error never holds the token.
func TestSessionFailureIsNotAnonymous(t *testing.T) {
	pool, _ := testdb.New(t)
	store := auth.NewStore(pool)
	pool.Close()
	got, err := store.Session(t.Context(), "secret-token")
	if got != nil || err == nil || !strings.Contains(err.Error(), "auth: session lookup") {
		t.Fatalf("got %+v, %v, want the lookup error", got, err)
	}
	if strings.Contains(err.Error(), "secret-token") {
		t.Errorf("the error holds the token: %v", err)
	}
}

// Only an active admin row counts, and the row comes back with its term so the
// caller can judge it.
func TestAdminReadsTheActiveRowOnly(t *testing.T) {
	pool, _ := testdb.New(t)
	ctx := t.Context()
	store := auth.NewStore(pool)
	for _, id := range []string{"on", "off", "none"} {
		user(t, pool, id, nil)
	}
	for _, q := range []string{
		`INSERT INTO admin (user_id, role, expires_at) VALUES ('on', 'admin', now() - interval '1 hour')`,
		`INSERT INTO admin (user_id, role, is_active) VALUES ('off', 'admin', false)`,
	} {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	on, err := store.Admin(ctx, "on")
	if err != nil || on == nil || on.Role != "admin" || on.ExpiresAt == nil {
		t.Fatalf("an expired term: got %+v, %v, want the row", on, err)
	}
	for _, id := range []string{"off", "none"} {
		if got, err := store.Admin(ctx, id); got != nil || err != nil {
			t.Errorf("%s: got %+v, %v, want no row", id, got, err)
		}
	}
}

func TestProjectLeader(t *testing.T) {
	pool, _ := testdb.New(t)
	ctx := t.Context()
	store := auth.NewStore(pool)
	user(t, pool, "lead", nil)
	user(t, pool, "former", nil)
	for _, q := range []string{
		`INSERT INTO project_leader (user_id) VALUES ('lead')`,
		`INSERT INTO project_leader (user_id, is_active) VALUES ('former', false)`,
	} {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	for id, want := range map[string]bool{"lead": true, "former": false, "nobody": false} {
		if got, err := store.ProjectLeader(ctx, id); err != nil || got != want {
			t.Errorf("%s: got %v, %v, want %v", id, got, err, want)
		}
	}
}

// Bans are stored trimmed and lowercased, so the address is too: the ban holds
// whatever case and padding the account's email has.
func TestHackathonBannedMatchesTheAddressNotItsSpelling(t *testing.T) {
	pool, _ := testdb.New(t)
	ctx := t.Context()
	store := auth.NewStore(pool)
	if _, err := pool.Exec(ctx, `INSERT INTO hackathon_ban (email, reason) VALUES ('banned.person@example.com', 'test')`); err != nil {
		t.Fatal(err)
	}
	for email, want := range map[string]bool{
		"banned.person@example.com":      true,
		"Banned.Person@Example.com":      true,
		" \tBanned.Person@Example.com\n": true,
		"someone.else@example.com":       false,
		"":                               false,
	} {
		if got, err := store.HackathonBanned(ctx, email); err != nil || got != want {
			t.Errorf("%q: got %v, %v, want %v", email, got, err, want)
		}
	}
}

func TestStaffRoles(t *testing.T) {
	for role, want := range map[string]bool{
		"super_admin": true, "admin": true, "moderator": true,
		"volunteer": false, "bug_tester": false, "": false, "owner": false,
	} {
		if got := auth.IsStaff(role); got != want {
			t.Errorf("IsStaff(%q) = %v, want %v", role, got, want)
		}
	}
	if !auth.IsBugTester("bug_tester") || auth.IsBugTester("admin") || auth.IsBugTester("") {
		t.Error("IsBugTester names bug_tester and nothing else")
	}
}

func TestExpired(t *testing.T) {
	now := time.Date(2026, 9, 1, 12, 0, 0, 0, time.UTC)
	at := func(d time.Duration) *time.Time { v := now.Add(d); return &v }
	for name, tc := range map[string]struct {
		expiresAt *time.Time
		want      bool
	}{
		"a standing appointment": {nil, false},
		"a term still running":   {at(time.Second), false},
		"a term ending now":      {at(0), true},
		"a term that ran out":    {at(-time.Second), true},
	} {
		if got := auth.Expired(&dbq.Admin{ExpiresAt: tc.expiresAt}, now); got != tc.want {
			t.Errorf("%s: got %v, want %v", name, got, tc.want)
		}
	}
}

// ports: none, new in the Go backend. The Next server and Go name the identity
// headers separately, and a header one side renames would silently make every
// caller anonymous.
func TestHeaderNamesMatchTheContract(t *testing.T) {
	src, err := os.ReadFile("../../../../packages/contract/src/headers.ts")
	if err != nil {
		t.Fatal(err)
	}
	ts := map[string]string{}
	for _, m := range regexp.MustCompile(`export const (\w+) = "([^"]+)";`).FindAllStringSubmatch(string(src), -1) {
		ts[m[1]] = m[2]
	}
	for name, want := range map[string]string{
		"SESSION_HEADER":     auth.SessionHeader,
		"JUDGE_GUEST_HEADER": auth.JudgeGuestHeader,
		"CLIENT_IP_HEADER":   auth.ClientIPHeader,
	} {
		if ts[name] != want {
			t.Errorf("%s: headers.ts has %q, Go has %q", name, ts[name], want)
		}
		if !strings.HasPrefix(want, ts["IDENTITY_HEADER_PREFIX"]) {
			t.Errorf("%s: %q does not start with the prefix the proxy strips, %q", name, want, ts["IDENTITY_HEADER_PREFIX"])
		}
	}
}
