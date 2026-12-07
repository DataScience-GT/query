// ports: packages/api/src/services/points.test.ts (ledgerTotals)
// ports: packages/api/src/.internal-tests/store-sale.db.test.ts (the balance a scan shows)
package points_test

import (
	"slices"
	"testing"
	"time"

	"github.com/DataScience-GT/query/sites/backend/internal/points"
	"github.com/DataScience-GT/query/sites/backend/internal/testdb"
)

func TestReadBalance(t *testing.T) {
	k := newKit(t)
	hackathon := k.hackathon()
	ada, _ := k.participant(hackathon, "checked_in", "Ada", "Lovelace")
	event := k.event(hackathon, "Lunch", "meal", noon, time.Hour, 100)

	t.Run("is nothing for someone with no rows, and for someone who does not exist", func(t *testing.T) {
		if got, err := points.ReadBalance(t.Context(), k.pool, ada); err != nil || got != (points.Balance{}) {
			t.Errorf("got %+v, %v", got, err)
		}
		if got, err := points.ReadBalance(t.Context(), k.pool, "00000000-0000-4000-8000-000000000001"); err != nil || got != (points.Balance{}) {
			t.Errorf("got %+v, %v", got, err)
		}
	})
	t.Run("shows the earned balance after a staff grant", func(t *testing.T) {
		// ports: store-sale "shows the earned balance after a scan"
		k.adjust(hackathon, ada, 100)
		if got, _ := points.ReadBalance(t.Context(), k.pool, ada); got != (points.Balance{Earned: 100, Available: 100}) {
			t.Errorf("got %+v", got)
		}
	})
	t.Run("adds attendance, adjustments of either sign and unvoided purchases", func(t *testing.T) {
		k.attended(event, ada, ptr(20), noon)
		k.adjust(hackathon, ada, -30)
		k.purchase(hackathon, &ada, 40, false)
		k.purchase(hackathon, &ada, 500, true)
		got, err := points.ReadBalance(t.Context(), k.pool, ada)
		if want := (points.Balance{Earned: 90, Spent: 40, Available: 50}); err != nil || got != want {
			t.Errorf("got %+v, %v, want %+v", got, err, want)
		}
	})
}

func TestBalancesFor(t *testing.T) {
	k := newKit(t)
	hackathon, other := k.hackathon(), k.hackathon()
	ada, _ := k.participant(hackathon, "checked_in", "Ada", "Lovelace")
	bo, _ := k.participant(hackathon, "checked_in", "Bo", "Burnham")
	cy, _ := k.participant(hackathon, "approved", "Cy", "Young")
	away, _ := k.participant(other, "checked_in", "Al", "Away")
	event := k.event(hackathon, "Lunch", "meal", noon, time.Hour, 10)
	k.attended(event, ada, ptr(10), noon)
	k.attended(event, bo, nil, noon) // a null award predates points
	k.adjust(hackathon, ada, 5)
	k.adjust(hackathon, bo, -3)
	k.purchase(hackathon, &ada, 4, false)
	k.purchase(hackathon, &ada, 9, true)
	k.purchase(hackathon, nil, 7, false) // outlives a deleted registration
	k.adjust(other, away, 50)

	t.Run("is everyone in the edition, and no one in another", func(t *testing.T) {
		got, err := points.BalancesFor(t.Context(), k.pool, hackathon, nil)
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]points.Balance{ada: {Earned: 15, Spent: 4, Available: 11}, bo: {Earned: -3}}
		if len(got) != len(want) || got[ada] != want[ada] || got[bo] != want[bo] {
			t.Errorf("got %+v, want %+v", got, want)
		}
		if got[cy] != (points.Balance{}) || got[away] != (points.Balance{}) {
			t.Error("someone with no rows, or in another edition, has something")
		}
	})
	t.Run("is the listed people only", func(t *testing.T) {
		got, err := points.BalancesFor(t.Context(), k.pool, hackathon, []string{bo, cy})
		if err != nil || len(got) != 1 || got[bo].Earned != -3 {
			t.Errorf("got %+v, %v", got, err)
		}
	})
	t.Run("is nobody for an empty list", func(t *testing.T) {
		got, err := points.BalancesFor(t.Context(), k.pool, hackathon, []string{})
		if err != nil || len(got) != 0 {
			t.Errorf("got %+v, %v", got, err)
		}
	})
	t.Run("reads in one round trip however many people there are", func(t *testing.T) {
		ctx, trips := testdb.CountQueries(t.Context())
		if _, err := points.BalancesFor(ctx, k.pool, hackathon, nil); err != nil {
			t.Fatal(err)
		}
		if got := trips(); got != 1 {
			t.Errorf("%d round trips", got)
		}
	})
}

func TestRankedLeaderboard(t *testing.T) {
	k := newKit(t)
	hackathon := k.hackathon()
	ada, _ := k.participant(hackathon, "checked_in", "Ada", "Lovelace")
	bo, _ := k.participant(hackathon, "checked_in", "Bo", "Adams")
	cy, _ := k.participant(hackathon, "checked_in", "Cy", "Young")
	late, _ := k.participant(hackathon, "approved", "Late", "Comer")
	for id, pts := range map[string]int{ada: 30, bo: 30, cy: 50, late: 99} {
		k.adjust(hackathon, id, pts)
	}
	got, err := points.RankedLeaderboard(t.Context(), k.pool, hackathon)
	if err != nil {
		t.Fatal(err)
	}
	var order []string
	var ranks []int
	for _, r := range got {
		order, ranks = append(order, r.ID), append(ranks, r.Rank)
	}
	// Only the checked-in; ties broken by last name, and sharing a rank.
	if !slices.Equal(order, []string{cy, bo, ada}) || !slices.Equal(ranks, []int{1, 2, 2}) {
		t.Errorf("order %v ranks %v", order, ranks)
	}
	if got[0].Name != (points.Name{First: "Cy", Last: "Young"}) || got[0].Email == "" || got[0].UserID == "" || got[0].Balance.Earned != 50 {
		t.Errorf("got %+v", got[0])
	}
}

