package stripe

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	stripego "github.com/stripe/stripe-go/v87"

	"github.com/DataScience-GT/query/apps/api/internal/cache"
	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	"github.com/DataScience-GT/query/apps/api/internal/jstime"
	"github.com/DataScience-GT/query/apps/api/internal/membership"
	"github.com/DataScience-GT/query/apps/api/internal/metrics"
	"github.com/DataScience-GT/query/apps/api/internal/portalctx"
	"github.com/DataScience-GT/query/apps/api/internal/ptr"
)

const (
	// maxEventBytes is far over the largest event Stripe sends, and keeps a caller
	// that is not Stripe from making the server hold an unbounded body.
	maxEventBytes = 1 << 20
	// webhookTimeout bounds one delivery, which the pool would otherwise wait on
	// for as long as the database stays down.
	webhookTimeout = 30 * time.Second
)

// Webhook is what Stripe calls when a payment settles. A payment that Stripe took
// but the browser never confirmed is recorded here, and an asynchronous payment
// that settles later is upgraded and granted. Stripe retries any answer that is not
// 2xx and repeats events, so every step is safe to run twice.
type Webhook struct {
	pool  *pgxpool.Pool
	q     *dbq.Queries
	cfg   Config
	cache *cache.Cache
	now   func() time.Time
}

// NewWebhook records payments in pool, and evicts what a granted membership changes
// from c, which may be nil. A nil pool answers every delivery with a 500, which
// Stripe retries.
func NewWebhook(pool *pgxpool.Pool, cfg Config, c *cache.Cache) *Webhook {
	return &Webhook{pool: pool, q: dbq.New(pool), cfg: cfg, cache: c, now: time.Now}
}

// stamp is the time a row is written at, in whole milliseconds as a JavaScript Date
// holds it.
func (h *Webhook) stamp() time.Time { return jstime.Millis(h.now()) }

