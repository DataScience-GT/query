// ports: none, new in the Go backend (seed-local.ts and seed-club-projects.ts had no TS tests)
package seed_test

import (
	"encoding/json"
	"maps"
	"os"
	"regexp"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/apps/api/internal/seed"
	"github.com/DataScience-GT/query/apps/api/internal/testdb"
)

// at is a fixed clock, so a second run lands in the same five-minute bucket.
var at = time.Date(2026, 12, 6, 15, 0, 0, 0, time.UTC)

func run(t *testing.T, pool *pgxpool.Pool, scale int) {
	t.Helper()
	if err := seed.Run(t.Context(), pool, seed.Options{Scale: scale, Now: at}); err != nil {
		t.Fatal(err)
	}
}

// counts is the number of rows in every table but goose's ledger.
func counts(t *testing.T, pool *pgxpool.Pool) map[string]int {
	t.Helper()
	rows, err := pool.Query(t.Context(), `SELECT tablename FROM pg_tables WHERE schemaname = 'public' AND tablename <> 'goose_db_version'`)
	if err != nil {
		t.Fatal(err)
	}
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		tables = append(tables, name)
	}
	rows.Close()
	got := map[string]int{}
	for _, name := range tables {
		var n int
		if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM "`+name+`"`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		got[name] = n
	}
	return got
}

func TestASecondRunAddsNoRows(t *testing.T) {
	t.Parallel()
	pool, _ := testdb.New(t)
	for _, scale := range []int{1, 3} {
		run(t, pool, scale)
		first := counts(t, pool)
		run(t, pool, scale)
		if second := counts(t, pool); !maps.Equal(first, second) {
			t.Errorf("scale %d: row counts changed on a second run:\nfirst  %v\nsecond %v", scale, first, second)
		}
	}
}

func TestScaleTwentyHasTwentyTimesTheParticipants(t *testing.T) {
	t.Parallel()
	one, _ := testdb.New(t)
	twenty, _ := testdb.New(t)
	run(t, one, 1)
	run(t, twenty, 20)
	if base, big := counts(t, one)["hackathon_participant"], counts(t, twenty)["hackathon_participant"]; base == 0 || big < 20*base {
		t.Errorf("participants: %d at scale 1, %d at scale 20; want at least %d", base, big, 20*base)
	}
}

// Spring has no bootcamp of its own, so the seed files one under the fall it
// replays.
func TestASpringSeedFilesTheBootcampUnderTheFallBefore(t *testing.T) {
	t.Parallel()
	pool, _ := testdb.New(t)
	if err := seed.Run(t.Context(), pool, seed.Options{Scale: 1, Now: time.Date(2027, 2, 1, 15, 0, 0, 0, time.UTC)}); err != nil {
		t.Fatal(err)
	}
	var workshops, sessions, elsewhere, checkIns int
	err := pool.QueryRow(t.Context(), `SELECT
		(SELECT count(*) FROM bootcamp_workshop WHERE term = '2026-fall'),
		(SELECT count(*) FROM event WHERE bootcamp_term = '2026-fall' AND event_date < '2027-01-01'),
		(SELECT count(*) FROM bootcamp_workshop WHERE term <> '2026-fall') + (SELECT count(*) FROM event WHERE bootcamp_term <> '2026-fall'),
		(SELECT count(*) FROM event_check_in c JOIN event e ON e.id = c.event_id WHERE e.bootcamp_term = '2026-fall')`).Scan(&workshops, &sessions, &elsewhere, &checkIns)
	if err != nil || workshops != 4 || sessions != 4 || elsewhere != 0 || checkIns == 0 {
		t.Errorf("fall workshops %d, past sessions %d, other terms %d, check-ins %d, %v", workshops, sessions, elsewhere, checkIns, err)
	}
}

// extraRows are what the Go seed writes beyond packages/db/scripts/seed-local.ts,
// whose row counts testdata/ts-seed-row-counts.json holds (it ran on a migrated
// database): the staff tiers and the ban that the other checks need.
var extraRows = map[string]int{
	"user":                            4, // staff, bug tester, volunteer, banned
	"admin":                           3, // staff, bug tester, volunteer
	"hackathon_volunteer_application": 1,
	"hackathon_ban":                   1,
	"club_project_opening":            1, // migration 00010 opens Fall 2026
}

func TestTheBaseSeedWritesTheTypeScriptSeedsRows(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("testdata/ts-seed-row-counts.json")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int{}
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	for table, n := range extraRows {
		want[table] += n
	}
	pool, _ := testdb.New(t)
	run(t, pool, 1)
	got := counts(t, pool)
	for table, n := range got {
		if n != want[table] {
			t.Errorf("%s has %d rows, the TypeScript seed plus the extra roles writes %d", table, n, want[table])
		}
	}
}

func TestEveryAccountCanDoWhatItsRoleSays(t *testing.T) {
	t.Parallel()
	pool, _ := testdb.New(t)
	run(t, pool, 1)
	// Each query reads one text value for the account's user id.
	checks := map[string][2]string{
		"super admin":   {`SELECT role FROM admin WHERE user_id = $1`, "super_admin"},
		"admin":         {`SELECT role FROM admin WHERE user_id = $1`, "admin"},
		"bug tester":    {`SELECT role FROM admin WHERE user_id = $1`, "bug_tester"},
		"volunteer":     {`SELECT a.role || ' ' || v.status FROM admin a JOIN hackathon_volunteer_application v ON v.user_id = a.user_id WHERE a.user_id = $1 AND v.checked_in_at IS NOT NULL`, "volunteer approved"},
		"judge":         {`SELECT 'active' FROM judge WHERE user_id = $1 AND is_active`, "active"},
		"member":        {`SELECT member_type FROM member WHERE user_id = $1 AND is_active`, "continuous"},
		"hacker":        {`SELECT registration_status FROM hackathon_participant WHERE user_id = $1`, "checked_in"},
		"banned hacker": {`SELECT 'banned' FROM hackathon_ban b JOIN "user" u ON u.email = b.email WHERE u.id = $1`, "banned"},
	}
	for _, a := range seed.Accounts {
		check, ok := checks[a.Role]
		if !ok {
			t.Errorf("no check for the role %q", a.Role)
			continue
		}
		var got string
		if err := pool.QueryRow(t.Context(), check[0], a.UserID).Scan(&got); err != nil || got != check[1] {
			t.Errorf("%s (%s): %q, %v; want %q", a.Role, a.UserID, got, err, check[1])
		}
		var email string
		if err := pool.QueryRow(t.Context(), `SELECT email FROM "user" WHERE id = $1`, a.UserID).Scan(&email); err != nil || email != a.Email() {
			t.Errorf("%s: user email %q, %v; want %q", a.Role, email, err, a.Email())
		}
	}
}

func TestAnEditionTheSeedDidNotWriteIsLeftAlone(t *testing.T) {
	t.Parallel()
	pool, _ := testdb.New(t)
	if _, err := pool.Exec(t.Context(), `INSERT INTO hackathon (name, start_date, end_date) VALUES ('Hacklytics Local', $1, $1)`, at); err != nil {
		t.Fatal(err)
	}
	run(t, pool, 2)
	var teams, participants int
	if err := pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM hackathon_team), (SELECT count(*) FROM hackathon_participant)`).Scan(&teams, &participants); err != nil || teams+participants != 0 {
		t.Errorf("teams %d, participants %d, %v; want none in an edition the seed did not write", teams, participants, err)
	}
}

