// ports: packages/api/src/.internal-tests/stripe-payments.test.ts (recovering a payment whose membership grant failed)
package stripe_test

import (
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/metrics"
	rpcstripe "github.com/DataScience-GT/query/apps/api/internal/rpc/stripe"
)

func reconcileReq() *connect.Request[queryv1.StripeServiceReconcileMyPaymentsRequest] {
	return connect.NewRequest(&queryv1.StripeServiceReconcileMyPaymentsRequest{})
}

var paidAt = time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)

// stranded is the state the webhook leaves when its grant throws: Stripe took
// $25, a payment row is linked to the user, and the membership may or may not have
// followed.
type stranded struct {
	r         *rig
	paymentID string
	memberID  string
}

// newStranded gives u1 an existing member row (the profile) and the stranded
// payment. history, when given, is when the member's newest grant was written.
func newStranded(t *testing.T, history *time.Time) stranded {
	t.Helper()
	r := newRig(t)
	r.user(t, "u1", "member@gatech.edu", "Buzz Member")
	r.stripe.setIntent("pi_stranded", "succeeded", 2500, map[string]string{"type": "membership", "userId": "u1"}, nil)
	id := r.payment(t, "stranded", "member@gatech.edu", 2500, nil)
	r.exec(t, `UPDATE stripe_payment SET stripe_payment_intent_id = 'pi_stranded', linked_user_id = 'u1', created_at = $2 WHERE id = $1`, id, paidAt)
	var memberID string
	err := r.pool.QueryRow(t.Context(), `INSERT INTO member (user_id, first_name, last_name, is_active, membership_start_date, membership_end_date, renewal_count)
		VALUES ('u1', 'Buzz', 'Member', true, $1, $2, 1) RETURNING id`, paidAt.Add(-400*day), paidAt.Add(-30*day)).Scan(&memberID)
	if err != nil {
		t.Fatal(err)
	}
	if history != nil {
		r.exec(t, `INSERT INTO membership_history (member_id, action, start_date, end_date, created_at) VALUES ($1, 'renewed', $2, $3, $4)`, memberID, *history, *history, *history)
	}
	return stranded{r: r, paymentID: id, memberID: memberID}
}

func (s stranded) reconcile(t *testing.T) int32 {
	t.Helper()
	res, err := s.r.as("u1").ReconcileMyPayments(t.Context(), reconcileReq())
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg.Recovered
}

func (s stranded) histories(t *testing.T) int {
	return s.r.count(t, `SELECT count(*)::int FROM membership_history WHERE member_id = $1`, s.memberID)
}

// The webhook records the payment first and grants the membership after, so a grant
// that throws leaves a payment row linked to the user with no membership behind it.
// Every recovery path once skipped already-linked payments, which made that state
// permanent: charged customer, payment on file, nothing ever retrying.
func TestReconcileGrantsAPaymentNoHistoryRowCovers(t *testing.T) {
	t.Parallel()
	s := newStranded(t, nil)
	if n := s.reconcile(t); n != 1 {
		t.Fatalf("recovered = %d", n)
	}
	// A member row already exists (the profile), so the term is written as a renewal:
	// what matters is that a history row records the grant at all.
	if n := s.histories(t); n != 1 {
		t.Errorf("history rows = %d", n)
	}
	if m, _ := s.r.member(t, "u1"); m.RenewalCount != 2 {
		t.Errorf("member = %+v", m)
	}
}

// The other half of the rule: a membership granted a year ago and since lapsed must
// NOT be silently renewed off that old payment. The history row is what distinguishes
// "never honoured" from "honoured and expired".
func TestReconcileLeavesAnAlreadyHonouredPaymentAlone(t *testing.T) {
	t.Parallel()
	after := paidAt.Add(time.Minute)
	s := newStranded(t, &after)
	if n := s.reconcile(t); n != 0 {
		t.Errorf("recovered = %d", n)
	}
	if n := s.histories(t); n != 1 {
		t.Errorf("history rows = %d", n)
	}
	if m, _ := s.r.member(t, "u1"); m.RenewalCount != 1 {
		t.Errorf("member = %+v", m)
	}
}

// A grant predating the charge honours nothing: that is last year's.
func TestReconcileRecoversWhenTheNewestGrantPredatesThePayment(t *testing.T) {
	t.Parallel()
	before := paidAt.Add(-365 * day)
	s := newStranded(t, &before)
	if n := s.reconcile(t); n != 1 {
		t.Errorf("recovered = %d", n)
	}
	if n := s.histories(t); n != 2 {
		t.Errorf("history rows = %d", n)
	}
}

