package stripe

import (
	"context"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/DataScience-GT/query/sites/backend/internal/audit"
	"github.com/DataScience-GT/query/sites/backend/internal/cache"
	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/jstext"
	"github.com/DataScience-GT/query/sites/backend/internal/jstime"
	"github.com/DataScience-GT/query/sites/backend/internal/membership"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc"
)

// A zod email: stricter than the HTML one.
var emailPattern = regexp.MustCompile(`^(?:[A-Za-z0-9_'+\-]+\.)*[A-Za-z0-9_'+\-]*[A-Za-z0-9_+-]@(?:[A-Za-z0-9][A-Za-z0-9\-]*\.)+[A-Za-z]{2,}$`)

const (
	msgBadEmail = "Invalid email address"
	msgTooSmall = "Too small: expected string to have >=1 characters"
)

func tooBig(max int) string {
	return "Too big: expected string to have <=" + strconv.Itoa(max) + " characters"
}

func badRequest(message string) error { return rpc.Refuse(connect.CodeInvalidArgument, message) }
func notFound(message string) error   { return rpc.Refuse(connect.CodeNotFound, message) }

// entitlementOf is what a payment bought, as the message that carries it.
func entitlementOf(e *membership.Entitlement) *queryv1.StripeServiceEntitlement {
	if e == nil {
		return nil
	}
	return &queryv1.StripeServiceEntitlement{Plan: string(e.Plan), Bootcamp: e.Bootcamp, AddOnOnly: e.AddOnOnly}
}

// claimable is the first of the candidate payments whose amount buys something, and
// what it buys. A stray $1 link is skipped, so it neither grants a year nor uses up
// the account's one link.
func claimable(candidates []dbq.StripePayment) (dbq.StripePayment, *membership.Entitlement) {
	for _, c := range candidates {
		if e := membership.EntitlementForPayment(c.Metadata, c.AmountTotal); e != nil {
			return c, e
		}
	}
	return dbq.StripePayment{}, nil
}

// AttemptAutoLink claims a paid payment whose email is the account's.
func (s *Service) AttemptAutoLink(ctx context.Context, _ *connect.Request[queryv1.StripeServiceAttemptAutoLinkRequest]) (*connect.Response[queryv1.StripeServiceAttemptAutoLinkResponse], error) {
	success, err := s.autoLink(ctx, rpc.CacheFrom(ctx), rpc.CallerFrom(ctx).ID)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.StripeServiceAttemptAutoLinkResponse{Success: success}), nil
}

// autoLink is AttemptAutoLink for userID, refusing a second ask within ten seconds
// to stop a page that loops from hammering it.
func (s *Service) autoLink(ctx context.Context, c *cache.Cache, userID string) (bool, error) {
	key := "rl:autolink:" + userID
	if _, asked := cache.Get[bool](c, key); asked {
		return false, rpc.Refuse(connect.CodeResourceExhausted, "Too many requests. Please wait a moment before trying again.")
	}
	c.Set(key, true, 10*time.Second)

	var success, linked bool
	var plan membership.Plan
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		u, err := s.user(ctx, q, userID)
		if err != nil || u.email == "" {
			return err
		}
		// The address as it is stored, not lowercased: the payment's is.
		candidates, err := q.UnlinkedPaidPayments(ctx, u.email)
		if err != nil {
			return err
		}
		payment, entitlement := claimable(candidates)
		if entitlement == nil {
			return nil
		}
		// Verify not already linked (double check).
		has, err := q.HasAccountLink(ctx, userID)
		if err != nil {
			return err
		}
		if has {
			success = true
			return nil
		}
		first, last := splitOnSpace(nameOrMember(u), false)
		now := s.stamp()
		// The claim carries the read into the write, so a concurrent claim of the
		// same payment cannot grant twice.
		claimed, err := q.ClaimPayment(ctx, dbq.ClaimPaymentParams{ID: payment.ID, LinkedUserID: &userID, LinkedAt: &now})
		if err != nil || claimed == 0 {
			return err
		}
		err = q.InsertAccountLink(ctx, dbq.InsertAccountLinkParams{
			UserID: userID, StripePaymentID: payment.ID, ProvidedFirstName: first, ProvidedLastName: last, ProvidedEmail: u.email,
		})
		if err != nil {
			return err
		}
		err = s.grant(ctx, tx, membership.Grant{
			UserID: userID, FirstName: first, LastName: last,
			BootcampMember: entitlement.Bootcamp, AddOnOnly: entitlement.AddOnOnly, Plan: entitlement.Plan,
		})
		success, linked, plan = err == nil, err == nil, entitlement.Plan
		return err
	})
	if err != nil {
		return false, err
	}
	if linked {
		granted("autolink", plan)
		clearCaches(ctx, userID)
	}
	return success, nil
}

