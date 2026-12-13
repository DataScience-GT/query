// ports: packages/api/src/.internal-tests/stripe-payments.test.ts (availability, mock mode, confirming a live payment, input and account preconditions, what an outside payment buys, membership price, bootcamp add-on for an existing member)
package stripe_test

import (
	"fmt"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/membership"
	rpcstripe "github.com/DataScience-GT/query/apps/api/internal/rpc/stripe"
)

const (
	msgUnavailable = "Payment service is currently unavailable. Please try again later."
	msgTemporary   = "Payment service is temporarily unavailable. Please try again later."
	day            = 24 * time.Hour
)

// ports: stripe-payments.test.ts "reports unavailable when no secret key is configured".
// "recovers once the key appears" is dropped: it held getStripe() to not memoizing
// null, and the key is read once at startup here.
func TestNoSecretKeyReportsPaymentsUnavailable(t *testing.T) {
	t.Parallel()
	r := newRig(t, func(c *rpcstripe.Config) { c.Client, c.SecretKey = nil, "" })
	r.user(t, "u1", "u1@example.test", "Buzz Member")

	_, err := r.as("u1").CreatePaymentIntent(t.Context(), intentReq(false, ""))
	refused(t, "intent", err, connect.CodeUnavailable, msgUnavailable)
	_, err = r.as("u1").CreateCheckoutSession(t.Context(), checkout(returnURL, false, ""))
	refused(t, "checkout", err, connect.CodeUnavailable, msgUnavailable)
}

func TestConfigFromEnvReadsTheKeyAndKeepsMockModeToLocalRuns(t *testing.T) {
	t.Parallel()
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	for _, c := range []struct {
		name     string
		env      map[string]string
		mock     bool
		hasKey   bool
		origin   string
		wantMock string
	}{
		{"production with the flag set", map[string]string{"STRIPE_MOCK_MODE": "true", "AUTH_URL": "https://datasciencegt.org"}, false, false, "https://datasciencegt.org", ""},
		{"no AUTH_URL with the flag set", map[string]string{"STRIPE_MOCK_MODE": "true"}, false, false, "https://datasciencegt.org", ""},
		{"a local run with the flag set", map[string]string{"STRIPE_MOCK_MODE": "true", "AUTH_URL": "http://localhost:13017"}, true, false, "http://localhost:13017", ""},
		{"a local run without the flag", map[string]string{"AUTH_URL": "http://localhost:13017"}, false, false, "http://localhost:13017", ""},
		{"a flag that is not exactly true", map[string]string{"STRIPE_MOCK_MODE": "1", "AUTH_URL": "http://localhost:13017"}, false, false, "http://localhost:13017", ""},
		{"a key and an AUTH_URL with a path", map[string]string{"STRIPE_SECRET_KEY": "sk_test_x", "AUTH_URL": "https://query.example/portal/"}, false, true, "https://query.example", ""},
	} {
		cfg := rpcstripe.ConfigFromEnv(env(c.env))
		if cfg.Mock != c.mock || (cfg.Client != nil) != c.hasKey || cfg.SiteOrigin != c.origin {
			t.Errorf("%s: mock=%v client=%v origin=%q, want mock=%v key=%v origin=%q", c.name, cfg.Mock, cfg.Client != nil, cfg.SiteOrigin, c.mock, c.hasKey, c.origin)
		}
	}
}

// ports: stripe-payments.test.ts "with the mock flag set on a production build": a
// deployment whose AUTH_URL is not local reads the flag as off, whatever it says.
func TestMockFlagOnAProductionDeploymentMintsNothing(t *testing.T) {
	t.Parallel()
	cfg := rpcstripe.ConfigFromEnv(func(k string) string {
		return map[string]string{"STRIPE_MOCK_MODE": "true", "AUTH_URL": "https://datasciencegt.org"}[k]
	})
	r := newRig(t, func(c *rpcstripe.Config) { c.Mock, c.Client, c.SecretKey = cfg.Mock, nil, "" })
	r.user(t, "u1", "u1@example.test", "Buzz Member")

	_, err := r.as("u1").CreateCheckoutSession(t.Context(), checkout(returnURL, false, ""))
	refused(t, "checkout", err, connect.CodeUnavailable, msgUnavailable)
	if r.payments(t) != 0 {
		t.Error("a payment was recorded")
	}
	if _, ok := r.member(t, "u1"); ok {
		t.Error("a membership was granted")
	}
	_, err = r.as("u1").CreatePaymentIntent(t.Context(), intentReq(false, ""))
	refused(t, "intent", err, connect.CodeUnavailable, msgUnavailable)
}

var mockIntentID = regexp.MustCompile(`^pi_mock_[0-9a-f]{32}$`)

