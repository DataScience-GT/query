// ports: apps/web/lib/stripe-webhook-settle.test.ts, packages/api/src/.internal-tests/resilience.test.ts (webhook ordering and retries idempotency)
package stripe_test

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	stripego "github.com/stripe/stripe-go/v87"

	"github.com/DataScience-GT/query/apps/api/internal/cache"
	"github.com/DataScience-GT/query/apps/api/internal/metrics"
	rpcstripe "github.com/DataScience-GT/query/apps/api/internal/rpc/stripe"
)

const hookSecret = "whsec_test"

// hook is the webhook over a fresh database, beside the service that shares it.
type hook struct {
	*rig
	h *rpcstripe.Webhook
}

func newHook(t *testing.T, opts ...func(*rpcstripe.Config)) *hook {
	t.Helper()
	r := newRig(t, opts...)
	return &hook{rig: r, h: rpcstripe.NewWebhook(r.pool, r.cfg, nil)}
}

// sign is the Stripe-Signature header for body, made now.
func sign(body, secret string) string {
	now := time.Now()
	return fmt.Sprintf("t=%d,v1=%s", now.Unix(), hex.EncodeToString(stripego.ComputeSignature(now, []byte(body), secret)))
}

type answer struct {
	Status int
	Body   string
	Type   string
}

