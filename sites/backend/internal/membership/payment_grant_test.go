// ports: none, new in the Go backend (one grant per payment, add-on only while the year runs)
package membership_test

import (
	"sync"
	"testing"

	"github.com/DataScience-GT/query/sites/backend/internal/membership"
)

func TestAPaymentGrantsOnceHoweverManyPathsRace(t *testing.T) {
	t.Parallel()
	pool, q := newDB(t)
	user(t, pool, "u1", "u1@example.test")
	id := payment(t, pool, "once", "u1@example.test", 2500, nil)
	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() {
			g := membership.Grant{UserID: "u1", FirstName: "Ada", LastName: "Lovelace", PaymentID: id}
			if err := membership.CreateOrUpdateMembership(t.Context(), pool, g, now); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	m, ok := memberRow(t, q, "u1")
	if !ok || m.RenewalCount != 0 || len(history(t, pool, m.ID)) != 1 {
		t.Errorf("member = %+v, %v", m, ok)
	}
}

// The $10 price is set while the year runs; paid after it lapsed, it buys no term.
func TestAnAddOnPaidAfterTheYearLapsedStampsNothing(t *testing.T) {
	t.Parallel()
	pool, q := newDB(t)
	existing(t, pool, "u1", now.Add(-day), 1, false, nil)
	grant(t, pool, membership.Grant{BootcampMember: true, AddOnOnly: true})
	if m, _ := memberRow(t, q, "u1"); m.BootcampTerm != nil || m.BootcampMember {
		t.Errorf("member = %+v", m)
	}
}

// A no-op add-on must not use up the payment's claim: it stays visible to reconcile.
func TestALapsedAddOnLeavesThePaymentUnclaimed(t *testing.T) {
	t.Parallel()
	pool, _ := newDB(t)
	existing(t, pool, "u1", now.Add(-day), 1, false, nil)
	id := payment(t, pool, "lapsed", "u1@example.test", 1000, nil)
	grant(t, pool, membership.Grant{BootcampMember: true, AddOnOnly: true, PaymentID: id})
	var n int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM payment_grant`).Scan(&n); err != nil || n != 0 {
		t.Errorf("claims = %d, %v", n, err)
	}
	// A running membership does claim it.
	existing(t, pool, "u2", now.Add(day), 1, false, nil)
	id2 := payment(t, pool, "running", "u2@example.test", 1000, nil)
	if err := membership.CreateOrUpdateMembership(t.Context(), pool, membership.Grant{UserID: "u2", BootcampMember: true, AddOnOnly: true, PaymentID: id2}, now); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM payment_grant`).Scan(&n); err != nil || n != 1 {
		t.Errorf("claims = %d, %v", n, err)
	}
}
