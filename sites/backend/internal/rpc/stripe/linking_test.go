// ports: packages/api/src/.internal-tests/payment-claims.db.test.ts (linkAccount, the attemptAutoLink cases of amount-checked claims), packages/api/src/.internal-tests/admin-link-payment.db.test.ts
package stripe_test

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	validate "buf.build/gen/go/bufbuild/protovalidate/protocolbuffers/go/buf/validate"
	"github.com/DataScience-GT/query/sites/backend/internal/cache"
	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/rpctest"
	rpcstripe "github.com/DataScience-GT/query/sites/backend/internal/rpc/stripe"
)

const msgNoPayment = "No payment found with that email. Please check the email you used during checkout."

func linkReq(first, last, email string) *connect.Request[queryv1.StripeServiceLinkAccountRequest] {
	return connect.NewRequest(&queryv1.StripeServiceLinkAccountRequest{FirstName: first, LastName: last, Email: email})
}

func autoReq() *connect.Request[queryv1.StripeServiceAttemptAutoLinkRequest] {
	return connect.NewRequest(&queryv1.StripeServiceAttemptAutoLinkRequest{})
}

func str(s string) *string { return &s }

// violations are the messages of the buf.validate.Violations detail of err.
func violations(err error) []string {
	var ce *connect.Error
	if !errors.As(err, &ce) {
		return nil
	}
	var out []string
	for _, d := range ce.Details() {
		if v, err := d.Value(); err == nil {
			if vs, ok := v.(*validate.Violations); ok {
				for _, violation := range vs.GetViolations() {
					out = append(out, violation.GetMessage())
				}
			}
		}
	}
	return out
}

func TestLinkAccountRefusesThePayerNameFromAnAccountWithAnotherEmail(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "mallory", "mallory@example.test", "User mallory")
	paid := r.payment(t, "la1", "victim1@example.test", 2500, nil)

	for _, names := range [][2]string{{"Ada", "Lovelace"}, {"Ada", "Ada"}} {
		_, err := r.as("mallory").LinkAccount(t.Context(), linkReq(names[0], names[1], "victim1@example.test"))
		refused(t, "link", err, connect.CodeNotFound, msgNoPayment)
	}
	if r.linkedTo(t, paid) != "" {
		t.Error("the payment was linked")
	}
	if _, ok := r.member(t, "mallory"); ok {
		t.Error("a member was created")
	}
}

func TestLinkAccountLinksForTheAccountWhoseEmailIsThePayerEmail(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "payer", "payer2@example.test", "User payer")
	paid := r.payment(t, "la2", "payer2@example.test", 2500, map[string]string{"plan": "annual"})

	res, err := r.as("payer").LinkAccount(t.Context(), linkReq(" Ada ", "Lovelace", "Payer2@Example.test"))
	if err != nil || !res.Msg.Success || res.Msg.Message != "Account linked successfully! You are now a member." {
		t.Fatalf("link = %v, %v", res, err)
	}
	if r.linkedTo(t, paid) != "payer" {
		t.Error("the payment was not linked")
	}
	m, ok := r.member(t, "payer")
	if !ok || !m.IsActive || m.FirstName != "Ada" || m.LastName != "Lovelace" {
		t.Errorf("member = %+v, %v", m, ok)
	}
	var first, last, email string
	err = r.pool.QueryRow(t.Context(), `SELECT provided_first_name, provided_last_name, provided_email FROM user_account_link WHERE user_id = 'payer'`).Scan(&first, &last, &email)
	if err != nil || first != "Ada" || last != "Lovelace" || email != "payer2@example.test" {
		t.Errorf("link row = %q %q %q, %v", first, last, email, err)
	}
}