func serve(h http.Handler, body, header string) answer {
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/webhooks/stripe", strings.NewReader(body))
	if header != "" {
		req.Header.Set("Stripe-Signature", header)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return answer{rec.Code, strings.TrimSpace(rec.Body.String()), rec.Header().Get("Content-Type")}
}

// deliver sends body signed with the endpoint secret.
func (w *hook) deliver(body string) answer { return serve(w.h, body, sign(body, hookSecret)) }

func (w *hook) ok(t *testing.T, body string) {
	t.Helper()
	if got := w.deliver(body); got.Status != 200 || got.Body != `{"received":true}` || got.Type != "application/json" {
		t.Errorf("answer = %+v", got)
	}
}

// event is a Stripe event as stripe-node would have parsed it, in an API version
// that is not the SDK's: the check must not care.
func event(typ string, object map[string]any) string {
	b, _ := json.Marshal(map[string]any{"id": "evt_1", "object": "event", "api_version": "2020-08-27", "type": typ, "data": map[string]any{"object": object}})
	return string(b)
}

// sess is a Checkout Session of the portal's: its metadata names the plan and the
// buyer.
func sess(id, status string, amount int, more map[string]any) map[string]any {
	s := map[string]any{
		"id": id, "object": "checkout.session", "payment_status": status, "amount_total": amount, "currency": "usd",
		"customer": "cus_1", "payment_intent": "pi_1",
		"customer_details": map[string]any{"email": "Buyer@Example.test", "name": "Ada Lovelace", "phone": "+14045550100"},
		"metadata":         map[string]any{"userId": "u1", "bootcamp": "false", "plan": "annual"},
	}
	for k, v := range more {
		s[k] = v
	}
	return s
}

const (
	completed = "checkout.session.completed"
	settled   = "checkout.session.async_payment_succeeded"
)

type paymentRow struct {
	Status                          string
	Linked, Customer, Intent, Email string
	Amount                          int
	Metadata                        string
}

func (w *hook) paymentBySession(t *testing.T, session string) (p paymentRow, ok bool) {
	t.Helper()
	var linked, customer, intent, meta *string
	var amount *int
	err := w.pool.QueryRow(t.Context(), `SELECT payment_status, linked_user_id, stripe_customer_id, stripe_payment_intent_id, customer_email, amount_total, metadata
		FROM stripe_payment WHERE stripe_session_id = $1`, session).Scan(&p.Status, &linked, &customer, &intent, &p.Email, &amount, &meta)
	if err != nil {
		return paymentRow{}, false
	}
	deref := func(s *string) string {
		if s == nil {
			return ""
		}
		return *s
	}
	p.Linked, p.Customer, p.Intent, p.Metadata = deref(linked), deref(customer), deref(intent), deref(meta)
	if amount != nil {
		p.Amount = *amount
	}
	return p, true
}

// A signed checkout.session.completed creates the payment row and grants the
// membership once, and the same event again changes nothing.
func TestSignedCheckoutCompletedRecordsThePaymentAndGrantsOnce(t *testing.T) {
	t.Parallel()
	w := newHook(t)
	w.user(t, "u1", "u1@example.test", "User u1")
	body := event(completed, sess("cs_1", "paid", 2500, nil))

	w.ok(t, body)
	p, ok := w.paymentBySession(t, "cs_1")
	if !ok || p.Status != "paid" || p.Linked != "u1" || p.Customer != "cus_1" || p.Intent != "pi_1" || p.Email != "buyer@example.test" || p.Amount != 2500 {
		t.Errorf("payment = %+v, %v", p, ok)
	}
	var meta map[string]string
	if err := json.Unmarshal([]byte(p.Metadata), &meta); err != nil || meta["plan"] != "annual" || meta["userId"] != "u1" {
		t.Errorf("metadata = %q, %v", p.Metadata, err)
	}
	m, ok := w.member(t, "u1")
	if !ok || !m.IsActive || m.RenewalCount != 0 || m.FirstName != "Ada" || m.LastName != "Lovelace" || m.EndDate == nil || !m.EndDate.After(time.Now().Add(360*day)) {
		t.Errorf("member = %+v, %v", m, ok)
	}
	var phone string
	if err := w.pool.QueryRow(t.Context(), `SELECT phone_number FROM member WHERE user_id = 'u1'`).Scan(&phone); err != nil || phone != "+14045550100" {
		t.Errorf("phone = %q, %v", phone, err)
	}

	// Stripe repeats events: the same one again is a 200 and nothing else.
	w.ok(t, body)
	w.ok(t, body)
	if n := w.payments(t); n != 1 {
		t.Errorf("payments = %d", n)
	}
	if m, _ := w.member(t, "u1"); m.RenewalCount != 0 {
		t.Errorf("a repeat granted again: %+v", m)
	}
}

// ports: resilience.test.ts "should prevent processing duplicate webhook event IDs",
// which simulated its own handler; this is the real one, with deliveries at once.
func TestTheSameEventDeliveredTogetherIsRecordedAndGrantedOnce(t *testing.T) {
	t.Parallel()
	w := newHook(t)
	w.user(t, "u1", "u1@example.test", "User u1")
	body := event(completed, sess("cs_1", "paid", 2500, nil))
	header := sign(body, hookSecret)

	var wg sync.WaitGroup
	statuses := make([]int, 8)
	for i := range statuses {
		wg.Go(func() { statuses[i] = serve(w.h, body, header).Status })
	}
	wg.Wait()
	// One delivery inserts the row. A delivery that read before it landed hits the
	// unique and answers 500, so Stripe retries into the row; none answers anything else.
	for _, s := range statuses {
		if s != 200 && s != 500 {
			t.Errorf("statuses = %v", statuses)
		}
	}
	w.ok(t, body)
	if n := w.payments(t); n != 1 {
		t.Errorf("payments = %d", n)
	}
	if m, ok := w.member(t, "u1"); !ok || m.RenewalCount != 0 {
		t.Errorf("member = %+v, %v: granted more than once", m, ok)
	}
	if n := w.count(t, `SELECT count(*)::int FROM membership_history`); n != 1 {
		t.Errorf("history rows = %d", n)
	}
}

func TestBadSignaturesAreRefused(t *testing.T) {
	t.Parallel()
	w := newHook(t)
	w.user(t, "u1", "u1@example.test", "User u1")
	body := event(completed, sess("cs_1", "paid", 2500, nil))
	stale := time.Now().Add(-10 * time.Minute)
	for _, c := range []struct {
		name, body, header string
		status             int
		want               string
	}{
		{"no header", body, "", 400, `{"error":"Missing signature"}`},
		{"a header that is not one", body, "garbage", 400, `{"error":"Invalid signature"}`},
		{"another secret", body, sign(body, "whsec_other"), 400, `{"error":"Invalid signature"}`},
		{"a changed body", body + " ", sign(body, hookSecret), 400, `{"error":"Invalid signature"}`},
		{"a signature of ten minutes ago", body, fmt.Sprintf("t=%d,v1=%s", stale.Unix(), hex.EncodeToString(stripego.ComputeSignature(stale, []byte(body), hookSecret))), 400, `{"error":"Invalid signature"}`},
		{"a signed body that is not JSON", "{", sign("{", hookSecret), 400, `{"error":"Invalid signature"}`},
	} {
		got := serve(w.h, c.body, c.header)
		if got.Status != c.status || got.Body != c.want {
			t.Errorf("%s: %d %s, want %d %s", c.name, got.Status, got.Body, c.status, c.want)
		}
	}
	if w.payments(t) != 0 {
		t.Error("a payment was recorded")
	}
	if _, ok := w.member(t, "u1"); ok {
		t.Error("a membership was granted")
	}
}

func TestAnEndpointWithoutItsSecretsAnswers500ForStripeToRetry(t *testing.T) {
	t.Parallel()
	body := event(completed, sess("cs_1", "paid", 2500, nil))
	for name, set := range map[string]func(*rpcstripe.Config){
		"no webhook secret": func(c *rpcstripe.Config) { c.WebhookSecret = "" },
		"no secret key":     func(c *rpcstripe.Config) { c.SecretKey, c.Client = "", nil },
	} {
		w := newHook(t, set)
		if got := serve(w.h, body, sign(body, hookSecret)); got.Status != 500 || got.Body != `{"error":"Service unavailable. Try again later."}` {
			t.Errorf("%s: %+v", name, got)
		}
		// The signature is asked for first, as it was.
		if got := serve(w.h, body, ""); got.Status != 400 {
			t.Errorf("%s with no signature: %+v", name, got)
		}
	}
	// No database.
	none := rpcstripe.NewWebhook(nil, rpcstripe.Config{SecretKey: "sk", WebhookSecret: hookSecret}, nil)
	if got := serve(none, body, sign(body, hookSecret)); got.Status != 500 {
		t.Errorf("no database: %+v", got)
	}
}

func TestAnUnknownEventAndAHugeBodyAreHandled(t *testing.T) {
	t.Parallel()
	w := newHook(t)
	w.ok(t, event("customer.created", map[string]any{"id": "cus_1"}))
	if n := w.payments(t); n != 0 {
		t.Errorf("payments = %d", n)
	}
	huge := event(completed, map[string]any{"id": "cs_1", "padding": strings.Repeat("x", 2<<20)})
	if got := w.deliver(huge); got.Status != http.StatusRequestEntityTooLarge {
		t.Errorf("a 2 MiB body: %+v", got)
	}
	// An event the endpoint reads wrong is a 500, which Stripe retries.
	bad, _ := json.Marshal(map[string]any{"id": "evt_1", "object": "event", "type": completed, "data": map[string]any{"object": "cs_1"}})
	if got := w.deliver(string(bad)); got.Status != 500 || got.Body != `{"error":"Processing failed"}` {
		t.Errorf("an object that is not a session: %+v", got)
	}
}

func TestAnAmountOverTheCeilingAndAMissingEmailRecordNothing(t *testing.T) {
	t.Parallel()
	w := newHook(t)
	w.user(t, "u1", "u1@example.test", "User u1")
	w.ok(t, event(completed, sess("cs_big", "paid", 10001, nil)))
	if got := w.deliver(event(completed, sess("cs_noemail", "paid", 2500, map[string]any{"customer_details": map[string]any{"email": ""}}))); got.Status != 400 || got.Body != `{"error":"No customer email"}` {
		t.Errorf("no email: %+v", got)
	}
	// The session's own email stands in for the customer's.
	w.ok(t, event(completed, sess("cs_fallback", "paid", 2500, map[string]any{"customer_details": nil, "customer_email": "Fallback@Example.test"})))
	if _, ok := w.paymentBySession(t, "cs_big"); ok {
		t.Error("a payment over the ceiling was recorded")
	}
	if _, ok := w.paymentBySession(t, "cs_noemail"); ok {
		t.Error("a payment with no email was recorded")
	}
	if p, ok := w.paymentBySession(t, "cs_fallback"); !ok || p.Email != "fallback@example.test" {
		t.Errorf("fallback = %+v, %v", p, ok)
	}
	// $100 exactly is under the ceiling.
	w.ok(t, event(completed, sess("cs_edge", "paid", 10000, nil)))
	if _, ok := w.paymentBySession(t, "cs_edge"); !ok {
		t.Error("a payment at the ceiling was not recorded")
	}
}

// The payment is found by who it names, else by the payer's address, and left
// unlinked when nobody is.
func TestACheckoutIsLinkedToTheAccountItNames(t *testing.T) {
	t.Parallel()
	w := newHook(t)
	w.user(t, "u1", "u1@example.test", "User u1")
	w.user(t, "byemail", "buyer@example.test", "By Email")

	w.ok(t, event(completed, sess("cs_meta", "paid", 2500, nil)))
	w.ok(t, event(completed, sess("cs_email", "paid", 2500, map[string]any{"metadata": map[string]any{"plan": "annual", "bootcamp": "false"}})))
	w.ok(t, event(completed, sess("cs_unknown", "paid", 2500, map[string]any{
		"customer_details": map[string]any{"email": "stranger@example.test", "name": "A Stranger"}, "metadata": map[string]any{"userId": "nobody", "plan": "annual"},
	})))
	for session, want := range map[string]string{"cs_meta": "u1", "cs_email": "byemail", "cs_unknown": ""} {
		if p, ok := w.paymentBySession(t, session); !ok || p.Linked != want {
			t.Errorf("%s linked to %q, want %q (%v)", session, p.Linked, want, ok)
		}
	}
	if _, ok := w.member(t, "byemail"); !ok {
		t.Error("the payer found by email was not granted")
	}
	if n := w.count(t, `SELECT count(*)::int FROM member`); n != 2 {
		t.Errorf("members = %d", n)
	}
}

// A paid session whose amount buys nothing is recorded but left unlinked, so it
// cannot use up the account's one link ahead of a real payment.
func TestAPaidSessionThatBuysNothingIsRecordedButNotLinked(t *testing.T) {
	// Not parallel: it checks the exact change in a process-wide counter that
	// other payment tests also move.
	// Not parallel: it reads a process counter.
	w := newHook(t)
	w.user(t, "u1", "u1@example.test", "User u1")
	failures := metrics.MembershipGrantFailures.WithLabelValues("webhook_checkout")
	before := counter(failures)

	w.ok(t, event(completed, sess("cs_junk", "paid", 100, nil)))
	w.ok(t, event(completed, sess("cs_mismatch", "paid", 1500, nil)))
	for _, session := range []string{"cs_junk", "cs_mismatch"} {
		if p, ok := w.paymentBySession(t, session); !ok || p.Linked != "" || p.Status != "paid" {
			t.Errorf("%s = %+v, %v", session, p, ok)
		}
	}
	if _, ok := w.member(t, "u1"); ok {
		t.Error("a membership was granted")
	}
	if got := counter(failures) - before; got != 2 {
		t.Errorf("failures moved by %v", got)
	}
}

// An unpaid session, as an asynchronous payment method leaves it, is linked and
// granted nothing until it settles.
func TestAnUnpaidSessionIsRecordedAndSettlesLater(t *testing.T) {
	t.Parallel()
	w := newHook(t)
	w.user(t, "u1", "u1@example.test", "User u1")

	w.ok(t, event(completed, sess("cs_1", "unpaid", 2500, nil)))
	if p, ok := w.paymentBySession(t, "cs_1"); !ok || p.Status != "unpaid" || p.Linked != "u1" {
		t.Fatalf("payment = %+v, %v", p, ok)
	}
	if _, ok := w.member(t, "u1"); ok {
		t.Fatal("a membership was granted before the payment settled")
	}

	w.ok(t, event(settled, sess("cs_1", "paid", 2500, nil)))
	if p, _ := w.paymentBySession(t, "cs_1"); p.Status != "paid" {
		t.Errorf("status = %q", p.Status)
	}
	if m, ok := w.member(t, "u1"); !ok || !m.IsActive || m.RenewalCount != 0 {
		t.Errorf("member = %+v, %v", m, ok)
	}
	// Stripe may send the settlement again.
	w.ok(t, event(settled, sess("cs_1", "paid", 2500, nil)))
	if m, _ := w.member(t, "u1"); m.RenewalCount != 0 {
		t.Errorf("a repeat granted again: %+v", m)
	}
}

// ports: stripe-webhook-settle.test.ts "grants once when this delivery flipped the row
// to paid" and "does not grant when a concurrent delivery already flipped it".
func TestSettlingGrantsOnceHoweverManyDeliveriesRace(t *testing.T) {
	t.Parallel()
	w := newHook(t)
	w.user(t, "u1", "user_1@example.test", "User one")
	w.exec(t, `INSERT INTO stripe_payment (stripe_session_id, customer_email, payment_status, linked_user_id, linked_at) VALUES ('cs_1', 'a@example.test', 'unpaid', 'u1', now())`)
	body := event(settled, sess("cs_1", "paid", 2500, map[string]any{"customer_details": map[string]any{"email": "a@example.test", "name": "A B"}}))
	header := sign(body, hookSecret)

	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { _ = serve(w.h, body, header) })
	}
	wg.Wait()
	if m, ok := w.member(t, "u1"); !ok || m.RenewalCount != 0 || m.FirstName != "A" || m.LastName != "B" {
		t.Errorf("member = %+v, %v: more than one delivery granted", m, ok)
	}
	if n := w.count(t, `SELECT count(*)::int FROM membership_history`); n != 1 {
		t.Errorf("history rows = %d", n)
	}
	if p, _ := w.paymentBySession(t, "cs_1"); p.Status != "paid" {
		t.Errorf("status = %q", p.Status)
	}
}