// linkAccountInput is a LinkAccount request that passed its checks.
type linkAccountInput struct{ first, last, email string }

// checkLinkAccount is the zod schema: the names are trimmed before their length is
// read, since " " passes a bare min(1) and normalizes to empty, which the
// ownership check must never see.
func checkLinkAccount(req *queryv1.StripeServiceLinkAccountRequest) (linkAccountInput, error) {
	in := linkAccountInput{first: jstext.Trim(req.FirstName), last: jstext.Trim(req.LastName), email: req.Email}
	var violations []rpc.Violation
	for _, f := range []struct{ field, value string }{{"first_name", in.first}, {"last_name", in.last}} {
		switch n := utf16Len(f.value); {
		case n < 1:
			violations = append(violations, rpc.Violation{Field: f.field, Message: msgTooSmall})
		case n > 100:
			violations = append(violations, rpc.Violation{Field: f.field, Message: tooBig(100)})
		}
	}
	if !emailPattern.MatchString(in.email) {
		violations = append(violations, rpc.Violation{Field: "email", Message: msgBadEmail})
	}
	if len(violations) > 0 {
		return linkAccountInput{}, rpc.Invalid(violations...)
	}
	return in, nil
}

// LinkAccount claims a paid payment by the name and email used at checkout. The
// signed-in account's own email must be the one on the payment: the typed email and
// name prove nothing, since both are easy to learn about someone else. A payment made
// under a different address is linked by an officer from the admin side.
func (s *Service) LinkAccount(ctx context.Context, req *connect.Request[queryv1.StripeServiceLinkAccountRequest]) (*connect.Response[queryv1.StripeServiceLinkAccountResponse], error) {
	in, err := checkLinkAccount(req.Msg)
	if err != nil {
		return nil, err
	}
	userID := rpc.CallerFrom(ctx).ID
	email := strings.ToLower(in.email)

	var plan membership.Plan
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		candidates, err := q.UnlinkedPaidPayments(ctx, email)
		if err != nil {
			return err
		}
		// A payment whose amount buys nothing is not claimable (see autoLink).
		payment, entitlement := claimable(candidates)
		if entitlement == nil {
			return notFound(msgNoPayment)
		}

		account, err := s.user(ctx, q, userID)
		if err != nil {
			return err
		}
		normalize := func(v string) string { return strings.Join(jstext.Fields(strings.ToLower(v)), " ") }
		if account.email == "" || normalize(account.email) != normalize(payment.CustomerEmail) {
			securityEvent(ctx, userID, "Failed ownership check linking payment "+payment.ID)
			// Same message as "no payment", so this cannot be used to discover which
			// addresses have an unclaimed payment against them.
			return notFound(msgNoPayment)
		}

		linked, err := q.StripePaymentHasLink(ctx, payment.ID)
		if err != nil {
			return err
		}
		if linked {
			securityEvent(ctx, userID, "Attempted to link already linked payment "+payment.ID)
			return badRequest(msgAlreadyLinked)
		}
		mine, err := q.HasAccountLink(ctx, userID)
		if err != nil {
			return err
		}
		if mine {
			return badRequest("Your account is already linked to a payment.")
		}

		// Lock the payment and claim it only while still unlinked, so two simultaneous
		// links of the same payment cannot both be granted.
		if _, err := q.StripePaymentForUpdate(ctx, payment.ID); err != nil {
			return err
		}
		now := s.stamp()
		claimed, err := q.ClaimPayment(ctx, dbq.ClaimPaymentParams{ID: payment.ID, LinkedUserID: &userID, LinkedAt: &now})
		if err != nil {
			return err
		}
		if claimed == 0 {
			return badRequest(msgAlreadyLinked)
		}
		err = q.InsertAccountLink(ctx, dbq.InsertAccountLinkParams{
			UserID: userID, StripePaymentID: payment.ID, ProvidedFirstName: in.first, ProvidedLastName: in.last, ProvidedEmail: email,
		})
		if err != nil {
			return err
		}
		plan = entitlement.Plan
		return s.grant(ctx, tx, membership.Grant{
			UserID: userID, FirstName: in.first, LastName: in.last,
			BootcampMember: entitlement.Bootcamp, AddOnOnly: entitlement.AddOnOnly, Plan: entitlement.Plan,
		})
	})
	if err != nil {
		return nil, err
	}
	granted("link", plan)
	clearCaches(ctx, userID)
	return connect.NewResponse(&queryv1.StripeServiceLinkAccountResponse{Success: true, Message: "Account linked successfully! You are now a member."}), nil
}