func TestLinkAccountDoesNotGrantAPaymentWhoseAmountDoesNotMatchThePlan(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "payer", "payer3@example.test", "User payer")
	// $15 stamped "annual" is the semester price, not the year price.
	paid := r.payment(t, "la3", "payer3@example.test", 1500, map[string]string{"plan": "annual"})

	_, err := r.as("payer").LinkAccount(t.Context(), linkReq("Ada", "Lovelace", "payer3@example.test"))
	refused(t, "link", err, connect.CodeNotFound, msgNoPayment)
	if r.linkedTo(t, paid) != "" {
		t.Error("the payment was linked")
	}
	if _, ok := r.member(t, "payer"); ok {
		t.Error("a member was created")
	}
}

func TestLinkAccountReadsTheOwnershipProofLeniently(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	// The account's email differs from the payment's by case and white space only.
	r.user(t, "payer", " Payer@Example.test", "User payer")
	paid := r.payment(t, "p1", "payer@example.test", 2500, nil)
	if _, err := r.as("payer").LinkAccount(t.Context(), linkReq("Ada", "Lovelace", "payer@example.test")); err != nil {
		t.Fatal(err)
	}
	if r.linkedTo(t, paid) != "payer" {
		t.Error("the payment was not linked")
	}
}

func TestLinkAccountRefusesWhatCannotBeLinkedAgain(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "payer", "payer@example.test", "User payer")
	r.payment(t, "first", "payer@example.test", 2500, nil)
	r.payment(t, "second", "payer@example.test", 2500, nil)
	if _, err := r.as("payer").LinkAccount(t.Context(), linkReq("Ada", "Lovelace", "payer@example.test")); err != nil {
		t.Fatal(err)
	}
	_, err := r.as("payer").LinkAccount(t.Context(), linkReq("Ada", "Lovelace", "payer@example.test"))
	refused(t, "second link", err, connect.CodeInvalidArgument, "Your account is already linked to a payment.")
	if m, _ := r.member(t, "payer"); m.RenewalCount != 0 {
		t.Errorf("a second year was granted: %+v", m)
	}
}

func TestLinkAccountChecksItsInputTheWayZodDid(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "u1", "u1@example.test", "User u1")
	long := strings.Repeat("a", 101)
	for _, c := range []struct {
		name              string
		first, last, mail string
		want              []string
	}{
		{"blank names", "  ", " \t", "u1@example.test", []string{"Too small: expected string to have >=1 characters", "Too small: expected string to have >=1 characters"}},
		{"a name over 100 characters", long, "Lovelace", "u1@example.test", []string{"Too big: expected string to have <=100 characters"}},
		{"astral characters count as two", strings.Repeat("\U0001F600", 51), "Lovelace", "u1@example.test", []string{"Too big: expected string to have <=100 characters"}},
		{"not an email", "Ada", "Lovelace", "ada@", []string{"Invalid email address"}},
		{"an email with a space", "Ada", "Lovelace", "ada @example.test", []string{"Invalid email address"}},
	} {
		_, err := r.as("u1").LinkAccount(t.Context(), linkReq(c.first, c.last, c.mail))
		if connect.CodeOf(err) != connect.CodeInvalidArgument || !slices.Equal(violations(err), c.want) {
			t.Errorf("%s: err = %v, violations %q, want %q", c.name, err, violations(err), c.want)
		}
	}
	// 100 characters exactly, and 100 astral characters' worth of UTF-16, are fine.
	if _, err := r.as("u1").LinkAccount(t.Context(), linkReq(strings.Repeat("a", 100), strings.Repeat("\U0001F600", 50), "u1@example.test")); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("a valid request: err = %v", err)
	}
	if _, err := r.as("u1").LinkAccount(t.Context(), linkReq("Ada", "Lovelace", strings.Repeat("a", 250)+"@example.test")); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("an email over 255 characters: err = %v", err)
	}
}