// ports: stripe-webhook-settle.test.ts "does not grant when the amount does not match
// the stated plan".
func TestSettlingAnAmountThatMatchesNoPriceGrantsNothing(t *testing.T) {
	// Not parallel: it checks the exact change in a process-wide counter that
	// other payment tests also move.
	// Not parallel: it reads a process counter.
	w := newHook(t)
	w.user(t, "u1", "u1@example.test", "User u1")
	w.exec(t, `INSERT INTO stripe_payment (stripe_session_id, customer_email, payment_status, linked_user_id, linked_at) VALUES ('cs_1', 'a@example.test', 'unpaid', 'u1', now())`)
	failures := metrics.MembershipGrantFailures.WithLabelValues("webhook_checkout")
	before := counter(failures)

	w.ok(t, event(settled, sess("cs_1", "paid", 100, nil)))
	if p, _ := w.paymentBySession(t, "cs_1"); p.Status != "paid" || p.Linked != "u1" {
		t.Errorf("payment = %+v", p)
	}
	if _, ok := w.member(t, "u1"); ok {
		t.Error("a membership was granted")
	}
	if got := counter(failures) - before; got != 1 {
		t.Errorf("failures moved by %v", got)
	}
}

// A row that is already paid is not upgraded or granted again.
func TestAPaidRowIsNotSettledTwice(t *testing.T) {
	t.Parallel()
	w := newHook(t)
	w.user(t, "u1", "u1@example.test", "User u1")
	w.ok(t, event(completed, sess("cs_1", "paid", 2500, nil)))
	w.ok(t, event(settled, sess("cs_1", "paid", 2500, nil)))
	if m, _ := w.member(t, "u1"); m.RenewalCount != 0 {
		t.Errorf("member = %+v", m)
	}
}