// escapeLike makes `%` and `_` in a search box text, not wildcards.
var escapeLike = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// ListUnlinkedPayments is the paid payments nobody has claimed, for an officer to
// attach to an account when the payer used a different email than their portal login.
func (s *Service) ListUnlinkedPayments(ctx context.Context, req *connect.Request[queryv1.StripeServiceListUnlinkedPaymentsRequest]) (*connect.Response[queryv1.StripeServiceListUnlinkedPaymentsResponse], error) {
	m := req.Msg
	search := jstext.Trim(m.Query)
	if utf16Len(search) > 200 {
		return nil, rpc.Invalid(rpc.Violation{Field: "query", Message: tooBig(200)})
	}
	limit, offset := int32(20), int32(0)
	if m.Limit != nil {
		limit = *m.Limit
	}
	if m.Offset != nil {
		offset = *m.Offset
	}
	var pattern *string
	if search != "" {
		pattern = ptr("%" + escapeLike.Replace(search) + "%")
	}

	rows, err := s.q.StripeUnlinkedPayments(ctx, dbq.StripeUnlinkedPaymentsParams{Pattern: pattern, RowLimit: limit, RowOffset: offset})
	if err != nil {
		return nil, err
	}
	total, err := s.q.StripeCountUnlinkedPayments(ctx, pattern)
	if err != nil {
		return nil, err
	}
	res := &queryv1.StripeServiceListUnlinkedPaymentsResponse{Total: total, Items: make([]*queryv1.StripeServiceUnlinkedPayment, 0, len(rows))}
	for _, r := range rows {
		res.Items = append(res.Items, &queryv1.StripeServiceUnlinkedPayment{
			Id: r.ID, CustomerEmail: r.CustomerEmail, CustomerName: r.CustomerName, AmountTotal: r.AmountTotal,
			CreatedAt:   timestamppb.New(jstime.Millis(r.CreatedAt)),
			Entitlement: entitlementOf(membership.EntitlementForPayment(r.Metadata, r.AmountTotal)),
		})
	}
	return connect.NewResponse(res), nil
}

// linkPaymentInput is a LinkPaymentToUser request that passed its checks.
type linkPaymentInput struct{ paymentID, userID, email string }

// checkLinkPayment is the zod schema, with its refine: exactly one of the two.
func checkLinkPayment(req *queryv1.StripeServiceLinkPaymentToUserRequest) (linkPaymentInput, error) {
	in := linkPaymentInput{paymentID: req.PaymentId, userID: req.GetUserId()}
	if req.Email != nil {
		in.email = jstext.Trim(*req.Email)
		if !emailPattern.MatchString(in.email) {
			return linkPaymentInput{}, rpc.Invalid(rpc.Violation{Field: "email", Message: msgBadEmail})
		}
	}
	if (in.userID != "") == (in.email != "") {
		return linkPaymentInput{}, rpc.Invalid(rpc.Violation{Message: "Give either a user id or an email."})
	}
	return in, nil
}