// reply writes a JSON body.
func reply(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func received(w http.ResponseWriter) { reply(w, http.StatusOK, map[string]bool{"received": true}) }

func failed(w http.ResponseWriter, status int, message string) {
	reply(w, status, map[string]string{"error": message})
}

// stripeID is a field that holds an id, or the object the id stands for once it is
// expanded.
type stripeID string

func (s *stripeID) UnmarshalJSON(data []byte) error {
	if id, ok := stripego.ParseID(data); ok {
		*s = stripeID(id)
		return nil
	}
	var object struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(data, &object); err != nil {
		return err
	}
	*s = stripeID(object.ID)
	return nil
}

// optional is nil for an empty id, as the column is for a missing one.
func (s stripeID) optional() *string {
	if s == "" {
		return nil
	}
	return new(string(s))
}

// event is the part of a Stripe event the handler reads. The objects are read into
// the fields it needs and no more, so a field the API changes or adds cannot fail an
// event that a signature already vouched for.
type event struct {
	Type string `json:"type"`
	Data struct {
		Object json.RawMessage `json:"object"`
	} `json:"data"`
}

// checkoutSession is a Checkout Session.
type checkoutSession struct {
	ID              string `json:"id"`
	AmountTotal     *int64 `json:"amount_total"`
	Currency        string `json:"currency"`
	Customer        stripeID
	PaymentIntent   stripeID `json:"payment_intent"`
	CustomerEmail   string   `json:"customer_email"`
	CustomerDetails *struct {
		Email *string `json:"email"`
		Name  *string `json:"name"`
		Phone *string `json:"phone"`
	} `json:"customer_details"`
	PaymentStatus string            `json:"payment_status"`
	Metadata      map[string]string `json:"metadata"`
}

// paymentIntent is a PaymentIntent.
type paymentIntent struct {
	ID           string            `json:"id"`
	Amount       int64             `json:"amount"`
	Currency     string            `json:"currency"`
	Customer     stripeID          `json:"customer"`
	ReceiptEmail *string           `json:"receipt_email"`
	Metadata     map[string]string `json:"metadata"`
}

// metadataText is a payment's metadata as it is stored: JSON text, and NULL for none.
func metadataText(m map[string]string) *string {
	if m == nil {
		return nil
	}
	text, _ := json.Marshal(m)
	return new(string(text))
}

// ServeHTTP verifies the delivery and settles the payment it names.
func (h *Webhook) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxEventBytes))
	if err != nil {
		failed(w, http.StatusRequestEntityTooLarge, "Payload too large")
		return
	}
	signature := r.Header.Get("Stripe-Signature")
	if signature == "" {
		failed(w, http.StatusBadRequest, "Missing signature")
		return
	}
	if h.cfg.SecretKey == "" || h.cfg.WebhookSecret == "" {
		slog.Error("stripe: not initialized, missing STRIPE_SECRET_KEY or STRIPE_WEBHOOK_SECRET")
		failed(w, http.StatusInternalServerError, "Service unavailable. Try again later.")
		return
	}
	if h.pool == nil {
		slog.Error("stripe: database not initialized")
		failed(w, http.StatusInternalServerError, "Service unavailable. Try again later.")
		return
	}

	// Accepting an unsigned body is a local-development affordance and nothing else:
	// mock mode needs a local AUTH_URL, so a mock key deployed to production fails
	// closed on a missing signature instead of trusting a caller whose body names both
	// the user and the amount.
	var ev event
	if h.cfg.Mock {
		if err := json.Unmarshal(body, &ev); err != nil {
			slog.Error("stripe: unreadable mock webhook body", "err", err)
			failed(w, http.StatusBadRequest, "Invalid JSON body")
			return
		}
	} else {
		var err error
		if ev, err = verified(body, signature, h.cfg.WebhookSecret); err != nil {
			slog.Error("stripe: webhook signature verification failed", "err", err)
			failed(w, http.StatusBadRequest, "Invalid signature")
			return
		}
	}

	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), webhookTimeout)
	defer cancel()
	switch ev.Type {
	// checkout.session.async_payment_succeeded matters because dynamic payment methods
	// are enabled: a bank debit completes the Checkout Session while still unpaid and
	// only settles minutes or days later. Handling the completion event alone would
	// record that unpaid row and never come back for it, leaving a customer charged
	// with no membership. Both events carry a Checkout Session, so they share one
	// handler; the membership is granted only on payment_status "paid", which is false
	// on the first event and true on the second.
	case "checkout.session.completed", "checkout.session.async_payment_succeeded":
		var session checkoutSession
		if err := json.Unmarshal(ev.Data.Object, &session); err != nil {
			slog.Error("stripe: unreadable checkout session", "err", err)
			failed(w, http.StatusInternalServerError, "Processing failed")
			return
		}
		h.checkoutSession(ctx, w, session)
	// The Payment Element flow (CreatePaymentIntent) never produces a checkout
	// session, so without this the only thing that records the charge is the client
	// calling ConfirmMembershipAfterPayment. A closed tab or a dropped connection
	// between the card confirming and that call once left a captured payment with no
	// row at all, and reopening the modal minted a fresh intent, charging the member a
	// second time.
	case "payment_intent.succeeded":
		var pi paymentIntent
		if err := json.Unmarshal(ev.Data.Object, &pi); err != nil {
			slog.Error("stripe: unreadable payment intent", "err", err)
			failed(w, http.StatusInternalServerError, "Processing failed")
			return
		}
		h.paymentIntent(ctx, w, pi)
	default:
		received(w)
	}
}

// verified is the event in body, if Stripe signed it. The signature is Stripe's
// v1 scheme: an HMAC-SHA256 of "<timestamp>.<body>" under the endpoint secret,
// checked in constant time against every v1 value in the header, and refused when
// older than five minutes. The SDK's own event parser is not used: it refuses an
// event rendered in another API version than its own, which stripe-node never did.
func verified(body []byte, header, secret string, opts ...stripego.WebhookOption) (event, error) {
	var ev event
	if err := stripego.ValidatePayload(body, header, secret, opts...); err != nil {
		return ev, err
	}
	return ev, json.Unmarshal(body, &ev)
}