// A $1 payment link or an odd Dashboard charge is skipped rather than linked, so it
// can neither be granted as a year nor use up the account's one link.
func TestAttemptAutoLinkGrantsNothingForAnAmountThatBuysNothing(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name     string
		amount   int
		metadata any
	}{
		{"one dollar, no metadata", 100, nil},
		{"one dollar, empty object", 100, map[string]string{}},
		{"ten dollars stamped annual", 1000, map[string]string{"plan": "annual"}},
		{"fifteen dollars stamped annual", 1500, map[string]string{"plan": "annual"}},
		{"twenty-five dollars stamped semester", 2500, map[string]string{"plan": "semester"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t)
			r.user(t, "u1", "u1@example.test", "User u1")
			paid := r.payment(t, "p1", "u1@example.test", c.amount, c.metadata)

			res, err := r.as("u1").AttemptAutoLink(t.Context(), autoReq())
			if err != nil || res.Msg.Success {
				t.Errorf("auto link = %v, %v", res, err)
			}
			if r.linkedTo(t, paid) != "" {
				t.Error("the payment was linked")
			}
			if _, ok := r.member(t, "u1"); ok {
				t.Error("a member was created")
			}
		})
	}
}

func TestAttemptAutoLinkStillGrantsAnExactAnnualPriceWithNoMetadata(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "u1", "u1@example.test", "Ada Lovelace")
	paid := r.payment(t, "exact", "u1@example.test", 2500, nil)

	res, err := r.as("u1").AttemptAutoLink(t.Context(), autoReq())
	if err != nil || !res.Msg.Success {
		t.Fatalf("auto link = %v, %v", res, err)
	}
	m, ok := r.member(t, "u1")
	if !ok || m.EndDate == nil || !m.EndDate.After(time.Now().Add(360*day)) {
		t.Errorf("member = %+v, %v", m, ok)
	}
	if r.linkedTo(t, paid) != "u1" {
		t.Error("the payment was not linked")
	}
	if n := r.count(t, `SELECT count(*)::int FROM user_account_link WHERE user_id = 'u1' AND provided_email = 'u1@example.test' AND provided_first_name = 'Ada'`); n != 1 {
		t.Errorf("link rows = %d", n)
	}
}

func TestAttemptAutoLinkSkipsAJunkPaymentAndClaimsTheRealOne(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "u1", "u1@example.test", "User u1")
	junk := r.payment(t, "junk", "u1@example.test", 100, nil)
	real := r.payment(t, "real", "u1@example.test", 2500, nil)

	if res, err := r.as("u1").AttemptAutoLink(t.Context(), autoReq()); err != nil || !res.Msg.Success {
		t.Fatalf("auto link = %v, %v", res, err)
	}
	if r.linkedTo(t, junk) != "" || r.linkedTo(t, real) != "u1" {
		t.Errorf("junk linked to %q, real to %q", r.linkedTo(t, junk), r.linkedTo(t, real))
	}
}

func TestAttemptAutoLinkAnswersNoForWhatItCannotClaim(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "noemail", "", "No Email")
	r.user(t, "u1", "u1@example.test", "User u1")
	// The address as the account stores it: a payment under a lowercased copy of a
	// capitalised address is not found, as it was not in TypeScript.
	r.user(t, "caps", "Caps@Example.test", "User caps")
	r.payment(t, "caps", "caps@example.test", 2500, nil)
	r.payment(t, "other", "someone@example.test", 2500, nil)
	r.paymentWith(t, "unpaid", "u1@example.test", "unpaid", 2500, nil)

	for _, id := range []string{"noemail", "u1", "caps"} {
		if res, err := r.as(id).AttemptAutoLink(t.Context(), autoReq()); err != nil || res.Msg.Success {
			t.Errorf("%s: auto link = %v, %v", id, res, err)
		}
	}
}