func TestMockPaymentIntentHandsBackAMockSecretWithoutTouchingStripe(t *testing.T) {
	t.Parallel()
	r := newRig(t, mock, func(c *rpcstripe.Config) { c.PublishableKey = "pk_test_local" })
	r.user(t, "u1", "u1@example.test", "Buzz Member")

	res, err := r.as("u1").CreatePaymentIntent(t.Context(), intentReq(false, ""))
	if err != nil {
		t.Fatal(err)
	}
	if res.Msg.ClientSecret != "mock_pi_secret" || res.Msg.PublishableKey != "pk_test_local" || !res.Msg.IsMock || res.Msg.Amount != 2500 || res.Msg.AddOnOnly {
		t.Errorf("response = %v", res.Msg)
	}
	// A unique id per call, so two developers (or two runs) do not collide on the
	// idempotency check of ConfirmMembershipAfterPayment.
	if !mockIntentID.MatchString(res.Msg.GetMockPaymentIntentId()) {
		t.Errorf("mock id = %q", res.Msg.GetMockPaymentIntentId())
	}
	if n := len(r.stripe.seen()); n != 0 {
		t.Errorf("%d requests reached Stripe", n)
	}
}

func TestMockPaymentIntentFallsBackToAPlaceholderPublishableKey(t *testing.T) {
	t.Parallel()
	r := newRig(t, mock, func(c *rpcstripe.Config) { c.PublishableKey = "" })
	r.user(t, "u1", "u1@example.test", "Buzz Member")
	res, err := r.as("u1").CreatePaymentIntent(t.Context(), intentReq(false, ""))
	if err != nil || res.Msg.PublishableKey != "pk_test_mock" || !res.Msg.IsMock {
		t.Errorf("response = %v, %v", res, err)
	}
}

// The whole point of mock mode: asserting the returned shape proves nothing about
// what was written, which is how a mock that wrote nothing once survived the suite.
func TestMockPaymentGrantsARealMembershipThroughTheConfirmPath(t *testing.T) {
	t.Parallel()
	r := newRig(t, mock)
	r.user(t, "u1", "u1@example.test", "Buzz Member")
	intent, err := r.as("u1").CreatePaymentIntent(t.Context(), intentReq(false, ""))
	if err != nil {
		t.Fatal(err)
	}
	id := intent.Msg.GetMockPaymentIntentId()

	res, err := r.as("u1").ConfirmMembershipAfterPayment(t.Context(), confirmReq(id))
	if err != nil || !res.Msg.Success {
		t.Fatalf("confirm = %v, %v", res, err)
	}
	// A payment row under the same synthetic session id the webhook uses, so the two
	// settle each other's race.
	if n := r.count(t, `SELECT count(*)::int FROM stripe_payment WHERE stripe_session_id = $1 AND linked_user_id = 'u1' AND payment_status = 'paid'`, "pi_"+id); n != 1 {
		t.Errorf("payment rows = %d", n)
	}
	if m, ok := r.member(t, "u1"); !ok || !m.IsActive || m.FirstName != "Buzz" || m.LastName != "Member" {
		t.Errorf("member = %+v, %v", m, ok)
	}
}

func TestConfirmRefusesAMockIntentIdWhenNotInMockMode(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "u1", "u1@example.test", "Buzz Member")
	_, err := r.as("u1").ConfirmMembershipAfterPayment(t.Context(), confirmReq("pi_mock_deadbeefdeadbeefdeadbeefdeadbeef"))
	if err == nil {
		t.Fatal("a mock intent was honoured")
	}
	if r.payments(t) != 0 {
		t.Error("a payment was recorded")
	}
	if _, ok := r.member(t, "u1"); ok {
		t.Error("a membership was granted")
	}
}

func TestMockCheckoutSessionCompletesAndReturnsASuccessURL(t *testing.T) {
	t.Parallel()
	r := newRig(t, mock)
	r.user(t, "u1", "U1@example.test", "Buzz Member")

	res, err := r.as("u1").CreateCheckoutSession(t.Context(), checkout(returnURL, false, ""))
	if err != nil {
		t.Fatal(err)
	}
	if u := res.Msg.GetUrl(); !strings.HasPrefix(u, returnURL+"?payment=success&session_id=cs_mock_") {
		t.Errorf("url = %q", u)
	}
	res, err = r.as("u1").CreateCheckoutSession(t.Context(), checkout(returnURL+"?tab=membership", false, ""))
	if err != nil {
		t.Fatal(err)
	}
	// ports: stripe-payments.test.ts "appends the session with & when the return URL already has a query".
	if u := res.Msg.GetUrl(); !strings.Contains(u, "?tab=membership&payment=success&session_id=cs_mock_") {
		t.Errorf("url = %q", u)
	}
	var email, status, meta string
	err = r.pool.QueryRow(t.Context(), `SELECT customer_email, payment_status, metadata FROM stripe_payment ORDER BY created_at LIMIT 1`).Scan(&email, &status, &meta)
	if err != nil || email != "u1@example.test" || status != "paid" || meta != `{"userId":"u1","bootcamp":"false","plan":"annual"}` {
		t.Errorf("row = %q %q %q, %v", email, status, meta, err)
	}
}