// ports: resilience.test.ts "should reject outdated webhooks arriving out of
// chronological order", which simulated its own handler. The two events of one session
// can arrive in either order, and the later one must neither downgrade nor grant again.
func TestEventsOfOneSessionInEitherOrder(t *testing.T) {
	t.Parallel()
	w := newHook(t)
	w.user(t, "u1", "u1@example.test", "User u1")

	// The settlement first, then the late completion that still says unpaid.
	w.ok(t, event(settled, sess("cs_1", "paid", 2500, nil)))
	w.ok(t, event(completed, sess("cs_1", "unpaid", 2500, nil)))
	if p, ok := w.paymentBySession(t, "cs_1"); !ok || p.Status != "paid" {
		t.Errorf("payment = %+v, %v", p, ok)
	}
	if m, _ := w.member(t, "u1"); m.RenewalCount != 0 {
		t.Errorf("member = %+v: the late event granted again", m)
	}
	if n := w.payments(t); n != 1 {
		t.Errorf("payments = %d", n)
	}
}

func TestPaymentIntentSucceededRecordsAndGrants(t *testing.T) {
	t.Parallel()
	w := newHook(t)
	w.user(t, "u1", "u1@example.test", "Buzz Member")
	pi := func(id string, amount int, metadata map[string]any, more map[string]any) string {
		o := map[string]any{"id": id, "object": "payment_intent", "amount": amount, "currency": "usd", "customer": map[string]any{"id": "cus_9"}, "metadata": metadata}
		for k, v := range more {
			o[k] = v
		}
		return event("payment_intent.succeeded", o)
	}

	body := pi("pi_1", 2500, map[string]any{"type": "membership", "userId": "u1", "plan": "annual", "bootcamp": "true"}, map[string]any{"receipt_email": "Receipt@Example.test"})
	w.ok(t, body)
	p, ok := w.paymentBySession(t, "pi_pi_1")
	if !ok || p.Linked != "u1" || p.Customer != "cus_9" || p.Intent != "pi_1" || p.Email != "receipt@example.test" || p.Amount != 2500 || p.Status != "paid" {
		t.Errorf("payment = %+v, %v", p, ok)
	}
	if m, ok := w.member(t, "u1"); !ok || !m.IsActive || !m.BootcampMember || m.FirstName != "Buzz" || m.LastName != "Member" {
		t.Errorf("member = %+v, %v", m, ok)
	}
	// The same intent again, or the client's own confirm landing second, grants nothing.
	w.ok(t, body)
	w.stripe.setIntent("pi_1", "succeeded", 2500, map[string]string{"type": "membership", "userId": "u1"}, nil)
	if _, err := w.as("u1").ConfirmMembershipAfterPayment(t.Context(), confirmReq("pi_1")); err != nil {
		t.Fatal(err)
	}
	if m, _ := w.member(t, "u1"); m.RenewalCount != 0 {
		t.Errorf("a second writer granted again: %+v", m)
	}
	if n := w.payments(t); n != 1 {
		t.Errorf("payments = %d", n)
	}

	// An intent that is not one of ours, over the ceiling, or with no one to name is left.
	w.ok(t, pi("pi_donation", 2500, map[string]any{"type": "donation", "userId": "u1"}, nil))
	w.ok(t, pi("pi_nometa", 2500, nil, nil))
	w.ok(t, pi("pi_big", 10001, map[string]any{"type": "membership", "userId": "u1"}, nil))
	w.ok(t, pi("pi_noone", 2500, map[string]any{"type": "membership", "userId": "nobody"}, nil))
	if n := w.payments(t); n != 1 {
		t.Errorf("payments = %d, want only the first", n)
	}
}