// An account already linked to a payment answers yes and grants nothing.
func TestAttemptAutoLinkForAnAccountThatIsAlreadyLinked(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "u1", "u1@example.test", "User u1")
	first := r.payment(t, "first", "u1@example.test", 2500, nil)
	r.exec(t, `INSERT INTO user_account_link (user_id, stripe_payment_id, provided_first_name, provided_last_name, provided_email) VALUES ('u1', $1, 'a', 'b', 'c')`, first)
	r.exec(t, `UPDATE stripe_payment SET linked_user_id = 'u1' WHERE id = $1`, first)
	second := r.payment(t, "second", "u1@example.test", 2500, nil)

	res, err := r.as("u1").AttemptAutoLink(t.Context(), autoReq())
	if err != nil || !res.Msg.Success {
		t.Fatalf("auto link = %v, %v", res, err)
	}
	if r.linkedTo(t, second) != "" {
		t.Error("a second payment was claimed")
	}
	if _, ok := r.member(t, "u1"); ok {
		t.Error("a membership was granted")
	}
}

func TestAttemptAutoLinkClaimsOnePaymentWhenAskedTogether(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "u1", "u1@example.test", "User u1")
	r.payment(t, "p1", "u1@example.test", 2500, nil)
	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() { _, _ = r.as("u1").AttemptAutoLink(t.Context(), autoReq()) })
	}
	wg.Wait()
	if m, ok := r.member(t, "u1"); !ok || m.RenewalCount != 0 {
		t.Errorf("member = %+v, %v: more than one grant", m, ok)
	}
	if n := r.count(t, `SELECT count(*)::int FROM user_account_link`); n != 1 {
		t.Errorf("links = %d", n)
	}
}

// One ask in ten seconds per user, to stop a page that loops. rpctest serves no
// cache, so the limit is held at the method that takes one.
func TestAttemptAutoLinkAllowsOneAskInTenSeconds(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "u1", "u1@example.test", "User u1")
	r.user(t, "u2", "u2@example.test", "User u2")
	c := cache.New(cache.Options{})
	t.Cleanup(c.Close)

	if _, err := rpcstripe.AutoLink(r.svc, t.Context(), c, "u1"); err != nil {
		t.Fatal(err)
	}
	_, err := rpcstripe.AutoLink(r.svc, t.Context(), c, "u1")
	refused(t, "second ask", err, connect.CodeResourceExhausted, "Too many requests. Please wait a moment before trying again.")
	// Another user has a limit of their own.
	if _, err := rpcstripe.AutoLink(r.svc, t.Context(), c, "u2"); err != nil {
		t.Errorf("another user: %v", err)
	}
	// With no cache there is no limit, as there was none without one.
	for range 2 {
		if _, err := rpcstripe.AutoLink(r.svc, t.Context(), nil, "u1"); err != nil {
			t.Errorf("no cache: %v", err)
		}
	}
}