func TestRunRefusesAScaleBelowOne(t *testing.T) {
	t.Parallel()
	pool, _ := testdb.New(t)
	if err := seed.Run(t.Context(), pool, seed.Options{Scale: 0}); err == nil {
		t.Error("Run accepted scale 0")
	}
}

func TestCreateSession(t *testing.T) {
	t.Parallel()
	pool, _ := testdb.New(t)
	run(t, pool, 1)
	token, err := seed.CreateSession(t.Context(), pool, "Admin@Example.Test")
	if err != nil || !regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`).MatchString(token) {
		t.Fatalf("CreateSession = %q, %v; want a version 4 UUID", token, err)
	}
	var userID string
	var days float64
	err = pool.QueryRow(t.Context(), `SELECT "userId", extract(epoch FROM expires - now()) / 86400 FROM session WHERE "sessionToken" = $1`, token).Scan(&userID, &days)
	if err != nil || userID != "seed-admin" || days < 29.9 || days > 30 {
		t.Errorf("session: user %q, expires in %.2f days, %v; want seed-admin and 30 days", userID, days, err)
	}
	// The lookup that the Go backend and Auth.js make with the token.
	var email string
	err = pool.QueryRow(t.Context(), `SELECT u.email FROM session s JOIN "user" u ON u.id = s."userId" WHERE s."sessionToken" = $1 AND s.expires > now()`, token).Scan(&email)
	if err != nil || email != "admin@example.test" {
		t.Errorf("the session lookup found %q, %v; want admin@example.test", email, err)
	}
	if other, _ := seed.CreateSession(t.Context(), pool, "admin@example.test"); other == token {
		t.Error("two sessions share a token")
	}
	if _, err := seed.CreateSession(t.Context(), pool, "nobody@example.test"); err == nil {
		t.Error("CreateSession made a session for an email no user has")
	}
}