// entitlementForSession is what a completed Checkout Session bought, or nil if it
// bought nothing.
//
// The portal stamps every session it creates with the plan and the add-on, and that
// is authoritative: it is written server-side in CreateCheckoutSession from the same
// pricing module that sets the line item, so it cannot disagree with what was
// charged. A session with no such metadata did not come from the portal, such as a
// payment link or something created in the Dashboard. The amount is checked even when
// the metadata names a plan: the metadata alone would let a session priced at $1
// carry plan "annual".
func entitlementForSession(s checkoutSession) *membership.Entitlement {
	var amount *int32
	if s.AmountTotal != nil {
		amount = new(cents(*s.AmountTotal))
	}
	return membership.EntitlementForPayment(metadataText(s.Metadata), amount)
}

// lookup finds the account a payment is for: the user the metadata names, else the
// one with the payer's email.
func (h *Webhook) lookup(ctx context.Context, metadataUserID, email string) (*dbq.StripeUserByIDRow, error) {
	if metadataUserID != "" {
		row, err := h.q.StripeUserByID(ctx, metadataUserID)
		if err == nil {
			return &row, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
	}
	if email == "" {
		return nil, nil
	}
	row, err := h.q.StripeUserByEmail(ctx, email)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	target := dbq.StripeUserByIDRow(row)
	return &target, nil
}

func (h *Webhook) checkoutSession(ctx context.Context, w http.ResponseWriter, session checkoutSession) {
	if err := h.settleSession(ctx, w, session); err != nil {
		slog.Error("stripe: processing a checkout session failed", "session", session.ID, "err", err)
		failed(w, http.StatusInternalServerError, "Processing failed")
	}
}

// settleSession answers the delivery itself, and returns the error that makes it a 500.
func (h *Webhook) settleSession(ctx context.Context, w http.ResponseWriter, session checkoutSession) error {
	if session.AmountTotal != nil && *session.AmountTotal > membership.MaxMembershipChargeCents {
		received(w)
		return nil
	}

	rawEmail := session.CustomerEmail
	var customerName, phone *string
	if d := session.CustomerDetails; d != nil {
		customerName, phone = d.Name, d.Phone
		if d.Email != nil && *d.Email != "" {
			rawEmail = *d.Email
		}
	}
	customerEmail := strings.ToLower(rawEmail)
	if customerEmail == "" {
		slog.Error("stripe: no customer email in checkout session")
		failed(w, http.StatusBadRequest, "No customer email")
		return nil
	}
	first, last := membership.SplitName(ptr.Deref(customerName))
	grant := func(userID string, e *membership.Entitlement) error {
		return membership.CreateOrUpdateMembership(ctx, h.pool, membership.Grant{
			UserID: userID, FirstName: first, LastName: last, PhoneNumber: phone,
			BootcampMember: e.Bootcamp, AddOnOnly: e.AddOnOnly, Plan: e.Plan,
		}, h.now())
	}

	// Check if the payment already exists (idempotency).
	existing, err := h.q.StripePaymentBySession(ctx, session.ID)
	if err == nil {
		return h.settleExisting(ctx, w, session, existing, grant)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}

	target, err := h.lookup(ctx, session.Metadata["userId"], customerEmail)
	if err != nil {
		return err
	}

	// The payment record commits on its own, BEFORE any membership work.
	//
	// These used to share one transaction. A membership grant throws when no hackathon
	// edition is open, and that throw rolled back the payment row too, so the customer
	// was charged and nothing anywhere recorded it. Stripe then retried into the same
	// failure until it gave up, and none of the recovery paths could help, because they
	// all look for a payment row that was never written.
	//
	// A paid session whose amount buys nothing is recorded but left unlinked, so it
	// cannot use up the account's one link ahead of a real payment.
	paid := session.PaymentStatus == "paid"
	entitlement := entitlementForSession(session)
	link := target != nil && (!paid || entitlement != nil)
	row := dbq.StripeInsertSessionPaymentParams{
		StripeSessionID:       session.ID,
		StripeCustomerID:      session.Customer.optional(),
		StripePaymentIntentID: session.PaymentIntent.optional(),
		CustomerEmail:         customerEmail,
		CustomerName:          customerName,
		Currency:              new(cmp.Or(session.Currency, "usd")),
		PaymentStatus:         session.PaymentStatus,
		Metadata:              metadataText(session.Metadata),
	}
	if session.AmountTotal != nil {
		row.AmountTotal = new(cents(*session.AmountTotal))
	}
	if link {
		now := h.stamp()
		row.LinkedUserID, row.LinkedAt = &target.ID, &now
	}
	if err := h.q.StripeInsertSessionPayment(ctx, row); err != nil {
		return err
	}

	// Membership is a separate, best-effort step. A failure here leaves a recorded
	// payment that the link paths can still turn into a membership; failing the whole
	// webhook would lose the payment instead.
	if target != nil && paid {
		if entitlement == nil {
			// Recorded above, so nothing is lost and the link paths can still see it, but
			// an amount that matches nothing we sell buys nothing.
			metrics.MembershipGrantFailures.WithLabelValues("webhook_checkout").Inc()
			slog.Warn("stripe: checkout session matches no known price, no membership granted", "session", session.ID)
		} else if err := grant(target.ID, entitlement); err != nil {
			metrics.MembershipGrantFailures.WithLabelValues("webhook_checkout").Inc()
			slog.Error("stripe: membership grant failed for checkout session", "session", session.ID, "err", err)
		} else {
			granted("webhook_checkout", entitlement.Plan)
			portalctx.ClearMembershipCaches(h.cache, target.ID)
		}
	}
	received(w)
	return nil
}

// settleExisting is a delivery for a session that is already recorded.
func (h *Webhook) settleExisting(ctx context.Context, w http.ResponseWriter, session checkoutSession, existing dbq.StripePayment, grant func(string, *membership.Entitlement) error) error {
	// An async payment method recorded this row as unpaid on
	// checkout.session.completed and has now settled. Upgrade it and grant the
	// membership it paid for: returning early here is what would leave that customer
	// charged with nothing.
	if existing.PaymentStatus != "paid" && session.PaymentStatus == "paid" {
		// The status upgrade commits first and the grant is best-effort after it, since
		// sharing a transaction meant a failed grant reverted the row to "unpaid",
		// losing the settlement Stripe just told us about. It is conditional, and the
		// grant only follows a row actually changed: two concurrent deliveries of one
		// event both read "unpaid", and an unconditional update let both of them grant.
		_, err := h.q.StripeUpgradePayment(ctx, dbq.StripeUpgradePaymentParams{ID: existing.ID, UpdatedAt: h.stamp()})
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			// Another delivery already settled and granted it.
		case err != nil:
			return err
		case existing.LinkedUserID != nil:
			if entitlement := entitlementForSession(session); entitlement != nil {
				if err := grant(*existing.LinkedUserID, entitlement); err != nil {
					metrics.MembershipGrantFailures.WithLabelValues("webhook_checkout").Inc()
					slog.Error("stripe: payment marked paid, membership grant failed", "payment", existing.ID, "err", err)
				} else {
					granted("webhook_checkout", entitlement.Plan)
				}
			} else {
				// Settled, recorded and paid, but for an amount that buys nothing here. The
				// row stays for staff to look at rather than being turned into a year
				// nobody paid for.
				metrics.MembershipGrantFailures.WithLabelValues("webhook_checkout").Inc()
				slog.Warn("stripe: settled payment matches no known price, no membership granted", "payment", existing.ID)
			}
		}
	}
	if existing.LinkedUserID != nil {
		portalctx.ClearMembershipCaches(h.cache, *existing.LinkedUserID)
	}
	received(w)
	return nil
}