func TestAdminLinksAnUnlinkedPaymentAndMakesTheUserAMember(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin := r.admin(t, "admin1")
	r.user(t, "target", "target1@example.test", "User target")
	paid := r.payment(t, "ok1", "payer-ok1@example.test", 2500, nil)

	res, err := r.as(admin).LinkPaymentToUser(t.Context(), linkPaymentReq(paid, str("target"), nil))
	if err != nil || !res.Msg.Success || res.Msg.UserEmail != "target1@example.test" {
		t.Fatalf("link = %v, %v", res, err)
	}
	if e := res.Msg.Entitlement; e.GetPlan() != "annual" || e.GetBootcamp() || e.GetAddOnOnly() {
		t.Errorf("entitlement = %v", e)
	}
	var linkedAt *time.Time
	if err := r.pool.QueryRow(t.Context(), `SELECT linked_at FROM stripe_payment WHERE id = $1`, paid).Scan(&linkedAt); err != nil || linkedAt == nil {
		t.Errorf("linked_at = %v, %v", linkedAt, err)
	}
	if r.linkedTo(t, paid) != "target" {
		t.Error("the payment was not linked")
	}
	if m, ok := r.member(t, "target"); !ok || !m.IsActive || m.FirstName != "User" || m.LastName != "target" {
		t.Errorf("member = %+v, %v", m, ok)
	}
	// The link row names the payer, not the member.
	var first, last, email string
	err = r.pool.QueryRow(t.Context(), `SELECT provided_first_name, provided_last_name, provided_email FROM user_account_link WHERE stripe_payment_id = $1 AND user_id = 'target'`, paid).Scan(&first, &last, &email)
	if err != nil || first != "Ada" || last != "Lovelace" || email != "payer-ok1@example.test" {
		t.Errorf("link row = %q %q %q, %v", first, last, email, err)
	}
	// The action is audited, once, as critical.
	var who, severity, payer string
	var amount int
	err = r.pool.QueryRow(t.Context(), `SELECT user_id, severity::text, metadata->>'payerEmail', (metadata->>'amountTotal')::int FROM audit_logs WHERE action = 'stripe.linkPaymentToUser' AND resource_id = $1`, paid).Scan(&who, &severity, &payer, &amount)
	if err != nil || who != admin || severity != "critical" || payer != "payer-ok1@example.test" || amount != 2500 {
		t.Errorf("audit = %q %q %q %d, %v", who, severity, payer, amount, err)
	}
	if n := r.count(t, `SELECT count(*)::int FROM audit_logs WHERE action = 'stripe.linkPaymentToUser'`); n != 1 {
		t.Errorf("audit rows = %d", n)
	}
}

func linkPaymentReq(paymentID string, userID, email *string) *connect.Request[queryv1.StripeServiceLinkPaymentToUserRequest] {
	return connect.NewRequest(&queryv1.StripeServiceLinkPaymentToUserRequest{PaymentId: paymentID, UserId: userID, Email: email})
}

func TestAdminResolvesTheTargetByEmailIgnoringCase(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin := r.admin(t, "admin1")
	r.user(t, "target", "target2@example.test", "User target")
	paid := r.payment(t, "email2", "payer@example.test", 3500, map[string]string{"plan": "annual", "bootcamp": "true"})

	res, err := r.as(admin).LinkPaymentToUser(t.Context(), linkPaymentReq(paid, nil, str(" TARGET2@EXAMPLE.TEST ")))
	if err != nil {
		t.Fatal(err)
	}
	if e := res.Msg.Entitlement; e.GetPlan() != "annual" || !e.GetBootcamp() {
		t.Errorf("entitlement = %v", e)
	}
	if m, _ := r.member(t, "target"); !m.BootcampMember {
		t.Errorf("member = %+v", m)
	}
}

