// ports: packages/db/src/services/membership.test.ts (resolveCurrentHackathonId)
package membership_test

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	"github.com/DataScience-GT/query/apps/api/internal/membership"
	"github.com/DataScience-GT/query/apps/api/internal/testdb"
)

const day = 24 * time.Hour

// now is the moment every test acts at, a few months into the fall semester.
var now = time.Date(2026, time.September, 10, 15, 0, 0, 0, time.UTC)

func newDB(t *testing.T) (*pgxpool.Pool, *dbq.Queries) {
	t.Helper()
	pool, _ := testdb.New(t)
	return pool, dbq.New(pool)
}

func exec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func user(t *testing.T, pool *pgxpool.Pool, id, email string) {
	t.Helper()
	exec(t, pool, `INSERT INTO "user" (id, email, name) VALUES ($1, $2, $3)`, id, email, "User "+id)
}

func hackathon(t *testing.T, pool *pgxpool.Pool, name, status string, start, end time.Time) string {
	t.Helper()
	var id string
	err := pool.QueryRow(t.Context(), `INSERT INTO hackathon (name, status, start_date, end_date) VALUES ($1, $2, $3, $4) RETURNING id`, name, status, start, end).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestCurrentHackathonID(t *testing.T) {
	t.Parallel()
	// The editions of the cases: one running, last year's, and next year's in each state.
	setup := func(t *testing.T, pool *pgxpool.Pool, names ...string) map[string]string {
		ids := map[string]string{}
		for _, name := range names {
			switch name {
			case "running":
				ids[name] = hackathon(t, pool, name, "open", now.Add(-day), now.Add(day))
			case "lastYear":
				ids[name] = hackathon(t, pool, name, "completed", now.Add(-300*day), now.Add(-298*day))
			case "draft", "announced", "open":
				ids[name] = hackathon(t, pool, "next "+name, name, now.Add(300*day), now.Add(302*day))
			}
		}
		return ids
	}
	for _, c := range []struct {
		name     string
		editions []string
		want     string // the edition's name, or "" for none
	}{
		{"prefers the edition actually running", []string{"lastYear", "running", "draft"}, "running"},
		// The fallback ordered by start date with no filter, so the day staff drafted
		// next year's edition it became "current" for the whole platform: every
		// member read as lapsed.
		{"falls back to the newest edition that is not a draft", []string{"lastYear", "draft"}, "lastYear"},
		// Announcing next year is a marketing act, not an administrative one.
		{"does not hand the current edition to one that is only announced", []string{"lastYear", "announced"}, "lastYear"},
		{"hands it over once the announced edition opens", []string{"lastYear", "open"}, "open"},
		{"resolves nothing when every edition is a draft", []string{"draft"}, ""},
		{"resolves nothing when there are no editions at all", nil, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			pool, q := newDB(t)
			ids := setup(t, pool, c.editions...)
			got, err := membership.CurrentHackathonID(t.Context(), q, now)
			if err != nil {
				t.Fatal(err)
			}
			if got != ids[c.want] {
				t.Errorf("got %q, want %q (%s)", got, ids[c.want], c.want)
			}
		})
	}
}

// memberRow is a person's member row.
func memberRow(t *testing.T, q *dbq.Queries, userID string) (dbq.Member, bool) {
	t.Helper()
	row, err := q.MemberForUpdate(t.Context(), userID)
	if err != nil {
		return dbq.Member{}, false
	}
	return row, true
}

// history is the membership_history rows of a member, oldest first.
func history(t *testing.T, pool *pgxpool.Pool, memberID string) (rows []dbq.MembershipHistory) {
	t.Helper()
	r, err := pool.Query(t.Context(), `SELECT id, member_id, action, start_date, end_date, notes, created_at FROM membership_history WHERE member_id = $1 ORDER BY created_at, id`, memberID)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	for r.Next() {
		var h dbq.MembershipHistory
		if err := r.Scan(&h.ID, &h.MemberID, &h.Action, &h.StartDate, &h.EndDate, &h.Notes, &h.CreatedAt); err != nil {
			t.Fatal(err)
		}
		rows = append(rows, h)
	}
	return rows
}