// Stripe sends the buyer back to this URL, and the mock flow redirects there
// directly: anything but our own origin is an open redirect.
func TestCheckoutRefusesAReturnURLOnAnotherOrigin(t *testing.T) {
	t.Parallel()
	r := newRig(t, mock)
	r.user(t, "u1", "u1@example.test", "Buzz Member")
	for _, to := range []string{
		"https://evil.example/portal",
		"https://datasciencegt.org.evil.example/portal",
		"http://datasciencegt.org/portal",
		// What a browser reads as another host than the text suggests.
		`https://evil.example\@datasciencegt.org/portal`,
		"https://datasciencegt.org@evil.example/portal",
		"https://datasciencegt.org\t@evil.example/portal",
		" https://datasciencegt.org/portal",
		"https://datasciencegt.org:8443/portal",
		"HTTPS://EVIL.EXAMPLE/portal",
		"javascript:alert(1)",
	} {
		_, err := r.as("u1").CreateCheckoutSession(t.Context(), checkout(to, false, ""))
		if connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%q: err = %v, want invalid_argument", to, err)
		}
	}
	// The ones the request schema lets through are the origin's own to refuse.
	_, err := r.as("u1").CreateCheckoutSession(t.Context(), checkout("https://evil.example/portal", false, ""))
	refused(t, "foreign origin", err, connect.CodeInvalidArgument, "That return address is not allowed.")
	_, err = r.as("u1").CreateCheckoutSession(t.Context(), checkout("http://datasciencegt.org/portal", false, ""))
	refused(t, "http", err, connect.CodeInvalidArgument, "That return address is not allowed.")
	if r.payments(t) != 0 {
		t.Error("a payment was recorded")
	}
	// The origin itself, with or without a path, a query or a fragment, is allowed.
	for _, to := range []string{siteOrigin, siteOrigin + "/", siteOrigin + "?x=1", siteOrigin + "#top", returnURL + "/deep?x=1#y"} {
		if _, err := r.as("u1").CreateCheckoutSession(t.Context(), checkout(to, false, "")); err != nil {
			t.Errorf("%q: %v", to, err)
		}
	}
}

func TestCheckoutRejectsAReturnURLThatIsNotAURL(t *testing.T) {
	t.Parallel()
	r := newRig(t, mock)
	r.user(t, "u1", "u1@example.test", "Buzz Member")
	_, err := r.as("u1").CreateCheckoutSession(t.Context(), checkout("not-a-url", false, ""))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("err = %v", err)
	}
	_, err = r.as("u1").CreateCheckoutSession(t.Context(), checkout(returnURL, false, "decade"))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("plan: err = %v", err)
	}
}

func TestCheckoutRefusesAUserWithNoEmailOnFile(t *testing.T) {
	t.Parallel()
	r := newRig(t, mock)
	r.user(t, "u1", "", "No Email")
	_, err := r.as("u1").CreateCheckoutSession(t.Context(), checkout(returnURL, false, ""))
	refused(t, "checkout", err, connect.CodeFailedPrecondition, "User must have an email address to checkout.")
	_, err = r.as("u1").CreatePaymentIntent(t.Context(), intentReq(false, ""))
	refused(t, "intent", err, connect.CodeFailedPrecondition, "User must have an email address to checkout.")
}

func TestPaymentMethodsRequireASignedInUser(t *testing.T) {
	t.Parallel()
	r := newRig(t, mock)
	_, err := r.as("").CreateCheckoutSession(t.Context(), checkout(returnURL, false, ""))
	if connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Errorf("err = %v", err)
	}
}

