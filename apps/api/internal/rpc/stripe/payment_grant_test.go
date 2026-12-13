// ports: none, new in the Go backend (one grant per payment, whichever path races)
package stripe_test

import (
	"sync"
	"testing"
)

// Once reconcile has granted a payment, the marker stops any later path from
// granting it again, even where the history check would have let it through.
func TestAGrantedPaymentIsNotGrantedAgainByReconcile(t *testing.T) {
	t.Parallel()
	s := newStranded(t, nil)
	if n := s.reconcile(t); n != 1 {
		t.Fatalf("recovered = %d", n)
	}
	s.r.exec(t, `DELETE FROM membership_history WHERE member_id = $1`, s.memberID)
	s.reconcile(t)
	if m, _ := s.r.member(t, "u1"); m.RenewalCount != 2 {
		t.Errorf("renewals = %d, want the one grant", m.RenewalCount)
	}
}

// With no member row there is nothing to lock: tabs racing on a linked payment must
// still grant it once.
func TestReconcileFromTwoTabsWithNoMemberRowGrantsOnce(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "u1", "member@gatech.edu", "Buzz Member")
	r.stripe.setIntent("pi_first", "succeeded", 2500, map[string]string{"type": "membership", "userId": "u1"}, nil)
	id := r.payment(t, "first", "member@gatech.edu", 2500, nil)
	r.exec(t, `UPDATE stripe_payment SET stripe_payment_intent_id = 'pi_first', linked_user_id = 'u1', created_at = $2 WHERE id = $1`, id, paidAt)
	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() {
			if _, err := r.as("u1").ReconcileMyPayments(t.Context(), reconcileReq()); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if m, ok := r.member(t, "u1"); !ok || m.RenewalCount != 0 {
		t.Errorf("member = %+v, %v: more than one term for one payment", m, ok)
	}
	if n := r.count(t, `SELECT count(*)::int FROM membership_history`); n != 1 {
		t.Errorf("history rows = %d", n)
	}
}
