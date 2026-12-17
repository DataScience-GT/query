// ports: packages/api/src/.internal-tests/payment-claims.db.test.ts (the sign-in hook, amount-checked claims)
package membership_test

import (
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	"github.com/DataScience-GT/query/apps/api/internal/membership"
)

//go:fix inline
func str(s string) *string { return new(s) }

// payment inserts a paid, unlinked payment and returns its id.
func payment(t *testing.T, pool *pgxpool.Pool, tag, email string, amount int, metadata *string) string {
	t.Helper()
	var id string
	err := pool.QueryRow(t.Context(), `INSERT INTO stripe_payment (stripe_session_id, customer_email, customer_name, amount_total, currency, payment_status, metadata)
		VALUES ($1, $2, 'Ada Lovelace', $3, 'usd', 'paid', $4) RETURNING id`, "session-"+tag, email, amount, metadata).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func linkedTo(t *testing.T, q *dbq.Queries, pool *pgxpool.Pool, paymentID string) *string {
	t.Helper()
	var linked *string
	if err := pool.QueryRow(t.Context(), `SELECT linked_user_id FROM stripe_payment WHERE id = $1`, paymentID).Scan(&linked); err != nil {
		t.Fatal(err)
	}
	return linked
}

func link(t *testing.T, pool *pgxpool.Pool, userID, email string, name *string) membership.LinkOutcome {
	t.Helper()
	out, err := membership.LinkPaidPaymentByVerifiedEmail(t.Context(), pool, userID, email, name, now)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// A payment link or an odd Dashboard charge is skipped rather than linked, so it
// can neither be granted as a year nor use up the account's one link.
func TestLinkGrantsNothingForAnAmountThatBuysNothing(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name     string
		amount   int
		metadata *string
	}{
		{"one dollar, no metadata", 100, nil},
		{"one dollar, empty object", 100, new("{}")},
		{"ten dollars stamped annual", 1000, new(`{"plan":"annual"}`)},
		{"fifteen dollars stamped annual", 1500, new(`{"plan":"annual"}`)},
		{"twenty-five dollars stamped semester", 2500, new(`{"plan":"semester"}`)},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			pool, q := newDB(t)
			user(t, pool, "u1", "u1@example.test")
			paid := payment(t, pool, "p1", "u1@example.test", c.amount, c.metadata)
			if out := link(t, pool, "u1", "u1@example.test", nil); out.Linked || out.Reason != "no-payment" {
				t.Errorf("outcome = %+v", out)
			}
			if linkedTo(t, q, pool, paid) != nil {
				t.Error("the payment was linked")
			}
			if _, ok := memberRow(t, q, "u1"); ok {
				t.Error("a member was created")
			}
		})
	}
}

func TestLinkSkipsAJunkPaymentAndClaimsTheRealOne(t *testing.T) {
	t.Parallel()
	pool, q := newDB(t)
	user(t, pool, "u1", "u1@example.test")
	junk := payment(t, pool, "junk", "u1@example.test", 100, nil)
	real := payment(t, pool, "real", "u1@example.test", 2500, nil)
	out := link(t, pool, "u1", "u1@example.test", nil)
	if out != (membership.LinkOutcome{Linked: true, PaymentID: real}) {
		t.Errorf("outcome = %+v, want the real payment %s", out, real)
	}
	if linkedTo(t, q, pool, junk) != nil {
		t.Error("the junk payment was linked")
	}
	if m, ok := memberRow(t, q, "u1"); !ok || !m.IsActive {
		t.Errorf("member = %+v", m)
	}
}

func TestLinkStillGrantsAnExactAnnualPriceWithNoMetadata(t *testing.T) {
	t.Parallel()
	pool, q := newDB(t)
	user(t, pool, "u1", "u1@example.test")
	payment(t, pool, "exact", "u1@example.test", 2500, nil)
	link(t, pool, "u1", "u1@example.test", nil)
	if m, _ := memberRow(t, q, "u1"); m.MembershipEndDate == nil || !m.MembershipEndDate.After(now.Add(360*day)) {
		t.Errorf("member = %+v", m)
	}
}

// ports: none, new in the Go backend
func TestLinkRefusesWhatItCannotClaim(t *testing.T) {
	t.Parallel()
	pool, q := newDB(t)
	user(t, pool, "u1", "u1@example.test")
	user(t, pool, "u2", "u2@example.test")
	paid := payment(t, pool, "p1", "u1@example.test", 2500, nil)

	if out := link(t, pool, "u1", "", nil); out.Linked || out.Reason != "no-email" {
		t.Errorf("no email: %+v", out)
	}
	// Someone else's address finds nothing: the claim is by the account's own email.
	if out := link(t, pool, "u2", "u2@example.test", nil); out.Linked || out.Reason != "no-payment" {
		t.Errorf("another account: %+v", out)
	}
	if out := link(t, pool, "u1", "u1@example.test", nil); !out.Linked || out.PaymentID != paid {
		t.Errorf("the payer: %+v", out)
	}
	// Every sign-in asks again: a second ask does nothing, and grants nothing.
	if out := link(t, pool, "u1", "u1@example.test", nil); out.Linked || out.Reason != "already-linked" {
		t.Errorf("second ask: %+v", out)
	}
	if m, _ := memberRow(t, q, "u1"); m.RenewalCount != 0 {
		t.Errorf("the second ask renewed: %+v", m)
	}
}

// ports: none, new in the Go backend
func TestLinkMatchesTheEmailWithoutRegardToCaseAndNamesTheMemberFromTheAccount(t *testing.T) {
	t.Parallel()
	pool, q := newDB(t)
	user(t, pool, "u1", "Grace.Hopper@Example.test")
	user(t, pool, "u2", "u2@example.test")
	payment(t, pool, "p1", "grace.hopper@example.test", 2500, nil)
	payment(t, pool, "p2", "u2@example.test", 2500, nil)

	out := link(t, pool, "u1", " Grace.Hopper@Example.test ", new("Grace Brewster Murray Hopper"))
	if !out.Linked {
		t.Fatalf("outcome = %+v", out)
	}
	if m, _ := memberRow(t, q, "u1"); m.FirstName != "Grace" || m.LastName != "Brewster Murray Hopper" {
		t.Errorf("named %s %s", m.FirstName, m.LastName)
	}
	// An account with no name takes the payer's.
	link(t, pool, "u2", "u2@example.test", nil)
	if m, _ := memberRow(t, q, "u2"); m.FirstName != "Ada" || m.LastName != "Lovelace" {
		t.Errorf("named %s %s", m.FirstName, m.LastName)
	}
}

// ports: none, new in the Go backend
func TestLinkOfABootcampAddOnStampsTheTermAndNeverMintsAYear(t *testing.T) {
	t.Parallel()
	pool, q := newDB(t)
	user(t, pool, "u1", "u1@example.test")
	payment(t, pool, "addon", "u1@example.test", 1000, new(`{"type":"bootcamp_addon"}`))
	if out := link(t, pool, "u1", "u1@example.test", nil); !out.Linked {
		t.Fatalf("outcome = %+v", out)
	}
	if _, ok := memberRow(t, q, "u1"); ok {
		t.Error("a $10 add-on minted a membership")
	}
}
