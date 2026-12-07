// ports: packages/db/src/services/membership.test.ts (resolveCurrentHackathonId, createOrUpdateMembership), packages/api/src/.internal-tests/payment-claims.db.test.ts (the sign-in claim and concurrent grants)
package membership_test

import (
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	"github.com/DataScience-GT/query/sites/backend/internal/membership"
	"github.com/DataScience-GT/query/sites/backend/internal/testdb"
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
		// next year's edition it became "current" for the whole platform: every paying
		// member read as lapsed and Stripe grants landed against an edition nobody had
		// announced.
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
	rows, err := q.MemberForUpdate(t.Context(), userID)
	if err != nil {
		return dbq.Member{}, false
	}
	return rows, true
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
func existing(t *testing.T, pool *pgxpool.Pool, userID string, end time.Time, renewals int, bootcamp bool, term *string) {
	t.Helper()
	user(t, pool, userID, userID+"@example.test")
	exec(t, pool, `INSERT INTO member (user_id, first_name, last_name, membership_start_date, membership_end_date, renewal_count, bootcamp_member, bootcamp_term)
		VALUES ($1, 'Ada', 'Lovelace', $2, $3, $4, $5, $6)`, userID, end.Add(-365*day), end, renewals, bootcamp, term)
}

func grant(t *testing.T, pool *pgxpool.Pool, g membership.Grant) {
	t.Helper()
	g.UserID, g.FirstName, g.LastName = "u1", "Ada", "Lovelace"
	if err := membership.CreateOrUpdateMembership(t.Context(), pool, g, now); err != nil {
		t.Fatal(err)
	}
}

func TestGrantGivesABrandNewMemberAYearFromToday(t *testing.T) {
	t.Parallel()
	pool, q := newDB(t)
	user(t, pool, "u1", "u1@example.test")
	grant(t, pool, membership.Grant{})
	m, ok := memberRow(t, q, "u1")
	if !ok || m.MembershipEndDate == nil || !m.MembershipEndDate.Equal(now.AddDate(1, 0, 0)) || m.RenewalCount != 0 || m.MemberType != "new" || !m.IsActive {
		t.Errorf("member = %+v", m)
	}
}

// membership_history is the only record of which years somebody was a member now
// that the member row is not scoped to an edition.
func TestGrantRecordsAJoinedHistoryRowForANewMember(t *testing.T) {
	t.Parallel()
	pool, q := newDB(t)
	user(t, pool, "u1", "u1@example.test")
	grant(t, pool, membership.Grant{})
	m, _ := memberRow(t, q, "u1")
	rows := history(t, pool, m.ID)
	if len(rows) != 1 || rows[0].Action != "joined" || rows[0].EndDate == nil || !rows[0].EndDate.Equal(now.AddDate(1, 0, 0)) || !rows[0].StartDate.Equal(now) {
		t.Errorf("history = %+v", rows)
	}
}

func TestGrantRecordsARenewedHistoryRowSpanningTheNewTerm(t *testing.T) {
	t.Parallel()
	pool, q := newDB(t)
	end := now.Add(100 * day)
	existing(t, pool, "u1", end, 1, false, nil)
	grant(t, pool, membership.Grant{})
	m, _ := memberRow(t, q, "u1")
	rows := history(t, pool, m.ID)
	// The renewal overwrites the end date in place, so the history row is what
	// preserves where the new term started.
	if len(rows) != 1 || rows[0].Action != "renewed" || !rows[0].StartDate.Equal(end) || rows[0].EndDate == nil || !rows[0].EndDate.Equal(end.AddDate(1, 0, 0)) {
		t.Errorf("history = %+v", rows)
	}
}

// Renewal is a paid year, so paying while still covered pushes the end date out
// from where the term already ended. Measuring from today would mean renewing a
// month early silently costs that month.
func TestGrantExtendsFromTheExistingEndDateWhenRenewingEarly(t *testing.T) {
	t.Parallel()
	pool, q := newDB(t)
	end := now.Add(100 * day)
	existing(t, pool, "u1", end, 1, false, nil)
	grant(t, pool, membership.Grant{})
	m, _ := memberRow(t, q, "u1")
	if !m.MembershipEndDate.Equal(end.AddDate(1, 0, 0)) || m.RenewalCount != 2 || m.MemberType != "continuous" {
		t.Errorf("member = %+v", m)
	}
	// The 100 remaining days survived the renewal.
	if !m.MembershipEndDate.After(now.Add(460 * day)) {
		t.Errorf("ends %s", m.MembershipEndDate)
	}
}

func TestGrantEndsASemesterMembershipWithTheSemesterNotAYearLater(t *testing.T) {
	t.Parallel()
	pool, q := newDB(t)
	user(t, pool, "u1", "u1@example.test")
	grant(t, pool, membership.Grant{Plan: membership.Semester})
	m, _ := memberRow(t, q, "u1")
	// $15 must not buy the same term $25 does.
	if !m.MembershipEndDate.Equal(membership.SemesterEndDate(now)) || !m.MembershipEndDate.Before(now.Add(365*day)) {
		t.Errorf("ends %s", m.MembershipEndDate)
	}
}

// Renewing a semester early lands on the next semester's end. Reusing the
// current one would take $15 and add nothing at all.
func TestGrantExtendsASemesterRenewalToTheFollowingSemester(t *testing.T) {
	t.Parallel()
	pool, q := newDB(t)
	end := membership.SemesterEndDate(now)
	existing(t, pool, "u1", end, 0, false, nil)
	grant(t, pool, membership.Grant{Plan: membership.Semester})
	m, _ := memberRow(t, q, "u1")
	if !m.MembershipEndDate.After(end) || !m.MembershipEndDate.Equal(membership.SemesterEndDate(end)) {
		t.Errorf("ends %s", m.MembershipEndDate)
	}
}

func TestGrantStampsTheTermABootcampPurchaseBuysInto(t *testing.T) {
	t.Parallel()
	pool, q := newDB(t)
	user(t, pool, "u1", "u1@example.test")
	grant(t, pool, membership.Grant{BootcampMember: true})
	m, _ := memberRow(t, q, "u1")
	if !m.BootcampMember || m.BootcampTerm == nil || *m.BootcampTerm != membership.CurrentTerm(now) {
		t.Errorf("member = %+v", m)
	}
}

func TestGrantLeavesTheTermNullForAMembershipBoughtWithoutTheBootcamp(t *testing.T) {
	t.Parallel()
	pool, q := newDB(t)
	user(t, pool, "u1", "u1@example.test")
	grant(t, pool, membership.Grant{})
	if m, _ := memberRow(t, q, "u1"); m.BootcampTerm != nil || m.BootcampMember {
		t.Errorf("member = %+v", m)
	}
}

// Renewing the year must not silently re-buy the semester.
func TestGrantDoesNotMoveTheBootcampTermOnAPlainRenewal(t *testing.T) {
	t.Parallel()
	pool, q := newDB(t)
	old := "1999-fall"
	existing(t, pool, "u1", now.Add(10*day), 1, true, &old)
	grant(t, pool, membership.Grant{})
	if m, _ := memberRow(t, q, "u1"); !m.BootcampMember || m.BootcampTerm == nil || *m.BootcampTerm != old {
		t.Errorf("member = %+v", m)
	}
}

func TestGrantMovesTheTermForwardWhenTheBootcampIsBoughtAgain(t *testing.T) {
	t.Parallel()
	pool, q := newDB(t)
	old := "1999-fall"
	existing(t, pool, "u1", now.Add(10*day), 1, true, &old)
	grant(t, pool, membership.Grant{BootcampMember: true})
	if m, _ := memberRow(t, q, "u1"); m.BootcampTerm == nil || *m.BootcampTerm != membership.CurrentTerm(now) {
		t.Errorf("member = %+v", m)
	}
}

// Guards a paid add-on being read as a bought year by any grant path.
func TestGrantStampsTheTermWithoutExtendingTheYearForAnAddOnPurchase(t *testing.T) {
	t.Parallel()
	pool, q := newDB(t)
	end := now.Add(100 * day)
	existing(t, pool, "u1", end, 2, false, nil)
	grant(t, pool, membership.Grant{BootcampMember: true, AddOnOnly: true})
	m, _ := memberRow(t, q, "u1")
	if !m.BootcampMember || m.BootcampTerm == nil || *m.BootcampTerm != membership.CurrentTerm(now) {
		t.Errorf("member = %+v", m)
	}
	// The three things a renewal would have moved, and must not have.
	if !m.MembershipEndDate.Equal(end) || m.RenewalCount != 2 || len(history(t, pool, m.ID)) != 0 {
		t.Errorf("the add-on moved the year: %+v", m)
	}
}

// Nothing to stamp, and minting a year for $10 would be the worse failure.
func TestGrantGrantsNothingWhenAnAddOnPaymentFindsNoMembership(t *testing.T) {
	t.Parallel()
	pool, q := newDB(t)
	user(t, pool, "u1", "u1@example.test")
	grant(t, pool, membership.Grant{BootcampMember: true, AddOnOnly: true})
	if _, ok := memberRow(t, q, "u1"); ok {
		t.Error("an add-on payment created a member")
	}
}

func TestGrantRestartsFromTodayWhenTheMembershipAlreadyLapsed(t *testing.T) {
	t.Parallel()
	pool, q := newDB(t)
	existing(t, pool, "u1", now.Add(-30*day), 3, false, nil)
	grant(t, pool, membership.Grant{})
	// A year from now, not a year from the date it lapsed: no credit for the gap,
	// and no term that is already partly spent.
	if m, _ := memberRow(t, q, "u1"); !m.MembershipEndDate.Equal(now.AddDate(1, 0, 0)) || m.RenewalCount != 4 {
		t.Errorf("member = %+v", m)
	}
}

// ports: none, new in the Go backend (phone_number is `opts.phoneNumber || current.phoneNumber`)
func TestGrantKeepsThePhoneNumberUnlessANewOneComesWithIt(t *testing.T) {
	t.Parallel()
	pool, q := newDB(t)
	existing(t, pool, "u1", now.Add(10*day), 0, false, nil)
	exec(t, pool, `UPDATE member SET phone_number = '555-0100'`)
	empty, fresh := "", "555-0199"
	for _, c := range []struct {
		phone *string
		want  string
	}{{nil, "555-0100"}, {&empty, "555-0100"}, {&fresh, "555-0199"}} {
		grant(t, pool, membership.Grant{PhoneNumber: c.phone})
		if m, _ := memberRow(t, q, "u1"); m.PhoneNumber == nil || *m.PhoneNumber != c.want {
			t.Errorf("phone = %v, want %s", m.PhoneNumber, c.want)
		}
	}
}

func TestConcurrentGrantsToANewMemberBothCount(t *testing.T) {
	t.Parallel()
	pool, q := newDB(t)
	user(t, pool, "u1", "u1@example.test")
	concurrently(t, 2, func() { grant(t, pool, membership.Grant{}) })
	m, _ := memberRow(t, q, "u1")
	// Two paid years from today, not one.
	if m.RenewalCount != 1 || !m.MembershipEndDate.Equal(now.AddDate(2, 0, 0)) {
		t.Errorf("member = %+v", m)
	}
}

func TestConcurrentGrantsToAMemberExtendFromTheLockedRow(t *testing.T) {
	t.Parallel()
	pool, q := newDB(t)
	user(t, pool, "u1", "u1@example.test")
	grant(t, pool, membership.Grant{})
	before, _ := memberRow(t, q, "u1")
	concurrently(t, 3, func() { grant(t, pool, membership.Grant{}) })
	after, _ := memberRow(t, q, "u1")
	if after.RenewalCount != before.RenewalCount+3 || !after.MembershipEndDate.Equal(before.MembershipEndDate.AddDate(3, 0, 0)) {
		t.Errorf("before %+v, after %+v", before, after)
	}
}

func concurrently(t *testing.T, n int, f func()) {
	t.Helper()
	var wg sync.WaitGroup
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			f()
		}()
	}
	wg.Wait()
}