// What a payment made outside the portal buys. A payment link or a Dashboard charge
// carries no metadata saying what it was for, so before this every such session
// under the ceiling granted a full year, because an absent plan reads as annual.
func TestWhatAnOutsidePaymentBuys(t *testing.T) {
	t.Parallel()
	at := func(n int32) *int32 { return &n }
	for _, c := range []struct {
		name  string
		cents *int32
		want  *membership.Entitlement
	}{
		{"the annual price grants the year", at(membership.MembershipCents), &membership.Entitlement{Plan: membership.Annual}},
		{"the semester price grants a semester", at(membership.SemesterMembershipCents), &membership.Entitlement{Plan: membership.Semester}},
		{"the bundle price grants the year plus the bootcamp", at(membership.MembershipCents + membership.BootcampAddonCents), &membership.Entitlement{Plan: membership.Annual, Bootcamp: true}},
		// The whole point of the flag: $10 must not buy a membership year.
		{"the add-on price grants the bootcamp alone, never a year", at(membership.BootcampAddonCents), &membership.Entitlement{Plan: membership.Annual, Bootcamp: true, AddOnOnly: true}},
		{"an amount we do not sell grants nothing: $1", at(100), nil},
		{"an amount we do not sell grants nothing: $20", at(2000), nil},
		{"an amount we do not sell grants nothing: $99.99", at(9999), nil},
		{"an absent amount grants nothing", nil, nil},
	} {
		got := membership.EntitlementForCents(c.cents)
		if (got == nil) != (c.want == nil) || (got != nil && *got != *c.want) {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}
	// A semester plus the add-on costs exactly what a year costs, so an outside
	// payment of that amount is genuinely ambiguous. It resolves to the year: the
	// reading that cannot short-change someone who did buy one.
	if membership.SemesterMembershipCents+membership.BootcampAddonCents != membership.MembershipCents {
		t.Fatal("the prices no longer collide")
	}
	if e := membership.EntitlementForCents(at(membership.MembershipCents)); e == nil || e.Plan != membership.Annual {
		t.Errorf("the ambiguous amount = %+v", e)
	}
}

// Reads from the shared pricing module rather than a literal, so this cannot drift
// from what the portal quotes the way $15 vs $25 once did.
func TestMockCheckoutRecordsTheMembershipPrice(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name     string
		bootcamp bool
		plan     string
		want     int
	}{
		{"annual", false, "", membership.MembershipCents},
		{"with the bootcamp on top", true, "annual", membership.MembershipCents + membership.BootcampAddonCents},
		{"the semester price for the semester plan", false, "semester", membership.SemesterMembershipCents},
		{"the semester with the bootcamp", true, "semester", membership.SemesterMembershipCents + membership.BootcampAddonCents},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, mock)
			r.user(t, "u1", "u1@example.test", "Buzz Member")
			if _, err := r.as("u1").CreateCheckoutSession(t.Context(), checkout(returnURL, c.bootcamp, c.plan)); err != nil {
				t.Fatal(err)
			}
			if n := r.count(t, `SELECT amount_total FROM stripe_payment`); n != c.want {
				t.Errorf("amount = %d, want %d", n, c.want)
			}
		})
	}
}

// The add-on is a flat fee on either plan: the bootcamp runs one semester whichever
// membership is underneath it.
func TestPaymentIntentAddsTheSameBootcampFeeOnTheSemesterPlan(t *testing.T) {
	t.Parallel()
	r := newRig(t, mock)
	r.user(t, "u1", "u1@example.test", "Buzz Member")
	res, err := r.as("u1").CreatePaymentIntent(t.Context(), intentReq(true, "semester"))
	if err != nil || res.Msg.Amount != membership.SemesterMembershipCents+membership.BootcampAddonCents {
		t.Errorf("amount = %v, %v", res, err)
	}
}

// $15 must not buy the year $25 buys.
func TestSemesterPlanGrantsASemesterNotAYear(t *testing.T) {
	t.Parallel()
	r := newRig(t, mock)
	r.user(t, "u1", "u1@example.test", "Buzz Member")
	intent, err := r.as("u1").CreatePaymentIntent(t.Context(), intentReq(false, "semester"))
	if err != nil {
		t.Fatal(err)
	}
	id := intent.Msg.GetMockPaymentIntentId()
	if !strings.HasPrefix(id, "pi_mock_sem_") {
		t.Fatalf("mock id = %q", id)
	}
	if _, err := r.as("u1").ConfirmMembershipAfterPayment(t.Context(), confirmReq(id)); err != nil {
		t.Fatal(err)
	}
	m, ok := r.member(t, "u1")
	if !ok || m.EndDate == nil || !m.EndDate.Before(time.Now().Add(365*day)) || !m.EndDate.After(time.Now()) {
		t.Errorf("member = %+v, %v", m, ok)
	}
	if n := r.count(t, `SELECT amount_total FROM stripe_payment`); n != membership.SemesterMembershipCents {
		t.Errorf("amount = %d", n)
	}
}