func TestPaymentIntentSucceededFindsTheAccountByReceiptEmailAndKeepsAnUnnamedPayerUnlinked(t *testing.T) {
	t.Parallel()
	w := newHook(t)
	w.user(t, "byemail", "payer@example.test", "Pay Er")
	object := func(id, userID, receipt string) string {
		o := map[string]any{"id": id, "amount": 2500, "currency": "usd", "metadata": map[string]any{"type": "membership", "userId": userID}}
		if receipt != "" {
			o["receipt_email"] = receipt
		}
		return event("payment_intent.succeeded", o)
	}
	w.ok(t, object("pi_a", "", "payer@example.test"))
	w.ok(t, object("pi_b", "", "stranger@example.test"))
	w.ok(t, object("pi_c", "byemail", ""))
	w.ok(t, object("pi_d", "", ""))
	for id, want := range map[string]string{"pi_pi_a": "byemail", "pi_pi_b": "", "pi_pi_c": "byemail"} {
		if p, ok := w.paymentBySession(t, id); !ok || p.Linked != want {
			t.Errorf("%s linked to %q, want %q (%v)", id, p.Linked, want, ok)
		}
	}
	// With no email to put on the row there is no row.
	if _, ok := w.paymentBySession(t, "pi_pi_d"); ok {
		t.Error("a payment with no email was recorded")
	}
	if p, _ := w.paymentBySession(t, "pi_pi_c"); p.Email != "payer@example.test" {
		t.Errorf("the account's email stands in for a missing receipt email: %q", p.Email)
	}
}