// existing inserts a member who holds a term until end.
func existing(t *testing.T, pool *pgxpool.Pool, userID string, end time.Time, renewals int, term *string) {
	t.Helper()
	user(t, pool, userID, userID+"@example.test")
	exec(t, pool, `INSERT INTO member (user_id, first_name, last_name, membership_start_date, membership_end_date, renewal_count, bootcamp_member, bootcamp_term)
		VALUES ($1, 'Ada', 'Lovelace', $2, $3, $4, $5, $6)`, userID, end.Add(-365*day), end, renewals, term != nil, term)
}

func join(t *testing.T, pool *pgxpool.Pool, bootcamp bool) time.Time {
	t.Helper()
	end, err := membership.Join(t.Context(), pool, "u1", bootcamp, now)
	if err != nil {
		t.Fatal(err)
	}
	return end
}

func inBootcamp(m dbq.Member, term string) bool {
	return m.BootcampMember && m.BootcampTerm != nil && *m.BootcampTerm == term
}

func TestJoinGivesANewAccountAYearNamedAfterIt(t *testing.T) {
	t.Parallel()
	pool, q := newDB(t)
	user(t, pool, "u1", "u1@example.test")
	exec(t, pool, `UPDATE "user" SET name = '  Ada   King Lovelace ' WHERE id = 'u1'`)

	end := join(t, pool, false)

	year := now.AddDate(1, 0, 0)
	m, ok := memberRow(t, q, "u1")
	if !ok || !end.Equal(year) || m.MembershipEndDate == nil || !m.MembershipEndDate.Equal(year) || !m.MembershipStartDate.Equal(now) ||
		!m.IsActive || m.MemberType != "new" || m.RenewalCount != 0 || m.FirstName != "Ada" || m.LastName != "King Lovelace" {
		t.Errorf("end %s, member = %+v", end, m)
	}
	if m.BootcampMember || m.BootcampTerm != nil {
		t.Errorf("joined the bootcamp unasked: %+v", m)
	}
	rows := history(t, pool, m.ID)
	if len(rows) != 1 || rows[0].Action != "joined" || !rows[0].StartDate.Equal(now) || rows[0].EndDate == nil || !rows[0].EndDate.Equal(year) {
		t.Errorf("history = %+v", rows)
	}
}

func TestJoinNamesAnAccountWithNoName(t *testing.T) {
	t.Parallel()
	pool, q := newDB(t)
	exec(t, pool, `INSERT INTO "user" (id, email) VALUES ('u1', 'u1@example.test')`)
	join(t, pool, false)
	if m, _ := memberRow(t, q, "u1"); m.FirstName != "Member" || m.LastName != "Member" {
		t.Errorf("named %q %q", m.FirstName, m.LastName)
	}
}

// A profile that never joined keeps what it holds, and this is its first
// membership, not a renewal.
func TestJoinActivatesAProfile(t *testing.T) {
	t.Parallel()
	pool, q := newDB(t)
	user(t, pool, "u1", "u1@example.test")
	exec(t, pool, `INSERT INTO member (user_id, first_name, last_name, school, is_active, membership_start_date)
		VALUES ('u1', 'Grace', 'Hopper', 'Georgia Tech', false, $1)`, now.Add(-90*day))

	end := join(t, pool, false)

	year := now.AddDate(1, 0, 0)
	m, _ := memberRow(t, q, "u1")
	if !end.Equal(year) || !m.IsActive || m.MembershipEndDate == nil || !m.MembershipEndDate.Equal(year) || !m.MembershipStartDate.Equal(now) ||
		m.MemberType != "new" || m.RenewalCount != 0 || m.FirstName != "Grace" || m.School == nil || *m.School != "Georgia Tech" {
		t.Errorf("end %s, member = %+v", end, m)
	}
	rows := history(t, pool, m.ID)
	if len(rows) != 1 || rows[0].Action != "joined" || !rows[0].StartDate.Equal(now) {
		t.Errorf("history = %+v", rows)
	}
}