// Add-on or bundle is decided from the caller's own membership row, never an
// input: otherwise a non-member buys bootcamp access for $10.
func TestBootcampAddOnForAnExistingMember(t *testing.T) {
	t.Parallel()
	setup := func(t *testing.T, end *time.Time) *rig {
		r := newRig(t, mock)
		r.user(t, "u1", "u1@example.test", "Buzz Member")
		if end != nil {
			r.exec(t, `INSERT INTO member (user_id, first_name, last_name, is_active, membership_start_date, membership_end_date, renewal_count)
				VALUES ('u1', 'Buzz', 'Member', true, $1, $2, 1)`, end.Add(-365*day), *end)
		}
		return r
	}
	yearLeft, lapsed := time.Now().Add(300*day), time.Now().Add(-day)

	t.Run("charges the add-on alone when the year is still running", func(t *testing.T) {
		t.Parallel()
		res, err := setup(t, &yearLeft).as("u1").CreatePaymentIntent(t.Context(), intentReq(true, ""))
		if err != nil || !res.Msg.AddOnOnly || res.Msg.Amount != membership.BootcampAddonCents {
			t.Errorf("response = %v, %v", res, err)
		}
	})
	t.Run("charges the bundle when the caller is not a member", func(t *testing.T) {
		t.Parallel()
		res, err := setup(t, nil).as("u1").CreatePaymentIntent(t.Context(), intentReq(true, ""))
		if err != nil || res.Msg.AddOnOnly || res.Msg.Amount != membership.MembershipCents+membership.BootcampAddonCents {
			t.Errorf("response = %v, %v", res, err)
		}
	})
	// A lapsed member is buying their way back in, so they owe the year too.
	t.Run("charges the bundle when the membership has run out", func(t *testing.T) {
		t.Parallel()
		res, err := setup(t, &lapsed).as("u1").CreatePaymentIntent(t.Context(), intentReq(true, ""))
		if err != nil || res.Msg.AddOnOnly || res.Msg.Amount != membership.MembershipCents+membership.BootcampAddonCents {
			t.Errorf("response = %v, %v", res, err)
		}
	})
	// The whole bug: $10 buys a semester, not a second year.
	t.Run("stamps the term without extending the membership", func(t *testing.T) {
		t.Parallel()
		r := setup(t, &yearLeft)
		before, _ := r.member(t, "u1")
		intent, err := r.as("u1").CreatePaymentIntent(t.Context(), intentReq(true, ""))
		if err != nil {
			t.Fatal(err)
		}
		id := intent.Msg.GetMockPaymentIntentId()
		if !strings.HasPrefix(id, "pi_mock_addon_") {
			t.Fatalf("mock id = %q", id)
		}
		if _, err := r.as("u1").ConfirmMembershipAfterPayment(t.Context(), confirmReq(id)); err != nil {
			t.Fatal(err)
		}
		after, _ := r.member(t, "u1")
		if !after.BootcampMember || after.BootcampTerm == nil || *after.BootcampTerm != membership.CurrentTerm(time.Now()) {
			t.Errorf("not stamped: %+v", after)
		}
		if after.RenewalCount != before.RenewalCount || !after.EndDate.Equal(*before.EndDate) {
			t.Errorf("the year moved: before %+v, after %+v", before, after)
		}
		if n := r.count(t, `SELECT count(*)::int FROM membership_history`); n != 0 {
			t.Errorf("history rows = %d", n)
		}
		// And the $10 is what got recorded, not $35.
		if n := r.count(t, `SELECT amount_total FROM stripe_payment`); n != membership.BootcampAddonCents {
			t.Errorf("amount = %d", n)
		}
	})
}

