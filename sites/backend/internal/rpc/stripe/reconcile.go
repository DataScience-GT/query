package stripe

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	stripego "github.com/stripe/stripe-go/v87"

	"github.com/DataScience-GT/query/sites/backend/internal/db"
	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/jstime"
	"github.com/DataScience-GT/query/sites/backend/internal/membership"
	"github.com/DataScience-GT/query/sites/backend/internal/metrics"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc"
)

// reconcile is what one run knows about the member, shared by every intent.
type reconcile struct {
	s      *Service
	userID string
	user   user
	// member is the member row's id, or empty when there is none.
	member string
	// newestGrant is when the member's newest membership_history row was written.
	newestGrant *time.Time
}

// grant gives the membership a succeeded intent paid for.
func (r *reconcile) grant(ctx context.Context, db membership.DB, pi intent, paymentID string) error {
	first, last := membership.SplitName(nameOrMember(r.user))
	return r.s.grant(ctx, db, membership.Grant{
		UserID: r.userID, FirstName: first, LastName: last,
		BootcampMember: pi.metadata["bootcamp"] == "true",
		AddOnOnly:      pi.metadata["type"] == membership.BootcampAddonType,
		Plan:           membership.ReadPlan(pi.metadata["plan"]),
		PaymentID:      paymentID,
	})
}

// ReconcileMyPayments recovers membership payments Stripe took but this app never
// recorded. The portal records a charge when the browser calls
// ConfirmMembershipAfterPayment, and if that never lands (tab closed, instance
// restarted) the money is gone and nothing here knows. The webhook is the usual
// backstop but depends on a Dashboard subscription this repo cannot guarantee. So
// ask Stripe directly: any succeeded membership intent carrying this user's id with
// no row here is recorded and granted. Keyed on the intent id, so it is safe on
// every load.
func (s *Service) ReconcileMyPayments(ctx context.Context, _ *connect.Request[queryv1.StripeServiceReconcileMyPaymentsRequest]) (*connect.Response[queryv1.StripeServiceReconcileMyPaymentsResponse], error) {
	none := connect.NewResponse(&queryv1.StripeServiceReconcileMyPaymentsResponse{})
	if s.cfg.Client == nil {
		return none, nil
	}
	userID := rpc.CallerFrom(ctx).ID
	u, err := s.user(ctx, s.q, userID)
	if err != nil {
		return nil, err
	}
	candidates := s.findMembershipIntents(ctx, userID)
	if len(candidates) == 0 {
		return none, nil
	}
	r, existing, err := s.loadReconcile(ctx, userID, u, candidates)
	if err != nil {
		return nil, err
	}

	recovered := int32(0)
	for _, pi := range candidates {
		stored, found := existing[pi.id]
		var did bool
		switch {
		case !found:
			did = r.recordMissing(ctx, pi)
		case stored.LinkedUserID != nil && *stored.LinkedUserID != userID:
			// Somebody else's payment. Not ours to touch.
			continue
		case stored.LinkedUserID != nil:
			did, err = r.regrantUnhonoured(ctx, stored, pi)
		default:
			// A row that exists but was never linked is the half-finished state this is
			// here to repair: treating "row exists" as "done" would strand it.
			did, err = r.claimUnlinked(ctx, stored, pi)
		}
		if err != nil {
			return nil, err
		}
		if did {
			recovered++
		}
	}

	if recovered > 0 {
		// Every one of these is a charge that reached Stripe and never reached this
		// app: the backstop working means something upstream did not.
		metrics.PaymentsRecovered.Add(float64(recovered))
		metrics.MembershipGrants.WithLabelValues("reconcile", "unknown").Add(float64(recovered))
		clearCaches(ctx, userID)
	}
	return connect.NewResponse(&queryv1.StripeServiceReconcileMyPaymentsResponse{Recovered: recovered}), nil
}

// findMembershipIntents is the user's succeeded membership intents; none when Stripe
// search is down.
func (s *Service) findMembershipIntents(ctx context.Context, userID string) []intent {
	// Scoped by metadata to this user, so it can only recover their own payments.
	// Stripe's search index lags writes by up to a minute, fine for a backstop. One
	// page: the first twenty.
	found := s.cfg.Client.V1PaymentIntents.Search(ctx, &stripego.PaymentIntentSearchParams{SearchParams: stripego.SearchParams{
		Query:  fmt.Sprintf("metadata['userId']:'%s' AND status:'succeeded'", userID),
		Limit:  stripego.Int64(20),
		Single: true,
	}})
	if found.Err() != nil {
		// Search is unavailable on some accounts and versions; a failed backstop must
		// not break the page that called it.
		return nil
	}
	var out []intent
	for _, pi := range found.Data() {
		// Same ceiling the webhook applies, so the two paths cannot disagree about
		// which charges are memberships.
		in := fromStripe(pi)
		if in.metadata["type"] == membershipType && in.metadata["userId"] == userID && in.amount <= membership.MaxMembershipChargeCents {
			out = append(out, in)
		}
	}
	return out
}

