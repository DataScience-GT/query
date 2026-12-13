package stripe

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	stripego "github.com/stripe/stripe-go/v87"

	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/membership"
	"github.com/DataScience-GT/query/sites/backend/internal/metrics"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc"
)

// mockID is the random part of a mock id: crypto.randomUUID() without its dashes.
func mockID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// onOrigin reports whether url is on the site's origin. The match is on the text
// and no further than the origin: a parser that reads the URL could read it
// differently from the browser that follows it (https://evil.test\@site.test is
// evil.test to a browser), and what follows the origin must end the host.
func onOrigin(url, origin string) bool {
	rest, ok := strings.CutPrefix(url, origin)
	return ok && (rest == "" || strings.ContainsRune("/?#", rune(rest[0])))
}

func planLabel(plan membership.Plan) string {
	if plan == membership.Semester {
		return "one semester"
	}
	return "one year"
}

func bootcampFlag(bootcamp bool) string {
	if bootcamp {
		return "true"
	}
	return "false"
}

// CreateCheckoutSession is a hosted Checkout Session for a membership. In mock mode
// it records a paid payment and grants the membership at once, and answers with the
// return URL.
func (s *Service) CreateCheckoutSession(ctx context.Context, req *connect.Request[queryv1.StripeServiceCreateCheckoutSessionRequest]) (*connect.Response[queryv1.StripeServiceCreateCheckoutSessionResponse], error) {
	m := req.Msg
	plan := membership.ReadPlan(m.Plan)
	// Stripe sends the buyer back to this URL, and the mock flow redirects there
	// directly: anything but our own origin is an open redirect.
	if !onOrigin(m.ReturnUrl, s.cfg.SiteOrigin) {
		return nil, rpc.Refuse(connect.CodeInvalidArgument, "That return address is not allowed.")
	}
	userID := rpc.CallerFrom(ctx).ID
	u, err := s.user(ctx, s.q, userID)
	if err != nil {
		return nil, err
	}
	if u.email == "" {
		return nil, rpc.Refuse(connect.CodeFailedPrecondition, "User must have an email address to checkout.")
	}
	price := membership.PriceForCents(m.Bootcamp, plan)

	// Checked before the key, so local development needs no Stripe key at all.
	if s.cfg.Mock {
		return s.mockCheckout(ctx, userID, u, m, plan, price)
	}

	client, err := s.requireStripe(ctx, userID)
	if err != nil {
		return nil, err
	}
	name, description := "DS@GT Membership", "Membership to Data Science at Georgia Tech for "+planLabel(plan)
	if m.Bootcamp {
		name, description = "DS@GT Membership + Bootcamp", description+", including bootcamp access"
	}
	session, err := client.V1CheckoutSessions.Create(ctx, &stripego.CheckoutSessionCreateParams{
		// No payment_method_types on purpose: pinning it to card disables dynamic
		// payment methods, so Link, Cash App and wallets never appear at checkout.
		LineItems: []*stripego.CheckoutSessionCreateLineItemParams{{
			PriceData: &stripego.CheckoutSessionCreateLineItemPriceDataParams{
				Currency:    stripego.String("usd"),
				ProductData: &stripego.CheckoutSessionCreateLineItemPriceDataProductDataParams{Name: &name, Description: &description},
				// From the shared pricing module, so this cannot drift from what
				// CreatePaymentIntent charges or the portal quotes.
				UnitAmount: stripego.Int64(int64(price)),
			},
			Quantity: stripego.Int64(1),
		}},
		Mode:          stripego.String(string(stripego.CheckoutSessionModePayment)),
		SuccessURL:    stripego.String(m.ReturnUrl + "?payment=success&session_id={CHECKOUT_SESSION_ID}"),
		CancelURL:     stripego.String(m.ReturnUrl + "?payment=cancelled"),
		CustomerEmail: &u.email,
		Metadata: map[string]string{
			"userId":   userID,
			"bootcamp": bootcampFlag(m.Bootcamp),
			// Read back by the webhook: what expiry was paid for is decided here, never
			// by whatever the browser claims later.
			"plan": string(plan),
		},
	})
	if err != nil {
		// Generic error for every Stripe failure: the response must not leak whether
		// the key is missing, invalid or in the wrong mode.
		securityEvent(ctx, userID, fmt.Sprintf("Stripe error: %v", err))
		return nil, unavailable(msgTempUnavailable)
	}
	res := &queryv1.StripeServiceCreateCheckoutSessionResponse{}
	if session.URL != "" {
		res.Url = &session.URL
	}
	return connect.NewResponse(res), nil
}

