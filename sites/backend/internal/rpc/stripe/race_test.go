// ports: packages/api/src/.internal-tests/stripe-payments.test.ts ("grants nothing when a concurrent call linked it first"), packages/api/src/.internal-tests/stripe-payments.test.ts (the claim that carries the read into the write)
package stripe_test

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	rpcstripe "github.com/DataScience-GT/query/sites/backend/internal/rpc/stripe"
)

// A race is a write that lands between a read and the write that depends on it.
// pgx calls the tracer after every statement, so a test can land its own write right
// after the read it wants to beat, on a connection of the unwatched pool.
type afterRead struct {
	match string
	fire  func()
	once  sync.Once
}

type sqlKey struct{}

func (a *afterRead) TraceQueryStart(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	return context.WithValue(ctx, sqlKey{}, d.SQL)
}

func (a *afterRead) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryEndData) {
	if sql, _ := ctx.Value(sqlKey{}).(string); strings.Contains(sql, a.match) {
		a.once.Do(a.fire)
	}
}

// racing is a pool on the rig's database that runs fire once, right after the first
// statement that contains match has been answered.
func (r *rig) racing(t *testing.T, match string, fire func()) *pgxpool.Pool {
	t.Helper()
	cfg, err := pgxpool.ParseConfig(r.dbURL)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.Tracer = &afterRead{match: match, fire: fire}
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// Two deliveries of one settlement both read "unpaid", and an unconditional update let
// both of them grant. The one that did not change the row grants nothing.
func TestSettlingGrantsNothingWhenAnotherDeliveryFlippedTheRowFirst(t *testing.T) {
	t.Parallel()
	w := newHook(t)
	w.user(t, "u1", "u1@example.test", "User u1")
	w.exec(t, `INSERT INTO stripe_payment (stripe_session_id, customer_email, payment_status, linked_user_id, linked_at) VALUES ('cs_1', 'a@example.test', 'unpaid', 'u1', now())`)
	// The other delivery settles the row and grants, between this one's read and write.
	pool := w.racing(t, "FROM stripe_payment WHERE stripe_session_id", func() {
		w.exec(t, `UPDATE stripe_payment SET payment_status = 'paid' WHERE stripe_session_id = 'cs_1'`)
		w.exec(t, `INSERT INTO member (user_id, first_name, last_name, membership_start_date, membership_end_date, renewal_count) VALUES ('u1', 'A', 'B', now(), now() + interval '1 year', 0)`)
	})
	h := rpcstripe.NewWebhook(pool, w.cfg, nil)

	body := event(settled, sess("cs_1", "paid", 2500, nil))
	if got := serve(h, body, sign(body, hookSecret)); got.Status != 200 || got.Body != `{"received":true}` {
		t.Fatalf("answer = %+v", got)
	}
	if m, ok := w.member(t, "u1"); !ok || m.RenewalCount != 0 {
		t.Errorf("member = %+v, %v: the second delivery granted too", m, ok)
	}
	if n := w.count(t, `SELECT count(*)::int FROM membership_history`); n != 0 {
		t.Errorf("history rows = %d", n)
	}
}

// The link is the claim: a call that loses it must not grant a second year.
func TestConfirmGrantsNothingWhenAConcurrentCallLinkedThePaymentFirst(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "u1", "u1@example.test", "Buzz Member")
	r.user(t, "u2", "u2@example.test", "Other Person")
	r.stripe.setIntent("pi_live_1", "succeeded", 2500, map[string]string{"userId": "u1", "type": "membership"}, nil)
	id := r.payment(t, "pi_live_1", "u1@example.test", 2500, nil)
	r.exec(t, `UPDATE stripe_payment SET stripe_payment_intent_id = 'pi_live_1' WHERE id = $1`, id)
	pool := r.racing(t, "WHERE stripe_payment_intent_id = $1", func() {
		r.exec(t, `UPDATE stripe_payment SET linked_user_id = 'u2' WHERE id = $1`, id)
	})
	r.serve(t, pool)

	res, err := r.as("u1").ConfirmMembershipAfterPayment(t.Context(), confirmReq("pi_live_1"))
	if err != nil || !res.Msg.Success {
		t.Fatalf("confirm = %v, %v", res, err)
	}
	if _, ok := r.member(t, "u1"); ok {
		t.Error("a membership was granted")
	}
	if r.linkedTo(t, id) != "u2" {
		t.Errorf("linked to %q", r.linkedTo(t, id))
	}
}