// A JavaScript Date holds milliseconds, so a grant written a few microseconds before
// the payment in the same millisecond was "at or after" it there.
func TestReconcileComparesTheTwoInstantsInWholeMilliseconds(t *testing.T) {
	t.Parallel()
	same := time.Date(2026, 3, 1, 12, 0, 0, 123_100_000, time.UTC)
	s := newStranded(t, &same)
	s.r.exec(t, `UPDATE stripe_payment SET created_at = $2 WHERE id = $1`, s.paymentID, time.Date(2026, 3, 1, 12, 0, 0, 123_456_000, time.UTC))
	if n := s.reconcile(t); n != 0 {
		t.Errorf("recovered = %d", n)
	}
}

// Two tabs of one portal load reconcile together: the loser sees the winner's history
// row and stops instead of adding a second year.
func TestReconcileFromTwoTabsGrantsOnce(t *testing.T) {
	t.Parallel()
	s := newStranded(t, nil)
	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() {
			if _, err := s.r.as("u1").ReconcileMyPayments(t.Context(), reconcileReq()); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if m, _ := s.r.member(t, "u1"); m.RenewalCount != 2 {
		t.Errorf("renewals = %d, want one more than the 1 it had", m.RenewalCount)
	}
	if n := s.histories(t); n != 1 {
		t.Errorf("history rows = %d", n)
	}
}

func TestReconcileRecordsAndGrantsAnIntentItNeverSaw(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "u1", "member@gatech.edu", "Buzz Member")
	r.stripe.setIntent("pi_lost", "succeeded", 3500, map[string]string{"type": "membership", "userId": "u1", "bootcamp": "true", "plan": "annual"},
		map[string]any{"receipt_email": "Receipt@Example.test", "customer": map[string]any{"id": "cus_1"}})

	res, err := r.as("u1").ReconcileMyPayments(t.Context(), reconcileReq())
	if err != nil || res.Msg.Recovered != 1 {
		t.Fatalf("reconcile = %v, %v", res, err)
	}
	var session, email, customer, linked string
	var amount int
	err = r.pool.QueryRow(t.Context(), `SELECT stripe_session_id, customer_email, stripe_customer_id, linked_user_id, amount_total FROM stripe_payment`).Scan(&session, &email, &customer, &linked, &amount)
	if err != nil || session != "pi_pi_lost" || email != "receipt@example.test" || customer != "cus_1" || linked != "u1" || amount != 3500 {
		t.Errorf("row = %q %q %q %q %d, %v", session, email, customer, linked, amount, err)
	}
	if m, ok := r.member(t, "u1"); !ok || !m.IsActive || !m.BootcampMember {
		t.Errorf("member = %+v, %v", m, ok)
	}
	// Keyed on the intent, so it is safe on every load.
	res, err = r.as("u1").ReconcileMyPayments(t.Context(), reconcileReq())
	if err != nil || res.Msg.Recovered != 0 {
		t.Errorf("a second run = %v, %v", res, err)
	}
	if n := r.payments(t); n != 1 {
		t.Errorf("payments = %d", n)
	}
}

// A row that exists but was never linked is the half-finished state reconcile is
// there to repair: treating "row exists" as "done" would strand it.
func TestReconcileClaimsARecordedPaymentNobodyLinked(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "u1", "member@gatech.edu", "Buzz Member")
	r.stripe.setIntent("pi_half", "succeeded", 2500, map[string]string{"type": "membership", "userId": "u1"}, nil)
	id := r.payment(t, "half", "member@gatech.edu", 2500, nil)
	r.exec(t, `UPDATE stripe_payment SET stripe_payment_intent_id = 'pi_half' WHERE id = $1`, id)

	res, err := r.as("u1").ReconcileMyPayments(t.Context(), reconcileReq())
	if err != nil || res.Msg.Recovered != 1 {
		t.Fatalf("reconcile = %v, %v", res, err)
	}
	if r.linkedTo(t, id) != "u1" {
		t.Error("the payment was not linked")
	}
	if m, ok := r.member(t, "u1"); !ok || !m.IsActive {
		t.Errorf("member = %+v, %v", m, ok)
	}
	if n := r.payments(t); n != 1 {
		t.Errorf("payments = %d", n)
	}
}

