package membership

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	"github.com/DataScience-GT/query/sites/backend/internal/jstext"
	"github.com/DataScience-GT/query/sites/backend/internal/jstime"
)

// DB is what a membership write runs on: a pool, or a transaction, which the
// write joins as a savepoint.
type DB interface {
	dbq.DBTX
	Begin(context.Context) (pgx.Tx, error)
}

// Grant is one paid term to give a person.
type Grant struct {
	UserID      string
	FirstName   string
	LastName    string
	PhoneNumber *string
	// BootcampMember says the payment included the bootcamp add-on. It is sticky
	// once set, but the term it stamps is not, since access runs out with the
	// semester.
	BootcampMember bool
	// AddOnOnly says the payment bought the bootcamp alone, so it must not extend
	// the membership year.
	AddOnOnly bool
	// Plan is how long this payment bought. The zero value is the year.
	Plan Plan
	// PaymentID is the stripe_payment row being granted, when there is one. The
	// grant claims it first, so a payment buys a term once however the webhook, the
	// confirm call and reconcile race.
	PaymentID string
}

// CreateOrUpdateMembership gives the person a paid term, as of now. It is keyed on
// the person, not on an edition: it once looked for (user, hackathon), so on the
// day the next edition opened an existing member matched nothing, took the insert
// branch and had their remaining months replaced by a term starting today.
//
// It runs in a transaction, a savepoint when db is one already, so the member row
// lock taken first is held until the grant is committed. Two payments for one
// person then cannot both read the same end date and both extend from it. The
// second grant waits for the first and extends from its result.
func CreateOrUpdateMembership(ctx context.Context, db DB, g Grant, now time.Time) error {
	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		return grant(ctx, dbq.New(tx), g, jstime.Millis(now))
	})
}