func TestAdminLinkRefusesWhatCannotBeLinked(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin := r.admin(t, "admin1")
	r.user(t, "first", "first@example.test", "User first")
	r.user(t, "second", "second@example.test", "User second")
	link := func(paymentID string, userID string) error {
		_, err := r.as(admin).LinkPaymentToUser(t.Context(), linkPaymentReq(paymentID, str(userID), nil))
		return err
	}

	// An unknown email.
	paid := r.payment(t, "noemail", "payer@example.test", 2500, nil)
	_, err := r.as(admin).LinkPaymentToUser(t.Context(), linkPaymentReq(paid, nil, str("nobody@example.test")))
	refused(t, "unknown email", err, connect.CodeNotFound, "No account has that email. They need to sign in to the portal once first.")
	refused(t, "unknown id", link(paid, "nobody"), connect.CodeNotFound, "No account has that email. They need to sign in to the portal once first.")
	if r.linkedTo(t, paid) != "" {
		t.Error("an unknown account got the payment")
	}
	refused(t, "unknown payment", link("00000000-0000-4000-8000-000000000000", "first"), connect.CodeNotFound, "Payment not found.")

	// An already linked payment.
	linked := r.payment(t, "linked3", "payer@example.test", 2500, nil)
	if err := link(linked, "first"); err != nil {
		t.Fatal(err)
	}
	refused(t, "linked", link(linked, "second"), connect.CodeInvalidArgument, "This payment has already been linked to an account.")
	if r.linkedTo(t, linked) != "first" {
		t.Error("the payment moved")
	}
	if _, ok := r.member(t, "second"); ok {
		t.Error("a member was created")
	}

	// An unpaid payment.
	unpaid := r.paymentWith(t, "unpaid4", "payer@example.test", "unpaid", 2500, nil)
	refused(t, "unpaid", link(unpaid, "second"), connect.CodeInvalidArgument, "This payment was not paid, so it cannot grant a membership.")

	// A junk amount.
	junk := r.payment(t, "junk5", "payer@example.test", 100, nil)
	refused(t, "junk", link(junk, "second"), connect.CodeInvalidArgument, "This payment amount does not match any membership, so it cannot be linked. Use Memberships to grant time by hand.")

	// An account that already has a linked payment.
	extra := r.payment(t, "two6", "payer@example.test", 2500, nil)
	refused(t, "account linked", link(extra, "first"), connect.CodeInvalidArgument, "That account is already linked to a payment.")
	for _, id := range []string{unpaid, junk, extra} {
		if r.linkedTo(t, id) != "" {
			t.Errorf("payment %s was linked", id)
		}
	}
	if _, ok := r.member(t, "second"); ok {
		t.Error("a member was created")
	}
	if n := r.count(t, `SELECT count(*)::int FROM audit_logs`); n != 1 {
		t.Errorf("audit rows = %d, want only the one link that went through", n)
	}
}

func TestAdminLinkChecksItsInput(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin := r.admin(t, "admin1")
	paid := r.payment(t, "p", "payer@example.test", 2500, nil)
	for _, c := range []struct {
		name string
		req  *connect.Request[queryv1.StripeServiceLinkPaymentToUserRequest]
		want []string
	}{
		{"neither", linkPaymentReq(paid, nil, nil), []string{"Give either a user id or an email."}},
		{"both", linkPaymentReq(paid, str("u"), str("a@example.test")), []string{"Give either a user id or an email."}},
		{"a blank email", linkPaymentReq(paid, nil, str("   ")), []string{"Invalid email address"}},
		{"a bad email", linkPaymentReq(paid, nil, str("nope")), []string{"Invalid email address"}},
	} {
		_, err := r.as(admin).LinkPaymentToUser(t.Context(), c.req)
		if connect.CodeOf(err) != connect.CodeInvalidArgument || !slices.Equal(violations(err), c.want) {
			t.Errorf("%s: err = %v, violations %q", c.name, err, violations(err))
		}
	}
	if _, err := r.as(admin).LinkPaymentToUser(t.Context(), linkPaymentReq("not-a-uuid", str("u"), nil)); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("a payment id that is not a uuid: err = %v", err)
	}
	if _, err := r.as(admin).LinkPaymentToUser(t.Context(), linkPaymentReq(paid, str(""), nil)); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("an empty user id: err = %v", err)
	}
}

func TestOnlyAnAdminLinksAPaymentOrListsThem(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "nobody", "nobody@example.test", "User nobody")
	r.user(t, "target", "target@example.test", "User target")
	paid := r.payment(t, "na7", "payer@example.test", 2500, nil)

	_, err := r.as("nobody").LinkPaymentToUser(t.Context(), linkPaymentReq(paid, str("target"), nil))
	refused(t, "link", err, connect.CodePermissionDenied, "Admin access required")
	_, err = r.as("nobody").ListUnlinkedPayments(t.Context(), connect.NewRequest(&queryv1.StripeServiceListUnlinkedPaymentsRequest{}))
	refused(t, "list", err, connect.CodePermissionDenied, "Admin access required")
	if r.linkedTo(t, paid) != "" {
		t.Error("the payment was linked")
	}

	// A bug tester reads the list and cannot link.
	r.user(t, "tester", "tester@example.test", "User tester")
	rpctest.Admin(t, r.pool, "tester", "bug_tester")
	if _, err := r.as("tester").ListUnlinkedPayments(t.Context(), connect.NewRequest(&queryv1.StripeServiceListUnlinkedPaymentsRequest{})); err != nil {
		t.Errorf("list as a bug tester: %v", err)
	}
	_, err = r.as("tester").LinkPaymentToUser(t.Context(), linkPaymentReq(paid, str("target"), nil))
	refused(t, "link as a bug tester", err, connect.CodePermissionDenied, "Bug testers have read-only access. Ask an admin to make this change.")
}