// No credit for the gap, and no term that is already partly spent.
func TestJoinRestartsALapsedMembershipToday(t *testing.T) {
	t.Parallel()
	for name, lapsed := range map[string]time.Time{"a month ago": now.Add(-30 * day), "this instant": now} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			pool, q := newDB(t)
			existing(t, pool, "u1", lapsed, 3, nil)

			end := join(t, pool, false)

			year := now.AddDate(1, 0, 0)
			m, _ := memberRow(t, q, "u1")
			if !end.Equal(year) || !m.MembershipEndDate.Equal(year) || m.RenewalCount != 4 || m.MemberType != "continuous" || !m.MembershipStartDate.Equal(lapsed.Add(-365*day)) {
				t.Errorf("end %s, member = %+v", end, m)
			}
			rows := history(t, pool, m.ID)
			if len(rows) != 1 || rows[0].Action != "renewed" || !rows[0].StartDate.Equal(now) || !rows[0].EndDate.Equal(year) {
				t.Errorf("history = %+v", rows)
			}
		})
	}
}

// Measuring from today would mean renewing early silently costs what was left.
func TestJoinExtendsATermInItsLastThirtyDays(t *testing.T) {
	t.Parallel()
	for name, left := range map[string]time.Duration{"one day left": day, "thirty days left": 30 * day} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			pool, q := newDB(t)
			held := now.Add(left)
			existing(t, pool, "u1", held, 1, nil)

			end := join(t, pool, false)

			want := held.AddDate(1, 0, 0)
			m, _ := memberRow(t, q, "u1")
			if !end.Equal(want) || !m.MembershipEndDate.Equal(want) || m.RenewalCount != 2 || m.MemberType != "continuous" {
				t.Errorf("end %s, member = %+v", end, m)
			}
			rows := history(t, pool, m.ID)
			if len(rows) != 1 || rows[0].Action != "renewed" || !rows[0].StartDate.Equal(held) || !rows[0].EndDate.Equal(want) {
				t.Errorf("history = %+v", rows)
			}
		})
	}
}

// Otherwise every extra click would stack another year.
func TestJoinChangesNothingWithMoreThanThirtyDaysLeft(t *testing.T) {
	t.Parallel()
	pool, q := newDB(t)
	held := now.Add(30*day + time.Millisecond)
	existing(t, pool, "u1", held, 1, nil)
	before, _ := memberRow(t, q, "u1")

	end := join(t, pool, false)

	after, _ := memberRow(t, q, "u1")
	if !end.Equal(held) || !after.MembershipEndDate.Equal(held) || after.RenewalCount != 1 || !after.UpdatedAt.Equal(before.UpdatedAt) {
		t.Errorf("end %s, member = %+v", end, after)
	}
	if rows := history(t, pool, after.ID); len(rows) != 0 {
		t.Errorf("history = %+v", rows)
	}
}

func TestJoinRefusesAMembershipStaffEnded(t *testing.T) {
	t.Parallel()
	for name, held := range map[string]time.Time{"ended": now.Add(-day), "switched off with time left": now.Add(100 * day)} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			pool, q := newDB(t)
			existing(t, pool, "u1", held, 1, nil)
			exec(t, pool, `UPDATE member SET is_active = false`)

			_, err := membership.Join(t.Context(), pool, "u1", true, now)
			if !errors.Is(err, membership.ErrEnded) {
				t.Fatalf("err = %v, want ErrEnded", err)
			}
			m, _ := memberRow(t, q, "u1")
			if m.IsActive || !m.MembershipEndDate.Equal(held) || m.RenewalCount != 1 || m.BootcampTerm != nil || len(history(t, pool, m.ID)) != 0 {
				t.Errorf("member = %+v", m)
			}
		})
	}
}

func TestConcurrentFirstJoinsWriteOneMemberAndOneHistoryRow(t *testing.T) {
	t.Parallel()
	pool, q := newDB(t)
	user(t, pool, "u1", "u1@example.test")
	concurrently(t, 6, func() {
		if end, err := membership.Join(t.Context(), pool, "u1", true, now); err != nil || !end.Equal(now.AddDate(1, 0, 0)) {
			t.Errorf("end %s, %v", end, err)
		}
	})
	m, _ := memberRow(t, q, "u1")
	if m.RenewalCount != 0 || !inBootcamp(m, membership.CurrentTerm(now)) || len(history(t, pool, m.ID)) != 1 {
		t.Errorf("member = %+v, history = %+v", m, history(t, pool, m.ID))
	}
}