// $10 must not buy a year, however the intent comes in.
func TestPaymentIntentOfTheAddOnStampsTheTermAndNeverMintsAYear(t *testing.T) {
	t.Parallel()
	w := newHook(t)
	w.user(t, "u1", "u1@example.test", "User u1")
	w.exec(t, `INSERT INTO member (user_id, first_name, last_name, membership_start_date, membership_end_date, renewal_count) VALUES ('u1', 'U', 'One', now() - interval '60 days', now() + interval '300 days', 1)`)
	before, _ := w.member(t, "u1")
	body := event("payment_intent.succeeded", map[string]any{"id": "pi_addon", "amount": 1000, "currency": "usd", "receipt_email": "u1@example.test",
		"metadata": map[string]any{"type": "bootcamp_addon", "userId": "u1", "bootcamp": "true"}})
	w.ok(t, body)
	after, _ := w.member(t, "u1")
	if !after.BootcampMember || after.BootcampTerm == nil || after.RenewalCount != before.RenewalCount || !after.EndDate.Equal(*before.EndDate) {
		t.Errorf("before %+v, after %+v", before, after)
	}
}

func TestEveryEventTypeAnswersWithAJSONBody(t *testing.T) {
	t.Parallel()
	w := newHook(t)
	for _, typ := range []string{"charge.refunded", "invoice.paid", "", "checkout.session.expired"} {
		got := w.deliver(event(typ, map[string]any{"id": "x"}))
		if got.Status != 200 || got.Body != `{"received":true}` || got.Type != "application/json" {
			t.Errorf("%q: %+v", typ, got)
		}
	}
}

