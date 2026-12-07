// ports: none, new in the Go backend (packages/db/scripts/link-payments.ts has no test)
package main

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/sites/backend/internal/testdb"
)

var linkNow = time.Date(2026, time.September, 10, 15, 0, 0, 0, time.UTC)

func linkFixture(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool, _ := testdb.New(t)
	for _, sql := range []string{
		`INSERT INTO hackathon (name, status, start_date, end_date) VALUES ('open', 'open', '2026-09-01', '2026-12-01')`,
		`INSERT INTO "user" (id, email, name) VALUES ('u1', 'Ada@Example.test', 'Ada Lovelace'), ('u2', 'grace@example.test', NULL), ('u3', 'nobody@example.test', NULL)`,
		`INSERT INTO stripe_payment (stripe_session_id, customer_email, customer_name, amount_total, payment_status) VALUES
			('s1', 'ada@example.test', 'Ada', 2500, 'paid'),
			('s2', 'grace@example.test', 'Grace Hopper', 100, 'paid'),
			('s3', 'stranger@example.test', 'S', 2500, 'paid'),
			('s4', 'nobody@example.test', 'N', 2500, 'pending')`,
	} {
		if _, err := pool.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	return pool
}

func count(t *testing.T, pool *pgxpool.Pool, sql string) (n int) {
	t.Helper()
	if err := pool.QueryRow(t.Context(), sql).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// The dry run is the default: it says what it would do and writes nothing.
func TestLinkPaymentsDryRunWritesNothing(t *testing.T) {
	t.Parallel()
	pool := linkFixture(t)
	var out bytes.Buffer
	if err := linkPayments(t.Context(), pool, false, linkNow, &out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Unlinked paid payments: 3",
		"Of those, matched to an account: 2",
		"Unmatched (no account with that email): 1",
		"DRY RUN, nothing written",
		"  a***@example.test  $25  -> user u1",
		"  g***@example.test  $1  -> user u2",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in\n%s", want, out.String())
		}
	}
	if n := count(t, pool, `SELECT count(*) FROM member`) + count(t, pool, `SELECT count(*) FROM stripe_payment WHERE linked_user_id IS NOT NULL`); n != 0 {
		t.Errorf("a dry run wrote %d rows", n)
	}
}

// Of the two matched payments only the $25 buys a membership: the $1 one is left
// for staff, and running it again changes nothing.
func TestLinkPaymentsApplyLinksWhatBuysAMembershipAndIsSafeToRepeat(t *testing.T) {
	t.Parallel()
	pool := linkFixture(t)
	for range 2 {
		var out bytes.Buffer
		if err := linkPayments(t.Context(), pool, true, linkNow, &out); err != nil {
			t.Fatal(err)
		}
		if got := out.String(); !strings.Contains(got, "Skipped (already linked / nothing to claim): ") || strings.Contains(got, "Failed") {
			t.Errorf("output:\n%s", got)
		}
	}
	if n := count(t, pool, `SELECT count(*) FROM member WHERE user_id = 'u1' AND renewal_count = 0 AND is_active`); n != 1 {
		t.Errorf("u1 has %d memberships at renewal 0", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM member WHERE user_id <> 'u1'`); n != 0 {
		t.Errorf("%d other memberships", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM stripe_payment WHERE linked_user_id = 'u1'`); n != 1 {
		t.Errorf("%d payments linked to u1", n)
	}
	var out bytes.Buffer
	_ = linkPayments(t.Context(), pool, true, linkNow, &out)
	if !strings.Contains(out.String(), "Linked: 0") {
		t.Errorf("a third run:\n%s", out.String())
	}
}

func TestLinkPaymentsRefusesWithoutAnEditionAsTheScriptDid(t *testing.T) {
	t.Parallel()
	pool := linkFixture(t)
	if _, err := pool.Exec(t.Context(), `DELETE FROM hackathon`); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := linkPayments(t.Context(), pool, true, linkNow, &out); err == nil || !strings.Contains(err.Error(), "no hackathon resolved") {
		t.Errorf("got %v", err)
	}
}

func TestMaskKeepsTheFirstCharacterAndTheDomain(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{"ada@x.edu": "a***@x.edu", "émile@x.edu": "é***@x.edu", "@x.edu": "@x.edu", "plain": "plain"} {
		if got := mask(in); got != want {
			t.Errorf("mask(%q) = %q, want %q", in, got, want)
		}
	}
}