func TestConcurrentRenewalsAddOneYear(t *testing.T) {
	t.Parallel()
	pool, q := newDB(t)
	held := now.Add(10 * day)
	existing(t, pool, "u1", held, 0, nil)
	concurrently(t, 6, func() {
		if _, err := membership.Join(t.Context(), pool, "u1", false, now); err != nil {
			t.Error(err)
		}
	})
	m, _ := memberRow(t, q, "u1")
	if !m.MembershipEndDate.Equal(held.AddDate(1, 0, 0)) || m.RenewalCount != 1 || len(history(t, pool, m.ID)) != 1 {
		t.Errorf("member = %+v", m)
	}
}

func TestJoinAddsTheBootcampWhenAsked(t *testing.T) {
	t.Parallel()
	old := "1999-fall"
	for name, setup := range map[string]func(t *testing.T, pool *pgxpool.Pool){
		"a new member":                func(t *testing.T, pool *pgxpool.Pool) { user(t, pool, "u1", "u1@example.test") },
		"a lapsed member":             func(t *testing.T, pool *pgxpool.Pool) { existing(t, pool, "u1", now.Add(-day), 1, &old) },
		"a member renewing":           func(t *testing.T, pool *pgxpool.Pool) { existing(t, pool, "u1", now.Add(day), 1, nil) },
		"a running member left as is": func(t *testing.T, pool *pgxpool.Pool) { existing(t, pool, "u1", now.Add(200*day), 1, &old) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			pool, q := newDB(t)
			setup(t, pool)
			join(t, pool, true)
			if m, _ := memberRow(t, q, "u1"); !inBootcamp(m, membership.CurrentTerm(now)) {
				t.Errorf("member = %+v", m)
			}
		})
	}
}

func TestJoinWithoutTheBootcampNeverRemovesIt(t *testing.T) {
	t.Parallel()
	this, old := membership.CurrentTerm(now), "1999-fall"
	for name, c := range map[string]struct {
		left time.Duration
		term string
	}{
		"running, this semester": {200 * day, this},
		"renewing":               {day, this},
		"lapsed":                 {-day, old},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			pool, q := newDB(t)
			existing(t, pool, "u1", now.Add(c.left), 1, &c.term)
			join(t, pool, false)
			if m, _ := memberRow(t, q, "u1"); !inBootcamp(m, c.term) {
				t.Errorf("member = %+v", m)
			}
		})
	}
}

func setBootcamp(t *testing.T, pool *pgxpool.Pool, enrolled bool) error {
	t.Helper()
	term, err := membership.SetBootcamp(t.Context(), pool, "u1", enrolled, now)
	if err == nil && term != membership.CurrentTerm(now) {
		t.Errorf("term = %q", term)
	}
	return err
}

func TestSetBootcampAddsAndRemovesThisSemesterOnceHoweverOftenItIsCalled(t *testing.T) {
	t.Parallel()
	pool, q := newDB(t)
	held := now.Add(100 * day)
	existing(t, pool, "u1", held, 1, nil)

	var first dbq.Member
	for i := range 2 {
		if err := setBootcamp(t, pool, true); err != nil {
			t.Fatal(err)
		}
		m, _ := memberRow(t, q, "u1")
		if !inBootcamp(m, membership.CurrentTerm(now)) {
			t.Fatalf("member = %+v", m)
		}
		if i == 0 {
			first = m
		} else if !m.UpdatedAt.Equal(first.UpdatedAt) {
			t.Error("the repeat wrote")
		}
	}
	for range 2 {
		if err := setBootcamp(t, pool, false); err != nil {
			t.Fatal(err)
		}
		if m, _ := memberRow(t, q, "u1"); m.BootcampMember || m.BootcampTerm != nil {
			t.Fatalf("member = %+v", m)
		}
	}
	// The year is not the bootcamp's to move.
	m, _ := memberRow(t, q, "u1")
	if !m.MembershipEndDate.Equal(held) || m.RenewalCount != 1 || len(history(t, pool, m.ID)) != 0 {
		t.Errorf("member = %+v", m)
	}
}