// A live intent is only honoured if this server minted it for the caller, for a
// membership or the add-on, within the membership ceiling. An intent with no userId
// (hosted Checkout, a payment link, a Dashboard charge) used to pass, and an absent
// plan granted a full year.
func TestConfirmingALivePayment(t *testing.T) {
	t.Parallel()
	meta := func(m map[string]string) map[string]string { return m }
	own := map[string]string{"userId": "u1", "type": "membership", "plan": "annual"}

	t.Run("grants the caller's own membership intent", func(t *testing.T) {
		t.Parallel()
		r := newRig(t)
		r.user(t, "u1", "u1@example.test", "Buzz Member")
		r.stripe.setIntent("pi_live_1", "succeeded", 2500, own, map[string]any{"receipt_email": "Receipt@Example.test", "customer": "cus_9"})

		res, err := r.as("u1").ConfirmMembershipAfterPayment(t.Context(), confirmReq("pi_live_1"))
		if err != nil || !res.Msg.Success {
			t.Fatalf("confirm = %v, %v", res, err)
		}
		var email, customer, currency string
		var amount int
		err = r.pool.QueryRow(t.Context(), `SELECT customer_email, stripe_customer_id, currency, amount_total FROM stripe_payment WHERE stripe_session_id = 'pi_pi_live_1'`).Scan(&email, &customer, &currency, &amount)
		if err != nil || email != "receipt@example.test" || customer != "cus_9" || currency != "usd" || amount != 2500 {
			t.Errorf("row = %q %q %q %d, %v", email, customer, currency, amount, err)
		}
		if m, ok := r.member(t, "u1"); !ok || !m.IsActive {
			t.Errorf("member = %+v, %v", m, ok)
		}
	})

	refusedIntent := func(t *testing.T, status string, amount int, metadata map[string]string) {
		t.Helper()
		r := newRig(t)
		r.user(t, "u1", "u1@example.test", "Buzz Member")
		r.stripe.setIntent("pi_live_1", status, amount, metadata, nil)
		_, err := r.as("u1").ConfirmMembershipAfterPayment(t.Context(), confirmReq("pi_live_1"))
		refused(t, "confirm", err, connect.CodePermissionDenied, "Payment mismatch.")
		if r.payments(t) != 0 {
			t.Error("a payment was recorded")
		}
		if _, ok := r.member(t, "u1"); ok {
			t.Error("a membership was granted")
		}
	}
	t.Run("refuses an intent that carries no userId", func(t *testing.T) {
		t.Parallel()
		refusedIntent(t, "succeeded", 2500, meta(map[string]string{}))
	})
	t.Run("refuses another user's intent", func(t *testing.T) {
		t.Parallel()
		refusedIntent(t, "succeeded", 2500, meta(map[string]string{"userId": "someone_else", "type": "membership"}))
	})
	t.Run("refuses an intent that is not a membership", func(t *testing.T) {
		t.Parallel()
		refusedIntent(t, "succeeded", 2500, meta(map[string]string{"userId": "u1", "type": "donation"}))
	})
	t.Run("refuses an amount over the membership ceiling", func(t *testing.T) {
		t.Parallel()
		refusedIntent(t, "succeeded", 1_000_000, own)
	})

	t.Run("refuses an intent that has not succeeded", func(t *testing.T) {
		t.Parallel()
		r := newRig(t)
		r.user(t, "u1", "u1@example.test", "Buzz Member")
		r.stripe.setIntent("pi_live_1", "processing", 2500, own, nil)
		_, err := r.as("u1").ConfirmMembershipAfterPayment(t.Context(), confirmReq("pi_live_1"))
		refused(t, "confirm", err, connect.CodeInvalidArgument, "Payment not yet complete (status: processing). Please wait and try again.")
	})

	// The webhook records the same intent under the same session id. Losing that race
	// is not an error: the webhook has already granted.
	t.Run("does not grant twice when the webhook recorded it first", func(t *testing.T) {
		t.Parallel()
		r := newRig(t)
		r.user(t, "u1", "u1@example.test", "Buzz Member")
		r.stripe.setIntent("pi_live_1", "succeeded", 2500, own, nil)
		// The row is there under the session id but not yet under the intent id, which
		// is what the confirm call sees between its read and its insert.
		r.exec(t, `INSERT INTO stripe_payment (stripe_session_id, customer_email, payment_status) VALUES ('pi_pi_live_1', 'u1@example.test', 'paid')`)

		res, err := r.as("u1").ConfirmMembershipAfterPayment(t.Context(), confirmReq("pi_live_1"))
		if err != nil || !res.Msg.Success {
			t.Fatalf("confirm = %v, %v", res, err)
		}
		if _, ok := r.member(t, "u1"); ok {
			t.Error("a membership was granted")
		}
		if r.payments(t) != 1 {
			t.Errorf("payments = %d", r.payments(t))
		}
	})

	// A recorded-but-unlinked payment is linked and granted here. The link is the
	// claim: a double submit that loses it must not grant a second year.
	t.Run("links and grants a recorded payment nobody has linked", func(t *testing.T) {
		t.Parallel()
		r := newRig(t)
		r.user(t, "u1", "u1@example.test", "Buzz Member")
		r.stripe.setIntent("pi_live_1", "succeeded", 2500, own, nil)
		id := r.payment(t, "pi_live_1", "u1@example.test", 2500, nil)
		r.exec(t, `UPDATE stripe_payment SET stripe_payment_intent_id = 'pi_live_1' WHERE id = $1`, id)

		if _, err := r.as("u1").ConfirmMembershipAfterPayment(t.Context(), confirmReq("pi_live_1")); err != nil {
			t.Fatal(err)
		}
		if r.linkedTo(t, id) != "u1" {
			t.Error("the payment was not linked")
		}
		if m, ok := r.member(t, "u1"); !ok || !m.IsActive {
			t.Errorf("member = %+v, %v", m, ok)
		}
	})
	t.Run("grants nothing for a payment somebody else has linked", func(t *testing.T) {
		t.Parallel()
		r := newRig(t)
		r.user(t, "u1", "u1@example.test", "Buzz Member")
		r.user(t, "u2", "u2@example.test", "Other Person")
		r.stripe.setIntent("pi_live_1", "succeeded", 2500, own, nil)
		id := r.payment(t, "pi_live_1", "u1@example.test", 2500, nil)
		r.exec(t, `UPDATE stripe_payment SET stripe_payment_intent_id = 'pi_live_1', linked_user_id = 'u2' WHERE id = $1`, id)

		res, err := r.as("u1").ConfirmMembershipAfterPayment(t.Context(), confirmReq("pi_live_1"))
		if err != nil || !res.Msg.Success {
			t.Fatalf("confirm = %v, %v", res, err)
		}
		if _, ok := r.member(t, "u1"); ok {
			t.Error("a membership was granted")
		}
	})

	t.Run("answers unavailable with no key and an unexpected error for an unknown intent", func(t *testing.T) {
		t.Parallel()
		r := newRig(t)
		r.user(t, "u1", "u1@example.test", "Buzz Member")
		_, err := r.as("u1").ConfirmMembershipAfterPayment(t.Context(), confirmReq("pi_nobody"))
		refused(t, "unknown", err, connect.CodeInternal, "An unexpected error occurred")

		r = newRig(t, func(c *rpcstripe.Config) { c.Client, c.SecretKey = nil, "" })
		r.user(t, "u1", "u1@example.test", "Buzz Member")
		_, err = r.as("u1").ConfirmMembershipAfterPayment(t.Context(), confirmReq("pi_live_1"))
		refused(t, "no key", err, connect.CodeUnavailable, "Payment service unavailable.")
	})
}