// mockCheckout records a paid payment and grants what it bought, with no money
// moving.
func (s *Service) mockCheckout(ctx context.Context, userID string, u user, m *queryv1.StripeServiceCreateCheckoutSessionRequest, plan membership.Plan, price int32) (*connect.Response[queryv1.StripeServiceCreateCheckoutSessionResponse], error) {
	sessionID := "cs_mock_" + mockID()
	first, last := splitOnSpace(nameOrMember(u), false)
	metadata, _ := json.Marshal(struct {
		UserID   string `json:"userId"`
		Bootcamp string `json:"bootcamp"`
		Plan     string `json:"plan"`
	}{userID, bootcampFlag(m.Bootcamp), string(plan)})
	now := s.stamp()

	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		err := dbq.New(tx).StripeInsertSessionPayment(ctx, dbq.StripeInsertSessionPaymentParams{
			StripeSessionID:       sessionID,
			StripeCustomerID:      ptr("cus_mock_123"),
			StripePaymentIntentID: ptr("pi_mock_123"),
			CustomerEmail:         strings.ToLower(u.email),
			CustomerName:          ptr(nameOrMember(u)),
			AmountTotal:           &price,
			Currency:              ptr("usd"),
			PaymentStatus:         "paid",
			LinkedUserID:          &userID,
			LinkedAt:              &now,
			Metadata:              ptr(string(metadata)),
		})
		if err != nil {
			return err
		}
		return s.grant(ctx, tx, membership.Grant{UserID: userID, FirstName: first, LastName: last, BootcampMember: m.Bootcamp, Plan: plan})
	})
	if err != nil {
		return nil, err
	}
	clearCaches(ctx, userID)

	separator := "?"
	if strings.Contains(m.ReturnUrl, "?") {
		separator = "&"
	}
	url := m.ReturnUrl + separator + "payment=success&session_id=" + sessionID
	return connect.NewResponse(&queryv1.StripeServiceCreateCheckoutSessionResponse{Url: &url}), nil
}

func ptr[T any](v T) *T { return &v }

// cents is an amount Stripe reports as the int32 the column holds. Every caller has
// checked it against the membership ceiling first.
func cents(n int64) int32 {
	return int32(n) //nolint:gosec // Bounded by MaxMembershipChargeCents.
}