func TestReconcileLeavesSomebodyElsesPaymentAlone(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "u1", "member@gatech.edu", "Buzz Member")
	r.user(t, "u2", "other@gatech.edu", "Other Person")
	r.stripe.setIntent("pi_theirs", "succeeded", 2500, map[string]string{"type": "membership", "userId": "u1"}, nil)
	id := r.payment(t, "theirs", "other@gatech.edu", 2500, nil)
	r.exec(t, `UPDATE stripe_payment SET stripe_payment_intent_id = 'pi_theirs', linked_user_id = 'u2' WHERE id = $1`, id)

	res, err := r.as("u1").ReconcileMyPayments(t.Context(), reconcileReq())
	if err != nil || res.Msg.Recovered != 0 {
		t.Fatalf("reconcile = %v, %v", res, err)
	}
	if r.linkedTo(t, id) != "u2" {
		t.Error("the payment moved")
	}
	if _, ok := r.member(t, "u1"); ok {
		t.Error("a membership was granted")
	}
}

// Same ceiling the webhook applies, so the two paths cannot disagree about which
// charges are memberships. The fake serves every succeeded intent, so what is left
// out is left out by the filter.
func TestReconcileOnlyRecoversMembershipIntentsOfTheCaller(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "u1", "member@gatech.edu", "Buzz Member")
	r.stripe.setIntent("pi_donation", "succeeded", 2500, map[string]string{"type": "donation", "userId": "u1"}, nil)
	r.stripe.setIntent("pi_someone", "succeeded", 2500, map[string]string{"type": "membership", "userId": "u2"}, nil)
	r.stripe.setIntent("pi_big", "succeeded", 1_000_000, map[string]string{"type": "membership", "userId": "u1"}, nil)
	r.stripe.setIntent("pi_addon", "succeeded", 1000, map[string]string{"type": "bootcamp_addon", "userId": "u1"}, nil)
	r.stripe.setIntent("pi_open", "requires_payment_method", 2500, map[string]string{"type": "membership", "userId": "u1"}, nil)

	res, err := r.as("u1").ReconcileMyPayments(t.Context(), reconcileReq())
	if err != nil || res.Msg.Recovered != 0 {
		t.Fatalf("reconcile = %v, %v", res, err)
	}
	if r.payments(t) != 0 {
		t.Error("a payment was recorded")
	}
	// The search itself is scoped to the caller and to what succeeded.
	seen := r.stripe.seen()
	if len(seen) != 1 || seen[0].Path != "/v1/payment_intents/search" {
		t.Fatalf("requests = %+v", seen)
	}
	if want := [2]string{"query", "metadata['userId']:'u1' AND status:'succeeded'"}; seen[0].Form[1] != want {
		t.Errorf("query = %v, want %v", seen[0].Form[1], want)
	}
}

// A failed backstop must not break the page that called it.
func TestReconcileAnswersNothingWhenStripeCannotBeAsked(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "u1", "member@gatech.edu", "Buzz Member")
	r.stripe.setIntent("pi_lost", "succeeded", 2500, map[string]string{"type": "membership", "userId": "u1"}, nil)
	r.stripe.searchStatus = 500
	res, err := r.as("u1").ReconcileMyPayments(t.Context(), reconcileReq())
	if err != nil || res.Msg.Recovered != 0 {
		t.Errorf("search down: %v, %v", res, err)
	}

	r = newRig(t, func(c *rpcstripe.Config) { c.Client, c.SecretKey = nil, "" })
	r.user(t, "u1", "member@gatech.edu", "Buzz Member")
	res, err = r.as("u1").ReconcileMyPayments(t.Context(), reconcileReq())
	if err != nil || res.Msg.Recovered != 0 {
		t.Errorf("no key: %v, %v", res, err)
	}
}

func TestReconcileCountsWhatItRecovered(t *testing.T) {
	// Not parallel: it checks the exact change in a process-wide counter that
	// other payment tests also move.
	// Not parallel: the counters are the process's, and a parallel test would move them.
	r := newRig(t)
	r.user(t, "u1", "member@gatech.edu", "Buzz Member")
	r.stripe.setIntent("pi_lost", "succeeded", 2500, map[string]string{"type": "membership", "userId": "u1"}, nil)
	recovered, grants := counter(metrics.PaymentsRecovered), counter(metrics.MembershipGrants.WithLabelValues("reconcile", "unknown"))
	if _, err := r.as("u1").ReconcileMyPayments(t.Context(), reconcileReq()); err != nil {
		t.Fatal(err)
	}
	if got := counter(metrics.PaymentsRecovered) - recovered; got != 1 {
		t.Errorf("recovered counter moved by %v", got)
	}
	if got := counter(metrics.MembershipGrants.WithLabelValues("reconcile", "unknown")) - grants; got != 1 {
		t.Errorf("grants counter moved by %v", got)
	}
}