func TestAdminListsOnlyPaidUnlinkedPaymentsWithTheirEntitlement(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin := r.admin(t, "admin1")
	r.user(t, "target", "target8@example.test", "User target")
	shared := "list-me@example.test"
	ok := r.payment(t, "l-ok", shared, 2500, nil)
	junk := r.payment(t, "l-junk", shared, 100, nil)
	r.paymentWith(t, "l-unpaid", shared, "unpaid", 2500, nil)
	done := r.payment(t, "l-done", shared, 2500, nil)
	if _, err := r.as(admin).LinkPaymentToUser(t.Context(), linkPaymentReq(done, str("target"), nil)); err != nil {
		t.Fatal(err)
	}

	res, err := r.as(admin).ListUnlinkedPayments(t.Context(), connect.NewRequest(&queryv1.StripeServiceListUnlinkedPaymentsRequest{Query: "list-me"}))
	if err != nil {
		t.Fatal(err)
	}
	if res.Msg.Total != 2 || len(res.Msg.Items) != 2 {
		t.Fatalf("total = %d, items = %d", res.Msg.Total, len(res.Msg.Items))
	}
	byID := map[string]*queryv1.StripeServiceUnlinkedPayment{}
	for _, it := range res.Msg.Items {
		byID[it.Id] = it
	}
	if e := byID[ok].GetEntitlement(); e.GetPlan() != "annual" || e.GetBootcamp() || e.GetAddOnOnly() {
		t.Errorf("entitlement of the real payment = %v", e)
	}
	if byID[junk] == nil || byID[junk].Entitlement != nil {
		t.Errorf("the junk payment = %v", byID[junk])
	}
	if it := byID[ok]; it.CustomerEmail != shared || it.GetCustomerName() != "Ada Lovelace" || it.GetAmountTotal() != 2500 || it.CreatedAt.AsTime().IsZero() {
		t.Errorf("item = %v", it)
	}
}