func grant(ctx context.Context, q *dbq.Queries, g Grant, now time.Time) error {
	// claim takes the payment's one grant: false means it was granted already.
	claim := func() (bool, error) {
		if g.PaymentID == "" {
			return true, nil
		}
		n, err := q.PaymentGrantClaim(ctx, g.PaymentID)
		return n > 0, err
	}
	// Claimed ahead of the member lock, so two grants of one payment settle on the
	// claim even when there is no member row to lock. An add-on claims later, once
	// it is known to grant something.
	if !g.AddOnOnly {
		if ok, err := claim(); err != nil || !ok {
			return err
		}
	}
	existing, err := q.MemberForUpdate(ctx, g.UserID)
	missing := errors.Is(err, pgx.ErrNoRows)
	if err != nil && !missing {
		return err
	}

	// $10 buys the semester and nothing else: no extra year, no renewal, no
	// history row. With no member row there is nothing to stamp, and doing
	// nothing leaves the paid row for staff rather than minting a year for $10.
	// The same goes for a lapsed member: the add-on price was set while the year
	// was running, an intent can be paid long after, and stamping the current term
	// would sell next semester's bootcamp for $10.
	if g.AddOnOnly {
		if missing || !existing.IsActive || existing.MembershipEndDate == nil || !jstime.Millis(*existing.MembershipEndDate).After(now) {
			// Not claimed, so the payment stays visible to reconcile and to staff.
			slog.Warn("membership: bootcamp add-on paid with no running membership, nothing granted", "payment", g.PaymentID, "user", g.UserID)
			return nil
		}
		if ok, err := claim(); err != nil || !ok {
			return err
		}
		return q.StampBootcamp(ctx, dbq.StampBootcampParams{ID: existing.ID, BootcampTerm: ptr(CurrentTerm(now)), UpdatedAt: now})
	}

	// A membership is one paid year or one paid semester. Renewing early extends
	// the term, so the new one starts where the old ends: measuring from today
	// would throw away whatever time was left. A lapsed membership restarts from
	// today, with no credit for the gap.
	termStart, termEnd := term(now, g.Plan, existing.MembershipEndDate)

	if missing {
		memberID, err := q.InsertMember(ctx, dbq.InsertMemberParams{
			UserID:              g.UserID,
			FirstName:           g.FirstName,
			LastName:            g.LastName,
			MembershipStartDate: now,
			MembershipEndDate:   &termEnd,
			PhoneNumber:         g.PhoneNumber,
			BootcampMember:      g.BootcampMember,
			BootcampTerm:        bootcampTerm(g.BootcampMember, now, nil),
		})
		if err == nil {
			return q.InsertMembershipHistory(ctx, dbq.InsertMembershipHistoryParams{MemberID: memberID, Action: "joined", StartDate: now, EndDate: &termEnd})
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		// A concurrent first grant for the same person committed between the
		// locked read and this insert. unique_member_per_user would fail the second
		// one and lose its payment, so take the conflict as "someone joined first",
		// read their row under the lock and extend it instead.
		if existing, err = q.MemberForUpdate(ctx, g.UserID); err != nil {
			return err
		}
		termStart, termEnd = term(now, g.Plan, existing.MembershipEndDate)
	}

	phone := existing.PhoneNumber
	if g.PhoneNumber != nil && *g.PhoneNumber != "" {
		phone = g.PhoneNumber
	}
	err = q.ExtendMember(ctx, dbq.ExtendMemberParams{
		ID:                existing.ID,
		MembershipEndDate: &termEnd,
		RenewalCount:      existing.RenewalCount + 1,
		PhoneNumber:       phone,
		BootcampMember:    existing.BootcampMember || g.BootcampMember,
		BootcampTerm:      bootcampTerm(g.BootcampMember, now, existing.BootcampTerm),
		UpdatedAt:         now,
	})
	if err != nil {
		return err
	}
	// The renewal overwrites the end date in place, so without this row the
	// previous term leaves no trace.
	return q.InsertMembershipHistory(ctx, dbq.InsertMembershipHistoryParams{MemberID: existing.ID, Action: "renewed", StartDate: termStart, EndDate: &termEnd})
}

// term is the term a payment at now buys, given the end of the one held, which is
// nil for a person with none. The semester plan expires with the semester rather
// than a fixed number of months out, which is what the bootcamp and the roster
// already treat as one.
func term(now time.Time, plan Plan, heldUntil *time.Time) (start, end time.Time) {
	start = now
	if heldUntil != nil && jstime.Millis(*heldUntil).After(now) {
		start = jstime.Millis(*heldUntil)
	}
	if plan == Semester {
		return start, SemesterEndDate(start)
	}
	return start, start.AddDate(1, 0, 0)
}

// bootcampTerm is the term a grant stamps: this one when the payment bought the
// bootcamp, otherwise the term the member already had. Only a purchase moves it,
// and a plain renewal leaves last semester's, which is what expires the access.
func bootcampTerm(bought bool, now time.Time, current *string) *string {
	if bought {
		return ptr(CurrentTerm(now))
	}
	return current
}

func ptr[T any](v T) *T { return &v }

// LinkOutcome is the result of a claim. Reason is empty when a payment was
// linked, and else says why not: "no-email", "already-linked" or "no-payment".
type LinkOutcome struct {
	Linked    bool
	Reason    string
	PaymentID string
}

// LinkPaidPaymentByVerifiedEmail claims a paid but unlinked payment for a user
// whose email the identity provider already verified, and grants the membership
// it paid for. Email is sufficient proof here and nowhere else: this runs against
// the address on the signed-in account. The manual link form takes a typed
// address, which proves nothing, and so demands a name match too. It is safe on
// every sign-in: it does nothing when the user is already linked or nothing
// matches.
//
// name is the account's name, and a nil name falls back to the payer's.
func LinkPaidPaymentByVerifiedEmail(ctx context.Context, db DB, userID, email string, name *string, now time.Time) (LinkOutcome, error) {
	if email == "" {
		return LinkOutcome{Reason: "no-email"}, nil
	}
	// customer_email is stored lowercased by every writer, so the comparison has to
	// be too: a capitalised address matched nothing before.
	email = strings.ToLower(jstext.Trim(email))
	now = jstime.Millis(now)

	var out LinkOutcome
	err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		linked, err := q.HasAccountLink(ctx, userID)
		if err != nil {
			return err
		}
		if linked {
			out.Reason = "already-linked"
			return nil
		}
		// Only a payment whose amount buys something is claimable. A $1 payment link
		// or an odd Dashboard charge is skipped rather than linked, so it can neither
		// be granted as a year nor use up the account's one link ahead of a real
		// payment.
		candidates, err := q.UnlinkedPaidPayments(ctx, email)
		if err != nil {
			return err
		}
		var payment dbq.StripePayment
		var entitlement *Entitlement
		for _, c := range candidates {
			if entitlement = EntitlementForPayment(c.Metadata, c.AmountTotal); entitlement != nil {
				payment = c
				break
			}
		}
		if entitlement == nil {
			out.Reason = "no-payment"
			return nil
		}

		payer := payment.CustomerName
		if name != nil {
			payer = name
		}
		first, last := SplitName(deref(payer))

		// Claim the payment first, then write the link row. `linked_user_id IS NULL`
		// carries the read into the write, so two sign-ins racing for the same
		// payment cannot both claim it.
		claimed, err := q.ClaimPayment(ctx, dbq.ClaimPaymentParams{ID: payment.ID, LinkedUserID: &userID, LinkedAt: &now})
		if err != nil {
			return err
		}
		if claimed == 0 {
			out.Reason = "no-payment"
			return nil
		}
		err = q.InsertAccountLink(ctx, dbq.InsertAccountLinkParams{
			UserID: userID, StripePaymentID: payment.ID, ProvidedFirstName: first, ProvidedLastName: last, ProvidedEmail: email,
		})
		if err != nil {
			return err
		}
		// What they paid for is recorded on the payment, so the add-on survives being
		// claimed later by the sign-in or the backfill.
		err = grant(ctx, q, Grant{
			UserID: userID, FirstName: first, LastName: last,
			BootcampMember: entitlement.Bootcamp, AddOnOnly: entitlement.AddOnOnly, Plan: entitlement.Plan,
			PaymentID: payment.ID,
		}, now)
		if err != nil {
			return err
		}
		out = LinkOutcome{Linked: true, PaymentID: payment.ID}
		return nil
	})
	if err != nil {
		return LinkOutcome{}, err
	}
	return out, nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
