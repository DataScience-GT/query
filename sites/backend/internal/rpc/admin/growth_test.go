// ports: none, new in the Go backend (the TypeScript computed this inline in admin.growth)
package admin

import (
	"slices"
	"testing"
	"time"

	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
)

func instant(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

func member(joined string, mutate ...func(*dbq.AdminGrowthMembersRow)) dbq.AdminGrowthMembersRow {
	m := dbq.AdminGrowthMembersRow{CreatedAt: instant(joined), IsActive: true}
	for _, f := range mutate {
		f(&m)
	}
	return m
}

func bootcamp(term string) func(*dbq.AdminGrowthMembersRow) {
	return func(m *dbq.AdminGrowthMembersRow) { m.BootcampMember, m.BootcampTerm = true, &term }
}

func TestGrowthBucketsByUTCMonthAndCarriesEveryoneBeforeTheWindow(t *testing.T) {
	t.Parallel()
	now := instant("2026-12-11T15:00:00Z")
	end := instant("2027-06-01T00:00:00Z")
	over := instant("2026-01-01T00:00:00Z")
	rows := []dbq.AdminGrowthMembersRow{
		// Before the window: no bar, but in the running totals.
		member("2025-12-31T23:59:59Z", bootcamp("2025-fall")),
		member("2020-05-01T00:00:00Z"),
		// UTC, not New York: this instant is still the 31st of December there.
		member("2026-01-01T00:00:00Z", func(m *dbq.AdminGrowthMembersRow) { m.MembershipEndDate = &end }),
		// A month is bucketed whole, so one later than now still has its bar.
		member("2026-12-31T23:00:00Z"),
		member("2026-12-11T14:00:00Z", bootcamp("2026-fall"), func(m *dbq.AdminGrowthMembersRow) { m.MembershipEndDate = &end }),
		member("2026-12-02T00:00:00Z", bootcamp("2026-spring"), func(m *dbq.AdminGrowthMembersRow) { m.IsActive = false; m.MembershipEndDate = &end }),
		member("2026-12-03T00:00:00Z", bootcamp("2026-fall"), func(m *dbq.AdminGrowthMembersRow) { m.MembershipEndDate = &over }),
		// An empty term is none, as in TypeScript.
		member("2026-06-15T12:00:00Z", func(m *dbq.AdminGrowthMembersRow) { m.BootcampTerm = new("") }),
	}

	got := growth(rows, now)
	if len(got.Months) != 12 || got.Months[0].Month != "2026-01" || got.Months[11].Month != "2026-12" {
		t.Fatalf("window: %v", got.Months)
	}
	jan, jun, dec := got.Months[0], got.Months[5], got.Months[11]
	// Two joined before the window, one of them in the bootcamp.
	if jan.Joined != 1 || jan.Members != 3 || jan.BootcampMembers != 1 || jan.JoinedBootcamp != 0 {
		t.Errorf("January: %v", jan)
	}
	if jun.Joined != 1 || jun.Members != 4 {
		t.Errorf("June: %v", jun)
	}
	if dec.Joined != 4 || dec.JoinedBootcamp != 3 || dec.Members != 8 || dec.BootcampMembers != 4 {
		t.Errorf("December: %v", dec)
	}

	// Chronological, not the order they came: fall sorts after spring of the same year.
	var terms []string
	for _, e := range got.Terms {
		terms = append(terms, e.Term)
	}
	if !slices.Equal(terms, []string{"2025-fall", "2026-spring", "2026-fall"}) || got.Terms[2].Enrolled != 2 {
		t.Errorf("terms: %v", got.Terms)
	}
	// Active needs the switch on and an end date after now.
	if tot := got.Totals; tot.Members != 8 || tot.ActiveMembers != 2 || tot.BootcampAllTime != 4 || tot.BootcampThisTerm != 2 || tot.CurrentTerm != "2026-fall" {
		t.Errorf("totals: %v", tot)
	}
}

func TestGrowthWindowCrossesTheYear(t *testing.T) {
	t.Parallel()
	got := growth(nil, instant("2026-02-01T00:00:00Z"))
	if got.Months[0].Month != "2025-03" || got.Months[11].Month != "2026-02" || len(got.Terms) != 0 || got.Totals.Members != 0 || got.Totals.CurrentTerm != "2026-spring" {
		t.Errorf("got %v", got)
	}
}