// A double submit, a retry and the webhook all land at once: the payment is granted a
// year once, not once per call.
func TestConfirmingTheSamePaymentTogetherGrantsItOnce(t *testing.T) {
	t.Parallel()
	for _, recorded := range []bool{false, true} {
		t.Run(fmt.Sprintf("recorded first %v", recorded), func(t *testing.T) {
			t.Parallel()
			r := newRig(t)
			r.user(t, "u1", "u1@example.test", "Buzz Member")
			r.stripe.setIntent("pi_live_1", "succeeded", 2500, map[string]string{"userId": "u1", "type": "membership"}, nil)
			if recorded {
				id := r.payment(t, "pi_live_1", "u1@example.test", 2500, nil)
				r.exec(t, `UPDATE stripe_payment SET stripe_payment_intent_id = 'pi_live_1' WHERE id = $1`, id)
			}
			var wg sync.WaitGroup
			for range 8 {
				wg.Go(func() {
					if _, err := r.as("u1").ConfirmMembershipAfterPayment(t.Context(), confirmReq("pi_live_1")); err != nil {
						t.Error(err)
					}
				})
			}
			wg.Wait()
			if m, ok := r.member(t, "u1"); !ok || m.RenewalCount != 0 {
				t.Errorf("member = %+v, %v: a grant ran more than once", m, ok)
			}
			if n := r.count(t, `SELECT count(*)::int FROM membership_history`); n != 1 {
				t.Errorf("history rows = %d", n)
			}
		})
	}
}

// The Stripe requests carry what the TypeScript sent, which stripe-node encoded: the
// same form fields under the same API release. stripe-requests.json recorded them from stripe-node 23.1.0 at commit bf979588 (see golden_test.go).
func TestStripeIsCalledTheWayStripeNodeCalledIt(t *testing.T) {
	t.Parallel()
	golden := loadRequests(t)
	run := map[string]func(t *testing.T, r *rig){
		"checkout session, annual": func(t *testing.T, r *rig) {
			_, err := r.as("user_1").CreateCheckoutSession(t.Context(), checkout(returnURL, false, "annual"))
			if err != nil {
				t.Fatal(err)
			}
		},
		"checkout session, semester with the bootcamp": func(t *testing.T, r *rig) {
			_, err := r.as("user_1").CreateCheckoutSession(t.Context(), checkout(returnURL, true, "semester"))
			if err != nil {
				t.Fatal(err)
			}
		},
		"payment intent, annual": func(t *testing.T, r *rig) {
			if _, err := r.as("user_1").CreatePaymentIntent(t.Context(), intentReq(false, "annual")); err != nil {
				t.Fatal(err)
			}
		},
		"payment intent, annual with the bootcamp": func(t *testing.T, r *rig) {
			if _, err := r.as("user_1").CreatePaymentIntent(t.Context(), intentReq(true, "annual")); err != nil {
				t.Fatal(err)
			}
		},
		"payment intent, the add-on alone": func(t *testing.T, r *rig) {
			r.exec(t, `INSERT INTO member (user_id, first_name, last_name, is_active, membership_start_date, membership_end_date)
				VALUES ('user_1', 'Buzz', 'Member', true, now() - interval '60 days', now() + interval '300 days')`)
			if _, err := r.as("user_1").CreatePaymentIntent(t.Context(), intentReq(true, "annual")); err != nil {
				t.Fatal(err)
			}
		},
		"retrieve a payment intent": func(t *testing.T, r *rig) {
			r.stripe.setIntent("pi_abc", "succeeded", 2500, map[string]string{}, nil)
			// Refused for its metadata, after the request this test is about.
			_, _ = r.as("user_1").ConfirmMembershipAfterPayment(t.Context(), confirmReq("pi_abc"))
		},
		"search a user's succeeded intents": func(t *testing.T, r *rig) {
			if _, err := r.as("user_1").ReconcileMyPayments(t.Context(), connect.NewRequest(&queryv1.StripeServiceReconcileMyPaymentsRequest{})); err != nil {
				t.Fatal(err)
			}
		},
	}
	if len(golden) != len(run) {
		t.Fatalf("%d recorded requests, %d cases", len(golden), len(run))
	}
	for _, g := range golden {
		t.Run(g.Name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t)
			r.user(t, "user_1", "member@gatech.edu", "Buzz Member")
			run[g.Name](t, r)
			seen := r.stripe.seen()
			if len(seen) != 1 {
				t.Fatalf("requests = %+v", seen)
			}
			got := seen[0]
			if got.Method != g.Method || got.Path != g.Path || release(got.Version) != release(g.Version) || fmt.Sprint(got.Form) != fmt.Sprint(g.Form) {
				t.Errorf("got  %+v\nwant %+v", got, g)
			}
		})
	}
}