func TestListUnlinkedPaymentsSearchesPagesAndOrders(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin := r.admin(t, "admin1")
	ids := make([]string, 5)
	for i := range ids {
		ids[i] = r.payment(t, "p"+string(rune('a'+i)), "payer"+string(rune('a'+i))+"@example.test", 2500, nil)
		r.exec(t, `UPDATE stripe_payment SET created_at = now() - make_interval(mins => $2) WHERE id = $1`, ids[i], 10-i)
	}
	r.payment(t, "pct", "100%_sure@example.test", 2500, nil)
	list := func(q string, limit, offset *int32) *queryv1.StripeServiceListUnlinkedPaymentsResponse {
		t.Helper()
		res, err := r.as(admin).ListUnlinkedPayments(t.Context(), connect.NewRequest(&queryv1.StripeServiceListUnlinkedPaymentsRequest{Query: q, Limit: limit, Offset: offset}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg
	}
	ptr := func(n int32) *int32 { return &n }

	// Newest first, with the page and the whole count.
	page := list("", ptr(2), ptr(1))
	if page.Total != 6 || len(page.Items) != 2 {
		t.Fatalf("total = %d, items = %d", page.Total, len(page.Items))
	}
	// pct was inserted last, so it is the newest: the page after it starts at ids[4].
	if page.Items[0].Id != ids[4] || page.Items[1].Id != ids[3] {
		t.Errorf("page = %v %v, want %s %s", page.Items[0].Id, page.Items[1].Id, ids[4], ids[3])
	}
	if got := list("", nil, nil); len(got.Items) != 6 {
		t.Errorf("the default page = %d items", len(got.Items))
	}
	// A `%` or `_` in a search is text, not a wildcard.
	if got := list("100%_", nil, nil); got.Total != 1 || got.Items[0].CustomerEmail != "100%_sure@example.test" {
		t.Errorf("a search for 100%%_ = %v", got)
	}
	if got := list("%", nil, nil); got.Total != 1 {
		t.Errorf("a search for %% = %d", got.Total)
	}
	if got := list("_", nil, nil); got.Total != 1 {
		t.Errorf("a search for _ = %d", got.Total)
	}
	// The payer's name matches too, ignoring case, and the search is trimmed.
	if got := list("  LOVELACE ", nil, nil); got.Total != 6 {
		t.Errorf("a search by name = %d", got.Total)
	}
	if got := list("nobody-has-this", nil, nil); got.Total != 0 || len(got.Items) != 0 {
		t.Errorf("a search that finds nothing = %v", got)
	}

	for _, c := range []struct {
		name string
		req  *queryv1.StripeServiceListUnlinkedPaymentsRequest
	}{
		{"limit 0", &queryv1.StripeServiceListUnlinkedPaymentsRequest{Limit: ptr(0)}},
		{"limit 51", &queryv1.StripeServiceListUnlinkedPaymentsRequest{Limit: ptr(51)}},
		{"offset -1", &queryv1.StripeServiceListUnlinkedPaymentsRequest{Offset: ptr(-1)}},
		{"a query over 200 characters", &queryv1.StripeServiceListUnlinkedPaymentsRequest{Query: strings.Repeat("a", 201)}},
	} {
		if _, err := r.as(admin).ListUnlinkedPayments(t.Context(), connect.NewRequest(c.req)); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: err = %v", c.name, err)
		}
	}
	// 201 characters of white space around 200 are 200.
	if _, err := r.as(admin).ListUnlinkedPayments(t.Context(), connect.NewRequest(&queryv1.StripeServiceListUnlinkedPaymentsRequest{Query: " " + strings.Repeat("a", 200) + " "})); err != nil {
		t.Errorf("a trimmed query of 200 characters: %v", err)
	}
}

func TestGetLinkedPayment(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "u1", "u1@example.test", "User u1")
	r.user(t, "u2", "u2@example.test", "User u2")
	paid := r.payment(t, "p1", "payer@example.test", 2500, nil)
	r.exec(t, `UPDATE stripe_payment SET linked_user_id = 'u1' WHERE id = $1`, paid)
	r.exec(t, `INSERT INTO user_account_link (user_id, stripe_payment_id, provided_first_name, provided_last_name, provided_email) VALUES ('u1', $1, 'a', 'b', 'c')`, paid)

	none, err := r.as("u2").GetLinkedPayment(t.Context(), connect.NewRequest(&queryv1.StripeServiceGetLinkedPaymentRequest{}))
	if err != nil || none.Msg.Value != nil {
		t.Errorf("no link = %v, %v", none, err)
	}
	got, err := r.as("u1").GetLinkedPayment(t.Context(), connect.NewRequest(&queryv1.StripeServiceGetLinkedPaymentRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	v := got.Msg.Value
	if v.StripeEmail != "payer@example.test" || v.LinkedAt.AsTime().IsZero() || v.PaymentDate.AsTime().IsZero() {
		t.Errorf("value = %v", v)
	}
	// Whole milliseconds, as a JavaScript Date held them.
	if v.PaymentDate.Nanos%1_000_000 != 0 {
		t.Errorf("payment date = %v", v.PaymentDate)
	}
}