// paymentIntent settles a succeeded PaymentIntent the Payment Element flow made.
func (h *Webhook) paymentIntent(ctx context.Context, w http.ResponseWriter, pi paymentIntent) {
	if err := h.settleIntent(ctx, pi); err != nil {
		slog.Error("stripe: processing a payment intent failed", "intent", pi.ID, "err", err)
		failed(w, http.StatusInternalServerError, "Processing failed")
		return
	}
	received(w)
}

func (h *Webhook) settleIntent(ctx context.Context, pi paymentIntent) error {
	if pi.Amount > membership.MaxMembershipChargeCents {
		return nil
	}
	// Only intents this app minted for a membership.
	//
	// A Checkout Session creates its own PaymentIntent and does not copy the session
	// metadata onto it, so without this gate a hosted-checkout payment would be
	// recorded once by checkout.session.completed and again here, activating the
	// membership twice and bumping the renewal count for a single $25. Any unrelated
	// charge on the account would land here too. The add-on is the second kind of intent
	// this app creates; it has to pass too, or a browser closed before the client
	// callback loses $10.
	kind := pi.Metadata["type"]
	if kind != membershipType && kind != membership.BootcampAddonType {
		return nil
	}

	receipt := ""
	if pi.ReceiptEmail != nil {
		receipt = strings.ToLower(*pi.ReceiptEmail)
	}
	target, err := h.lookup(ctx, pi.Metadata["userId"], receipt)
	if err != nil {
		return err
	}
	customerEmail := receipt
	if pi.ReceiptEmail == nil && target != nil {
		customerEmail = strings.ToLower(target.Email)
	}
	if customerEmail == "" {
		// No request-derived value in the log line: a mock delivery is not verified, so
		// this id is not always Stripe's.
		slog.Error("stripe: no customer email on payment intent")
		return nil
	}

	// The same synthetic session id the confirm step writes, so the unique on
	// stripe_session_id settles the race between this webhook and the client callback:
	// whichever lands second inserts nothing and leaves the first one's membership alone.
	//
	// Not in a transaction with the grant below: the conflict clause already makes the
	// insert idempotent, and wrapping the two together meant a membership failure rolled
	// back the payment record as well.
	row := dbq.StripeRecordIntentParams{
		StripeSessionID:       "pi_" + pi.ID,
		StripeCustomerID:      pi.Customer.optional(),
		StripePaymentIntentID: &pi.ID,
		CustomerEmail:         customerEmail,
		Currency:              new(cmp.Or(pi.Currency, "usd")),
		Metadata:              metadataText(pi.Metadata),
	}
	row.AmountTotal = new(cents(pi.Amount))
	if target != nil {
		now := h.stamp()
		row.CustomerName, row.LinkedUserID, row.LinkedAt = target.Name, &target.ID, &now
	}
	paymentID, err := h.q.StripeRecordIntent(ctx, row)
	if errors.Is(err, pgx.ErrNoRows) {
		// Another writer got there first and has already granted the membership.
		return nil
	}
	if err != nil {
		return err
	}
	if target == nil {
		return nil
	}

	first, last := membership.SplitName(ptr.Deref(target.Name))
	plan := membership.ReadPlan(pi.Metadata["plan"])
	err = membership.CreateOrUpdateMembership(ctx, h.pool, membership.Grant{
		UserID: target.ID, FirstName: first, LastName: last,
		BootcampMember: pi.Metadata["bootcamp"] == "true",
		// Where an unconfirmed add-on lands. $10 must not buy a year.
		AddOnOnly: kind == membership.BootcampAddonType,
		// Nor may $25: the plan comes off the charged intent, not a client.
		Plan:      plan,
		PaymentID: paymentID,
	}, h.now())
	if err != nil {
		// The payment is recorded, so a failed grant is not a failed delivery.
		metrics.MembershipGrantFailures.WithLabelValues("webhook_intent").Inc()
		slog.Error("stripe: membership grant failed for payment intent", "intent", pi.ID, "err", err)
		return nil
	}
	granted("webhook_intent", plan)
	portalctx.ClearMembershipCaches(h.cache, target.ID)
	return nil
}
