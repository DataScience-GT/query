package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/apps/api/internal/db"
	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	"github.com/DataScience-GT/query/apps/api/internal/membership"
)

const linkPaymentsUsage = "usage: queryctl link-payments [--apply]"

// linkPaymentsCommand is `queryctl link-payments [--apply]`: it links
// paid-but-unlinked Stripe payments to the accounts that match them, and grants
// the membership each one paid for. Sign-in does this on its own, but only for
// people who sign in again, so this is the one-off for everyone who already paid.
// A payment is matched strictly on the account's own email, the same proof the
// sign-in uses. It is a dry run unless --apply is given, on purpose: it writes
// membership records against real payments.
func linkPaymentsCommand(ctx context.Context, args []string, out io.Writer) error {
	flags := flag.NewFlagSet("link-payments", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	apply := flags.Bool("apply", false, "")
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 {
		return errors.New(linkPaymentsUsage)
	}
	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		return errors.New("DATABASE_URL is not set")
	}
	pool, err := db.Connect(ctx, dbURL, os.Getenv)
	if err != nil {
		return err
	}
	defer pool.Close()
	return linkPayments(ctx, pool, *apply, time.Now(), out)
}

func linkPayments(ctx context.Context, pool *pgxpool.Pool, apply bool, now time.Time, out io.Writer) error {
	q := dbq.New(pool)
	// The grant no longer attaches to an edition, but the script has always refused
	// without one, and it still does.
	hackathonID, err := membership.CurrentHackathonID(ctx, q, now)
	if err != nil {
		return err
	}
	if hackathonID == "" {
		return errors.New("no hackathon resolved: memberships attach to one, so nothing can be granted")
	}
	p := func(format string, args ...any) { _, _ = fmt.Fprintf(out, format+"\n", args...) }
	p("Memberships will be granted against hackathon %s.", hackathonID)

	// Unlinked paid payments whose email matches an account.
	candidates, err := q.UnlinkedPaidPaymentsByEmail(ctx)
	if err != nil {
		return err
	}
	total, err := q.CountUnlinkedPaidPayments(ctx)
	if err != nil {
		return err
	}
	p("\nUnlinked paid payments: %d", total)
	p("Of those, matched to an account: %d", len(candidates))
	p("Unmatched (no account with that email): %d", int(total)-len(candidates))

	if len(candidates) == 0 {
		p("\nNothing to do.")
		return nil
	}
	if !apply {
		p("\n--- DRY RUN, nothing written. Re-run with --apply. ---")
		for _, c := range candidates[:min(len(candidates), 20)] {
			dollars := 0.0
			if c.AmountTotal != nil {
				dollars = float64(*c.AmountTotal) / 100
			}
			p("  %s  $%s  -> user %s", mask(c.CustomerEmail), strconv.FormatFloat(dollars, 'f', -1, 64), c.UserID)
		}
		if len(candidates) > 20 {
			p("  ...and %d more", len(candidates)-20)
		}
		return nil
	}

	linked, skipped := 0, 0
	var failures []string
	for _, c := range candidates {
		// The claim re-checks "still unlinked" and "user not already linked", so
		// running this twice is safe.
		outcome, err := membership.LinkPaidPaymentByVerifiedEmail(ctx, pool, c.UserID, c.CustomerEmail, c.UserName, now)
		switch {
		case err != nil:
			failures = append(failures, c.PaymentID+": "+err.Error())
		case outcome.Linked:
			linked++
		default:
			skipped++
		}
	}
	p("\nLinked: %d", linked)
	p("Skipped (already linked / nothing to claim): %d", skipped)
	if len(failures) > 0 {
		p("Failed: %d", len(failures))
		shown := failures[:min(len(failures), 20)]
		for _, f := range shown {
			p("  %s", f)
		}
		if left := len(failures) - len(shown); left > 0 {
			p("  ...and %d more", left)
		}
		return fmt.Errorf("link-payments: %d grant(s) failed", len(failures))
	}
	return nil
}

// mask shows the first character of the address and its domain: a***@x.edu.
func mask(email string) string {
	if at := strings.LastIndex(email, "@"); at > 0 {
		first := []rune(email)[0]
		return string(first) + "***" + email[at:]
	}
	return email
}