// LinkPaymentToUser attaches a payment to an account whose email differs from the
// payer's. It is the writes of LinkAccount without the email proof: the officer is
// the proof, and the action is audited.
func (s *Service) LinkPaymentToUser(ctx context.Context, req *connect.Request[queryv1.StripeServiceLinkPaymentToUserRequest]) (*connect.Response[queryv1.StripeServiceLinkPaymentToUserResponse], error) {
	in, err := checkLinkPayment(req.Msg)
	if err != nil {
		return nil, err
	}

	var target dbq.StripeUserByIDRow
	var payment dbq.StripePayment
	var entitlement *membership.Entitlement
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		var err error
		if in.userID != "" {
			target, err = q.StripeUserByID(ctx, in.userID)
		} else {
			var row dbq.StripeUserByLowerEmailRow
			row, err = q.StripeUserByLowerEmail(ctx, strings.ToLower(in.email))
			target = dbq.StripeUserByIDRow(row)
		}
		if errors.Is(err, pgx.ErrNoRows) {
			return notFound("No account has that email. They need to sign in to the portal once first.")
		}
		if err != nil {
			return err
		}

		payment, err = q.StripePaymentForUpdate(ctx, in.paymentID)
		if errors.Is(err, pgx.ErrNoRows) {
			return notFound("Payment not found.")
		}
		if err != nil {
			return err
		}
		if payment.PaymentStatus != "paid" {
			return badRequest("This payment was not paid, so it cannot grant a membership.")
		}
		if payment.LinkedUserID != nil {
			return badRequest(msgAlreadyLinked)
		}
		if entitlement = membership.EntitlementForPayment(payment.Metadata, payment.AmountTotal); entitlement == nil {
			return badRequest("This payment amount does not match any membership, so it cannot be linked. Use Memberships to grant time by hand.")
		}
		has, err := q.HasAccountLink(ctx, target.ID)
		if err != nil {
			return err
		}
		if has {
			return badRequest("That account is already linked to a payment.")
		}

		now := s.stamp()
		claimed, err := q.ClaimPayment(ctx, dbq.ClaimPaymentParams{ID: payment.ID, LinkedUserID: &target.ID, LinkedAt: &now})
		if err != nil {
			return err
		}
		if claimed == 0 {
			return badRequest(msgAlreadyLinked)
		}
		payerFirst, payerLast := membership.SplitName(deref(payment.CustomerName))
		err = q.InsertAccountLink(ctx, dbq.InsertAccountLinkParams{
			UserID: target.ID, StripePaymentID: payment.ID, ProvidedFirstName: payerFirst, ProvidedLastName: payerLast,
			ProvidedEmail: strings.ToLower(payment.CustomerEmail),
		})
		if err != nil {
			return err
		}
		first, last := membership.SplitName(deref(target.Name))
		return s.grant(ctx, tx, membership.Grant{
			UserID: target.ID, FirstName: first, LastName: last,
			BootcampMember: entitlement.Bootcamp, AddOnOnly: entitlement.AddOnOnly, Plan: entitlement.Plan,
		})
	})
	if err != nil {
		return nil, err
	}

	granted("admin_link", entitlement.Plan)
	clearCaches(ctx, target.ID)
	// After the transaction: a failed audit insert inside it would abort the session
	// and turn COMMIT into a silent ROLLBACK.
	s.audit.Record(ctx, audit.Entry{
		UserID: rpc.CallerFrom(ctx).ID, Action: "stripe.linkPaymentToUser", ResourceID: payment.ID, Severity: dbq.SecuritySeverityCritical,
		Metadata: map[string]any{
			"linkedUserId": target.ID, "payerEmail": payment.CustomerEmail, "amountTotal": payment.AmountTotal,
			"plan": entitlement.Plan, "bootcamp": entitlement.Bootcamp, "addOnOnly": entitlement.AddOnOnly,
		},
	})
	return connect.NewResponse(&queryv1.StripeServiceLinkPaymentToUserResponse{
		Success: true, UserEmail: target.Email, Entitlement: entitlementOf(entitlement),
	}), nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// GetLinkedPayment is the payment the caller's account is linked to, if any.
func (s *Service) GetLinkedPayment(ctx context.Context, _ *connect.Request[queryv1.StripeServiceGetLinkedPaymentRequest]) (*connect.Response[queryv1.StripeServiceGetLinkedPaymentResponse], error) {
	row, err := s.q.StripeLinkedPayment(ctx, rpc.CallerFrom(ctx).ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return connect.NewResponse(&queryv1.StripeServiceGetLinkedPaymentResponse{}), nil
	}
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.StripeServiceGetLinkedPaymentResponse{Value: &queryv1.StripeServiceLinkedPayment{
		LinkedAt:    timestamppb.New(jstime.Millis(row.LinkedAt)),
		StripeEmail: row.CustomerEmail,
		PaymentDate: timestamppb.New(jstime.Millis(row.PaymentDate)),
	}}), nil
}