func TestAttemptAutoLinkGrantsNothingWhenAnotherCallClaimedThePaymentFirst(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "u1", "u1@example.test", "User u1")
	r.user(t, "u2", "u2@example.test", "User u2")
	id := r.payment(t, "p1", "u1@example.test", 2500, nil)
	pool := r.racing(t, "WHERE customer_email = $1 AND linked_user_id IS NULL", func() {
		r.exec(t, `UPDATE stripe_payment SET linked_user_id = 'u2' WHERE id = $1`, id)
	})
	r.serve(t, pool)

	res, err := r.as("u1").AttemptAutoLink(t.Context(), autoReq())
	if err != nil || res.Msg.Success {
		t.Fatalf("auto link = %v, %v", res, err)
	}
	if _, ok := r.member(t, "u1"); ok {
		t.Error("a membership was granted")
	}
	if n := r.count(t, `SELECT count(*)::int FROM user_account_link`); n != 0 {
		t.Errorf("links = %d", n)
	}
}

func TestReconcileGrantsNothingWhenAnotherCallClaimedTheRecordedPaymentFirst(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "u1", "member@gatech.edu", "Buzz Member")
	r.user(t, "u2", "other@gatech.edu", "Other Person")
	r.stripe.setIntent("pi_half", "succeeded", 2500, map[string]string{"type": "membership", "userId": "u1"}, nil)
	id := r.payment(t, "half", "member@gatech.edu", 2500, nil)
	r.exec(t, `UPDATE stripe_payment SET stripe_payment_intent_id = 'pi_half' WHERE id = $1`, id)
	pool := r.racing(t, "stripe_payment_intent_id = ANY", func() {
		r.exec(t, `UPDATE stripe_payment SET linked_user_id = 'u2' WHERE id = $1`, id)
	})
	r.serve(t, pool)

	res, err := r.as("u1").ReconcileMyPayments(t.Context(), reconcileReq())
	if err != nil || res.Msg.Recovered != 0 {
		t.Fatalf("reconcile = %v, %v", res, err)
	}
	if _, ok := r.member(t, "u1"); ok {
		t.Error("a membership was granted")
	}
}

// The webhook records the intent between the confirm call's read and its insert: the
// confirm call must answer success, not surface the unique violation as a 500.
func TestConfirmLosesAnInsertRaceToTheWebhookQuietly(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "u1", "u1@example.test", "Buzz Member")
	r.stripe.setIntent("pi_live_1", "succeeded", 2500, map[string]string{"userId": "u1", "type": "membership"}, nil)
	pool := r.racing(t, "WHERE stripe_payment_intent_id = $1", func() {
		// What the webhook writes: the row and the grant.
		r.exec(t, `INSERT INTO stripe_payment (stripe_session_id, stripe_payment_intent_id, customer_email, payment_status, linked_user_id) VALUES ('pi_pi_live_1', 'pi_live_1', 'u1@example.test', 'paid', 'u1')`)
		r.exec(t, `INSERT INTO member (user_id, first_name, last_name, membership_start_date, membership_end_date, renewal_count) VALUES ('u1', 'A', 'B', now(), now() + interval '1 year', 0)`)
	})
	r.serve(t, pool)

	res, err := r.as("u1").ConfirmMembershipAfterPayment(t.Context(), confirmReq("pi_live_1"))
	if err != nil || !res.Msg.Success {
		t.Fatalf("confirm = %v, %v", res, err)
	}
	if m, _ := r.member(t, "u1"); m.RenewalCount != 0 {
		t.Errorf("member = %+v: the confirm call granted too", m)
	}
}