// loadReconcile reads once, ahead of the loop, what every intent needs: twenty
// intents would otherwise mean sixty round trips to answer three questions.
func (s *Service) loadReconcile(ctx context.Context, userID string, u user, intents []intent) (*reconcile, map[string]dbq.StripePayment, error) {
	ids := make([]string, len(intents))
	for i, pi := range intents {
		ids[i] = pi.id
	}
	rows, err := s.q.StripePaymentsByIntents(ctx, ids)
	if err != nil {
		return nil, nil, err
	}
	existing := make(map[string]dbq.StripePayment, len(rows))
	for _, row := range rows {
		existing[deref(row.StripePaymentIntentID)] = row
	}
	r := &reconcile{s: s, userID: userID, user: u}
	member, err := s.q.StripeMemberID(ctx, userID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, err
	}
	if r.member = member; member != "" {
		// "A grant at or after this payment" is "is the newest grant at or after it".
		newest, err := s.q.StripeNewestGrant(ctx, member)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, nil, err
		}
		if err == nil {
			t := jstime.Millis(newest)
			r.newestGrant = &t
		}
	}
	return r, existing, nil
}

// regrantUnhonoured is a payment linked to this user whose membership may never have
// been granted.
func (r *reconcile) regrantUnhonoured(ctx context.Context, stored dbq.StripePayment, pi intent) (bool, error) {
	paidAt := jstime.Millis(stored.CreatedAt)
	// Linked to this user is NOT proof the membership was granted. The webhook records
	// the payment first and grants afterwards on purpose, since sharing a transaction
	// meant a failed grant rolled the payment back and lost the charge, so
	// linked-with-no-membership is a real state, and skipping every linked payment made
	// it permanent. membership_history tells them apart: every grant writes a row, so a
	// payment with no history row at or after its own timestamp was never honoured. That
	// also keeps a membership granted a year ago and since lapsed from being silently
	// renewed off an old payment.
	if r.newestGrant != nil && !r.newestGrant.Before(paidAt) {
		return false, nil
	}

	// This runs on every portal load, so two tabs race here. Lock the member and
	// re-read the newest grant under the lock: the loser sees the winner's history row
	// and stops instead of adding a second year.
	did := false
	err := pgx.BeginFunc(ctx, r.s.pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		if r.member != "" {
			if err := q.StripeLockMember(ctx, r.member); err != nil {
				return err
			}
			latest, err := q.StripeNewestGrant(ctx, r.member)
			if err == nil && !jstime.Millis(latest).Before(paidAt) {
				return nil
			}
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
		}
		did = true
		return r.grant(ctx, tx, pi, stored.ID)
	})
	// With no member row there is nothing to lock, and the other tab's insert wins
	// unique_member_per_user. It granted; this one has not.
	if db.IsUniqueViolation(err) {
		return false, nil
	}
	return did && err == nil, err
}

// claimUnlinked is a recorded payment nobody linked yet: claim it for this user and
// grant.
func (r *reconcile) claimUnlinked(ctx context.Context, stored dbq.StripePayment, pi intent) (bool, error) {
	did := false
	err := pgx.BeginFunc(ctx, r.s.pool, func(tx pgx.Tx) error {
		now := r.s.stamp()
		claimed, err := dbq.New(tx).ClaimPayment(ctx, dbq.ClaimPaymentParams{ID: stored.ID, LinkedUserID: &r.userID, LinkedAt: &now})
		if err != nil || claimed == 0 {
			return err
		}
		did = true
		return r.grant(ctx, tx, pi, stored.ID)
	})
	return did && err == nil, err
}

// recordMissing is an intent with no stored row: record the payment and grant the
// membership. A failure is logged and counts as nothing recovered, so one bad intent
// does not stop the rest.
func (r *reconcile) recordMissing(ctx context.Context, pi intent) bool {
	did := false
	err := pgx.BeginFunc(ctx, r.s.pool, func(tx pgx.Tx) error {
		// Same synthetic session id the confirm path and the webhook use, so the
		// unique on stripe_session_id settles any race between the three.
		id, err := dbq.New(tx).StripeRecordIntent(ctx, recordIntent(pi, r.userID, r.user, r.s.stamp()))
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		did = true
		return r.grant(ctx, tx, pi, id)
	})
	if err != nil {
		securityEvent(ctx, r.userID, fmt.Sprintf("Payment reconcile failed: %v", err))
		slog.Error("stripe: reconcile failed", "user", r.userID, "err", err)
		return false
	}
	return did
}