func TestReadLedger(t *testing.T) {
	k := newKit(t)
	hackathon := k.hackathon()
	ada, _ := k.participant(hackathon, "checked_in", "Ada", "Lovelace")
	event := k.event(hackathon, "Lunch", "meal", noon, time.Hour, 10)
	other := k.event(hackathon, "Dinner", "meal", noon.Add(5*time.Hour), time.Hour, 10)
	k.attended(event, ada, ptr(10), noon)
	k.attended(other, ada, nil, noon.Add(5*time.Hour))
	k.adjust(hackathon, ada, 25)
	k.adjust(hackathon, ada, -10)
	k.purchase(hackathon, &ada, 12, false)
	k.purchase(hackathon, &ada, 100, true)

	got, err := points.ReadLedger(t.Context(), k.pool, ada)
	if err != nil {
		t.Fatal(err)
	}
	// counts a null award as zero and skips voided purchases
	if want := (points.Balance{Earned: 25, Spent: 12, Available: 13}); got.Balance != want {
		t.Errorf("got %+v, want %+v", got.Balance, want)
	}
	if len(got.Attendance) != 2 || len(got.Adjustments) != 2 || len(got.Purchases) != 2 {
		t.Errorf("rows: %d, %d, %d", len(got.Attendance), len(got.Adjustments), len(got.Purchases))
	}
	// Newest first.
	if got.Attendance[0].EventName != "Dinner" || got.Attendance[1].EventName != "Lunch" {
		t.Errorf("attendance order: %s, %s", got.Attendance[0].EventName, got.Attendance[1].EventName)
	}

	t.Run("is all zeros for an empty ledger", func(t *testing.T) {
		empty, _ := k.participant(hackathon, "approved", "No", "Rows")
		got, err := points.ReadLedger(t.Context(), k.pool, empty)
		if err != nil || got.Balance != (points.Balance{}) || len(got.Attendance)+len(got.Adjustments)+len(got.Purchases) != 0 {
			t.Errorf("got %+v, %v", got, err)
		}
	})
}

func TestSearchParticipants(t *testing.T) {
	k := newKit(t)
	hackathon, other := k.hackathon(), k.hackathon()
	ada, _ := k.participant(hackathon, "approved", "Ada", "Lovelace")
	adam, _ := k.participant(hackathon, "checked_in", "Adam", "Smith")
	k.participant(hackathon, "pending", "Adan", "Pending")
	k.participant(hackathon, "rejected", "Adal", "Rejected")
	k.participant(other, "approved", "Adar", "Elsewhere")
	// Registered with no names: found by the account's name, listed by it.
	nameless := queryOne[string](k, `INSERT INTO hackathon_participant (hackathon_id, user_id, registration_status) VALUES ($1, $2, 'approved') RETURNING id`, hackathon, k.user("zz"))
	pct := queryOne[string](k, `INSERT INTO hackathon_participant (hackathon_id, user_id, registration_status, first_name) VALUES ($1, $2, 'approved', '100%_sure') RETURNING id`, hackathon, k.user("pct"))

	search := func(query string, limit int32) []points.Match {
		t.Helper()
		got, err := points.SearchParticipants(t.Context(), k.pool, hackathon, query, limit)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	ids := func(ms []points.Match) []string {
		var out []string
		for _, m := range ms {
			out = append(out, m.ID)
		}
		return out
	}

	t.Run("offers accepted participants of the edition only, ordered by name", func(t *testing.T) {
		got := search("ada", 10)
		if !slices.Equal(ids(got), []string{ada, adam}) {
			t.Errorf("got %v", ids(got))
		}
		if got[0].Name != "Ada Lovelace" || got[0].RegistrationStatus != "approved" || got[1].RegistrationStatus != "checked_in" || got[0].Email == "" {
			t.Errorf("got %+v", got)
		}
	})
	t.Run("matches the whole name, the account name and the email", func(t *testing.T) {
		if got := search("ada lovelace", 10); !slices.Equal(ids(got), []string{ada}) {
			t.Errorf("by full name: %v", ids(got))
		}
		if got := search("User zz", 10); !slices.Equal(ids(got), []string{nameless}) || got[0].Name != "User zz" {
			t.Errorf("by account name: %+v", got)
		}
		if got := search("@EXAMPLE.test", 10); len(got) != 4 {
			t.Errorf("by email: %d", len(got))
		}
	})
	t.Run("treats a % or _ as itself", func(t *testing.T) {
		if got := search("%", 10); !slices.Equal(ids(got), []string{pct}) {
			t.Errorf("%%: %v", ids(got))
		}
		if got := search("0%_s", 10); !slices.Equal(ids(got), []string{pct}) {
			t.Errorf("0%%_s: %v", ids(got))
		}
		if got := search("_", 10); !slices.Equal(ids(got), []string{pct}) {
			t.Errorf("_: %v", ids(got))
		}
	})
	t.Run("offers nothing for a blank query, and stops at the limit", func(t *testing.T) {
		if got := search("    ", 10); len(got) != 0 {
			t.Errorf("got %v", got)
		}
		if got := search("ad", 1); len(got) != 1 {
			t.Errorf("got %d", len(got))
		}
	})
}