// CreatePaymentIntent is the intent behind the embedded payment form.
func (s *Service) CreatePaymentIntent(ctx context.Context, req *connect.Request[queryv1.StripeServiceCreatePaymentIntentRequest]) (*connect.Response[queryv1.StripeServiceCreatePaymentIntentResponse], error) {
	m := req.Msg
	plan := membership.ReadPlan(m.Plan)
	userID := rpc.CallerFrom(ctx).ID
	u, err := s.user(ctx, s.q, userID)
	if err != nil {
		return nil, err
	}
	if u.email == "" {
		return nil, rpc.Refuse(connect.CodeFailedPrecondition, "User must have an email address to checkout.")
	}

	// A member with a year still on it buys the bootcamp alone. Decided from their
	// own row, never an input flag: otherwise a non-member could ask for add-on
	// pricing and get bootcamp access for $10.
	term, err := s.q.StripeMemberTerm(ctx, userID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	membershipActive := term.IsActive && term.MembershipEndDate != nil && term.MembershipEndDate.After(s.now())
	addOnOnly := m.Bootcamp && membershipActive
	amount := membership.PriceForCents(m.Bootcamp, plan)
	if addOnOnly {
		amount = membership.BootcampAddonCents
	}

	// Counted where the price is decided, so the dashboard's plan mix is what the
	// server charged rather than what a client asked for.
	metrics.PaymentIntents.WithLabelValues(string(plan), bootcampFlag(m.Bootcamp), bootcampFlag(addOnOnly)).Inc()

	// Checked before the key, matching CreateCheckoutSession.
	if s.cfg.Mock {
		// Purchase kind rides in the id: a mock intent is stored nowhere for confirm
		// to look up, so otherwise only the bundle is testable. The plan rides along
		// too, since a mock semester purchase granting a year would hide the bug.
		kind := ""
		if addOnOnly {
			kind = "addon_"
		} else if plan == membership.Semester {
			kind = "sem_"
		}
		id := "pi_mock_" + kind + mockID()
		publishable := s.cfg.PublishableKey
		if publishable == "" {
			publishable = "pk_test_mock"
		}
		return connect.NewResponse(&queryv1.StripeServiceCreatePaymentIntentResponse{
			ClientSecret:        "mock_pi_secret",
			MockPaymentIntentId: &id,
			PublishableKey:      publishable,
			IsMock:              true,
			Amount:              amount,
			AddOnOnly:           addOnOnly,
		}), nil
	}

	client, err := s.requireStripe(ctx, userID)
	if err != nil {
		return nil, err
	}
	var description, kind string
	switch {
	case addOnOnly:
		description = fmt.Sprintf("DS@GT Bootcamp — one semester (%s)", membership.FormatCents(amount))
	case m.Bootcamp:
		description = fmt.Sprintf("DS@GT Membership (%s) + Bootcamp (%s)", planLabel(plan), membership.FormatCents(amount))
	default:
		description = fmt.Sprintf("DS@GT Membership — %s (%s)", planLabel(plan), membership.FormatCents(amount))
	}
	kind = membershipType
	if addOnOnly {
		kind = membership.BootcampAddonType
	}
	intent, err := client.V1PaymentIntents.Create(ctx, &stripego.PaymentIntentCreateParams{
		Amount:       stripego.Int64(int64(amount)),
		Currency:     stripego.String("usd"),
		ReceiptEmail: &u.email,
		Description:  &description,
		Metadata: map[string]string{
			"userId":    userID,
			"userEmail": u.email,
			// Every grant path reads this to tell a $10 add-on from a year.
			"type": kind,
			// And this to tell a year from a semester. The add-on extends neither, so it
			// carries the default and is ignored.
			"plan": string(plan),
			// Read back when the payment is recorded, so the bootcamp flag comes from
			// what was charged rather than from a client that could claim it.
			"bootcamp": bootcampFlag(m.Bootcamp),
		},
		AutomaticPaymentMethods: &stripego.PaymentIntentCreateAutomaticPaymentMethodsParams{Enabled: stripego.Bool(true)},
	})
	if err != nil {
		securityEvent(ctx, userID, fmt.Sprintf("Stripe PaymentIntent error: %v", err))
		return nil, unavailable(msgTempUnavailable)
	}
	return connect.NewResponse(&queryv1.StripeServiceCreatePaymentIntentResponse{
		ClientSecret:   intent.ClientSecret,
		PublishableKey: s.cfg.PublishableKey,
		Amount:         amount,
		AddOnOnly:      addOnOnly,
	}), nil
}

// intent is the part of a PaymentIntent the confirm step reads. Mock mode builds
// one, so the mock flow goes through the same checks as a live one.
type intent struct {
	id, status, currency, customerID, receiptEmail string
	amount                                         int64
	metadata                                       map[string]string
}

func fromStripe(pi *stripego.PaymentIntent) intent {
	in := intent{id: pi.ID, status: string(pi.Status), currency: string(pi.Currency), receiptEmail: pi.ReceiptEmail, amount: pi.Amount, metadata: pi.Metadata}
	if pi.Customer != nil {
		in.customerID = pi.Customer.ID
	}
	return in
}

// mockIntent is the intent a mock id stands for. CreatePaymentIntent encodes the
// purchase in the id.
func mockIntent(id, userID string) intent {
	addOn := strings.HasPrefix(id, "pi_mock_addon_")
	plan := membership.Annual
	if strings.HasPrefix(id, "pi_mock_sem_") {
		plan = membership.Semester
	}
	amount, kind := membership.PriceForCents(false, plan), membershipType
	if addOn {
		amount, kind = membership.BootcampAddonCents, membership.BootcampAddonType
	}
	return intent{
		id: id, status: "succeeded", currency: "usd", amount: int64(amount),
		metadata: map[string]string{"userId": userID, "bootcamp": bootcampFlag(addOn), "plan": string(plan), "type": kind},
	}
}

// ConfirmMembershipAfterPayment records the intent the browser says succeeded, after
// asking Stripe, and grants the membership. Mock mode grants through this same
// method rather than a parallel branch, so local development exercises the
// production path: the same idempotency check, membership grant and cache eviction.
func (s *Service) ConfirmMembershipAfterPayment(ctx context.Context, req *connect.Request[queryv1.StripeServiceConfirmMembershipAfterPaymentRequest]) (*connect.Response[queryv1.StripeServiceConfirmMembershipAfterPaymentResponse], error) {
	userID := rpc.CallerFrom(ctx).ID
	id := req.Msg.PaymentIntentId

	var pi intent
	if s.cfg.Mock && strings.HasPrefix(id, "pi_mock_") {
		pi = mockIntent(id, userID)
	} else {
		// No key-mode check here: this path hands no publishable key to the client,
		// so the two cannot disagree.
		if s.cfg.Client == nil {
			return nil, unavailable("Payment service unavailable.")
		}
		got, err := s.cfg.Client.V1PaymentIntents.Retrieve(ctx, id, nil)
		if err != nil {
			return nil, err
		}
		pi = fromStripe(got)
	}
	if pi.status != "succeeded" {
		return nil, rpc.Refuse(connect.CodeInvalidArgument, fmt.Sprintf("Payment not yet complete (status: %s). Please wait and try again.", pi.status))
	}

	// Only an intent this server minted for this caller, for a membership or the
	// add-on, within the membership ceiling: the same gate the webhook and
	// ReconcileMyPayments apply. An intent with no userId (hosted Checkout, a payment
	// link, a Dashboard charge) once passed, and an absent plan granted a full year
	// for whatever it cost.
	kind := pi.metadata["type"]
	if pi.metadata["userId"] != userID || (kind != membershipType && kind != membership.BootcampAddonType) || pi.amount > membership.MaxMembershipChargeCents {
		securityEvent(ctx, userID, fmt.Sprintf("PaymentIntent refused: userId=%s type=%s amount=%d", metaOr(pi.metadata, "userId"), metaOr(pi.metadata, "type"), pi.amount))
		return nil, rpc.Refuse(connect.CodePermissionDenied, "Payment mismatch.")
	}

	u, err := s.user(ctx, s.q, userID)
	if err != nil {
		return nil, err
	}
	first, last := splitOnSpace(nameOrMember(u), true)
	// From the charged intent, not the client: the add-on is granted only if it was
	// actually paid for.
	g := membership.Grant{
		UserID: userID, FirstName: first, LastName: last,
		BootcampMember: pi.metadata["bootcamp"] == "true",
		AddOnOnly:      kind == membership.BootcampAddonType,
		Plan:           membership.ReadPlan(pi.metadata["plan"]),
	}

	// A grant that throws leaves a recorded payment and no membership. Reconcile can
	// repair it, but only once somebody knows to look, so count the failure rather
	// than only logging it.
	did, err := s.recordAndGrant(ctx, userID, u, pi, g)
	if err != nil {
		metrics.MembershipGrantFailures.WithLabelValues("confirm").Inc()
		return nil, err
	}
	if did {
		granted("confirm", g.Plan)
	}
	clearCaches(ctx, userID)
	return connect.NewResponse(&queryv1.StripeServiceConfirmMembershipAfterPaymentResponse{Success: true}), nil
}

// metaOr is a metadata value for a log line: "none" when the key is missing.
func metaOr(metadata map[string]string, key string) string {
	if v, ok := metadata[key]; ok {
		return v
	}
	return "none"
}

// recordAndGrant stores the intent under its session id and grants, or, for a
// payment that was recorded and never linked, links it and grants. It reports
// whether this call granted.
func (s *Service) recordAndGrant(ctx context.Context, userID string, u user, pi intent, g membership.Grant) (bool, error) {
	existing, err := s.q.StripePaymentByIntent(ctx, &pi.id)
	missing := errors.Is(err, pgx.ErrNoRows)
	if err != nil && !missing {
		return false, err
	}
	if !missing && existing.LinkedUserID != nil {
		return false, nil
	}

	did := false
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		now := s.stamp()
		g := g
		if missing {
			// The webhook records the same intent under the same session id. If it
			// lands between the read above and this insert, it has already granted:
			// skip rather than surface the unique violation as a 500.
			id, err := q.StripeRecordIntent(ctx, recordIntent(pi, userID, u, now))
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
			g.PaymentID = id
		} else {
			// The link is the claim: a double submit must not grant twice, and every
			// grant extends from the current end date, so a second one is a free year.
			claimed, err := q.ClaimPayment(ctx, dbq.ClaimPaymentParams{ID: existing.ID, LinkedUserID: &userID, LinkedAt: &now})
			if err != nil {
				return err
			}
			if claimed == 0 {
				return nil
			}
			g.PaymentID = existing.ID
		}
		did = true
		return s.grant(ctx, tx, g)
	})
	return did && err == nil, err
}

// recordIntent is the row for an intent paid by userID, written the same way by the
// confirm step and by reconcile.
func recordIntent(pi intent, userID string, u user, now time.Time) dbq.StripeRecordIntentParams {
	email := pi.receiptEmail
	if email == "" {
		email = u.email
	}
	metadata, _ := json.Marshal(nilToEmpty(pi.metadata))
	return dbq.StripeRecordIntentParams{
		StripeSessionID:       "pi_" + pi.id,
		StripeCustomerID:      &pi.customerID,
		StripePaymentIntentID: &pi.id,
		CustomerEmail:         strings.ToLower(email),
		CustomerName:          ptr(nameOrMember(u)),
		AmountTotal:           ptr(cents(pi.amount)),
		Currency:              &pi.currency,
		LinkedUserID:          &userID,
		LinkedAt:              &now,
		Metadata:              ptr(string(metadata)),
	}
}

func nilToEmpty(m map[string]string) map[string]string {
	if m == nil {
		return map[string]string{}
	}
	return m
}