func TestSetBootcampRefusesWithoutARunningMembership(t *testing.T) {
	t.Parallel()
	for name, setup := range map[string]func(t *testing.T, pool *pgxpool.Pool){
		"no member row": func(t *testing.T, pool *pgxpool.Pool) { user(t, pool, "u1", "u1@example.test") },
		"a profile": func(t *testing.T, pool *pgxpool.Pool) {
			user(t, pool, "u1", "u1@example.test")
			exec(t, pool, `INSERT INTO member (user_id, first_name, last_name, is_active, membership_start_date) VALUES ('u1', 'f', 'l', false, now())`)
		},
		"lapsed": func(t *testing.T, pool *pgxpool.Pool) { existing(t, pool, "u1", now.Add(-day), 1, nil) },
		"ended by staff": func(t *testing.T, pool *pgxpool.Pool) {
			existing(t, pool, "u1", now.Add(day), 1, nil)
			exec(t, pool, `UPDATE member SET is_active = false`)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			pool, q := newDB(t)
			setup(t, pool)
			if err := setBootcamp(t, pool, true); !errors.Is(err, membership.ErrNotActive) {
				t.Errorf("adding: %v, want ErrNotActive", err)
			}
			if m, _ := memberRow(t, q, "u1"); m.BootcampMember || m.BootcampTerm != nil {
				t.Errorf("member = %+v", m)
			}
			// Taking off what is not there is nothing to refuse.
			if err := setBootcamp(t, pool, false); err != nil {
				t.Errorf("removing: %v", err)
			}
		})
	}
}

func TestSetBootcampOffLeavesAnEarlierSemesterAlone(t *testing.T) {
	t.Parallel()
	pool, q := newDB(t)
	old := "1999-fall"
	existing(t, pool, "u1", now.Add(100*day), 1, &old)
	if err := setBootcamp(t, pool, false); err != nil {
		t.Fatal(err)
	}
	if m, _ := memberRow(t, q, "u1"); !inBootcamp(m, old) {
		t.Errorf("member = %+v", m)
	}
}

// Spring replays the fall before, so whoever added that fall keeps it: stamping
// spring over it would close the weeks still to open.
func TestSpringLeavesTheFallJustBeforeInPlace(t *testing.T) {
	t.Parallel()
	pool, q := newDB(t)
	spring := time.Date(2027, time.February, 1, 15, 0, 0, 0, time.UTC)
	fall := "2026-fall"
	existing(t, pool, "u1", spring.Add(day), 1, &fall)

	if _, err := membership.SetBootcamp(t.Context(), pool, "u1", true, spring); !errors.Is(err, membership.ErrHasEveryWeek) {
		t.Errorf("adding: %v, want ErrHasEveryWeek", err)
	}
	// A join that asks for the bootcamp still renews.
	if end, err := membership.Join(t.Context(), pool, "u1", true, spring); err != nil || !end.Equal(spring.Add(day).AddDate(1, 0, 0)) {
		t.Errorf("joining: %v, %v", end, err)
	}
	if _, err := membership.SetBootcamp(t.Context(), pool, "u1", false, spring); err != nil {
		t.Errorf("removing: %v", err)
	}
	if m, _ := memberRow(t, q, "u1"); !inBootcamp(m, fall) {
		t.Errorf("member = %+v", m)
	}

	// The fall before that one holds none of these weeks.
	older := "2025-fall"
	existing(t, pool, "u2", spring.Add(100*day), 1, &older)
	if _, err := membership.SetBootcamp(t.Context(), pool, "u2", true, spring); err != nil {
		t.Fatal(err)
	}
	if m, _ := memberRow(t, q, "u2"); !inBootcamp(m, "2027-spring") {
		t.Errorf("member = %+v", m)
	}
}

func concurrently(t *testing.T, n int, f func()) {
	t.Helper()
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			f()
		})
	}
	wg.Wait()
}