// Accepting an unsigned body is a local-development affordance and nothing else.
func TestMockModeTakesAnUnsignedEventAndProductionDoesNot(t *testing.T) {
	t.Parallel()
	body := event(completed, sess("cs_1", "paid", 2500, nil))

	local := newHook(t, func(c *rpcstripe.Config) { c.Mock = true })
	local.user(t, "u1", "u1@example.test", "User u1")
	if got := serve(local.h, body, "unsigned"); got.Status != 200 {
		t.Errorf("mock mode: %+v", got)
	}
	if p, ok := local.paymentBySession(t, "cs_1"); !ok || p.Linked != "u1" {
		t.Errorf("payment = %+v, %v", p, ok)
	}
	if got := serve(local.h, "{", "unsigned"); got.Status != 400 || got.Body != `{"error":"Invalid JSON body"}` {
		t.Errorf("mock mode, bad JSON: %+v", got)
	}
	// Mock mode still asks for the header, and for the keys.
	if got := serve(local.h, body, ""); got.Status != 400 || got.Body != `{"error":"Missing signature"}` {
		t.Errorf("mock mode, no header: %+v", got)
	}

	prod := newHook(t)
	prod.user(t, "u1", "u1@example.test", "User u1")
	if got := serve(prod.h, body, "unsigned"); got.Status != 400 || got.Body != `{"error":"Invalid signature"}` {
		t.Errorf("production: %+v", got)
	}
	if prod.payments(t) != 0 {
		t.Error("an unsigned event was recorded")
	}
}

// A granted membership evicts what reports it, here and on the other instances.
func TestAGrantEvictsTheMembershipCaches(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "u1", "u1@example.test", "User u1")
	c := cache.New(cache.Options{})
	t.Cleanup(c.Close)
	h := rpcstripe.NewWebhook(r.pool, r.cfg, c)
	c.Set("member:me:u1", "stale", time.Hour)
	c.Set("member:me:u2", "kept", time.Hour)
	c.Set("members:list:all", "stale", time.Hour)

	body := event(completed, sess("cs_1", "paid", 2500, nil))
	if got := serve(h, body, sign(body, hookSecret)); got.Status != 200 {
		t.Fatalf("answer = %+v", got)
	}
	if _, ok := cache.Get[string](c, "member:me:u1"); ok {
		t.Error("the member's own cache survived")
	}
	if _, ok := cache.Get[string](c, "members:list:all"); ok {
		t.Error("the staff directory survived")
	}
	if _, ok := cache.Get[string](c, "member:me:u2"); !ok {
		t.Error("another member's cache was evicted")
	}
}