// release is an API version's release name, "endive" in "2026-10-28.endive".
// Stripe changes nothing that breaks a caller within a release, and a stripe-go
// minor bump moves to its newest date.
func release(version string) string {
	_, name, _ := strings.Cut(version, ".")
	return name
}

func TestStripeFailuresReachTheMemberAsAGenericOutage(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "u1", "u1@example.test", "Buzz Member")
	r.stripe.createStatus = 500

	_, err := r.as("u1").CreateCheckoutSession(t.Context(), checkout(returnURL, false, ""))
	refused(t, "checkout", err, connect.CodeUnavailable, msgTemporary)
	_, err = r.as("u1").CreatePaymentIntent(t.Context(), intentReq(false, ""))
	refused(t, "intent", err, connect.CodeUnavailable, msgTemporary)
}

func TestLiveCheckoutAndIntentAnswerWhatStripeGave(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "u1", "u1@example.test", "Buzz Member")

	res, err := r.as("u1").CreateCheckoutSession(t.Context(), checkout(returnURL, false, ""))
	if err != nil || res.Msg.GetUrl() != "https://checkout.example/c/1" {
		t.Errorf("checkout = %v, %v", res, err)
	}
	r.stripe.sessionURL = nil
	res, err = r.as("u1").CreateCheckoutSession(t.Context(), checkout(returnURL, false, ""))
	if err != nil || res.Msg.Url != nil {
		t.Errorf("a session with no url = %v, %v", res, err)
	}
	intent, err := r.as("u1").CreatePaymentIntent(t.Context(), intentReq(false, ""))
	if err != nil || intent.Msg.ClientSecret != "pi_new_secret_abc" || intent.Msg.PublishableKey != "pk_test_local" || intent.Msg.IsMock || intent.Msg.MockPaymentIntentId != nil || intent.Msg.Amount != 2500 {
		t.Errorf("intent = %v, %v", intent, err)
	}
}

// Secret and publishable keys must be the same Stripe mode. An intent minted with a
// test secret cannot be confirmed by a live publishable key, and Stripe.js reports
// that as a vague client-side error.
func TestKeysOfDifferentModesAreRefusedBeforeStripeIsCalled(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		secret, publishable string
		ok                  bool
	}{
		{"sk_test_a", "pk_test_a", true},
		{"sk_live_a", "pk_live_a", true},
		{"rk_live_a", "pk_live_a", true},
		{"sk_test_a", "pk_live_a", false},
		{"sk_live_a", "pk_test_a", false},
		// A restricted live key is a live key, which matching only sk_ would read as test.
		{"rk_live_a", "pk_test_a", false},
		{"rk_test_a", "pk_live_a", false},
		{"sk_live_a", "", true},
	} {
		r := newRig(t, func(cfg *rpcstripe.Config) { cfg.SecretKey, cfg.PublishableKey = c.secret, c.publishable })
		r.user(t, "u1", "u1@example.test", "Buzz Member")
		_, err := r.as("u1").CreatePaymentIntent(t.Context(), intentReq(false, ""))
		if c.ok != (err == nil) {
			t.Errorf("%s with %s: err = %v", c.secret, c.publishable, err)
		}
		if !c.ok {
			refused(t, c.secret+" with "+c.publishable, err, connect.CodeUnavailable, msgUnavailable)
			if len(r.stripe.seen()) != 0 {
				t.Error("Stripe was called")
			}
		}
	}
}

func TestPaymentIntentsAreCountedByWhatWasCharged(t *testing.T) {
	// Not parallel: it checks the exact change in a process-wide counter that
	// other payment tests also move.
	// Not parallel: the counters are the process's, and a parallel test would move them.
	r := newRig(t, mock)
	r.user(t, "u1", "u1@example.test", "Buzz Member")
	c := metricsCounter("semester", "true", "false")
	before := counter(c)
	if _, err := r.as("u1").CreatePaymentIntent(t.Context(), intentReq(true, "semester")); err != nil {
		t.Fatal(err)
	}
	if got := counter(c) - before; got != 1 {
		t.Errorf("counted %v", got)
	}
}
