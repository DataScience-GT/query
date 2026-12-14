// ports: none, new in the Go backend (packages/db/scripts/link-payments.ts has no test)
package main

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/apps/api/internal/testdb"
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

// failMemberInserts makes the grant fail for every user whose id starts with
// "bad": the member insert raises, so the whole per-user transaction rolls back.
func failMemberInserts(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	for _, sql := range []string{
		`CREATE FUNCTION fail_bad_members() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
			IF NEW.user_id LIKE 'bad%' THEN RAISE EXCEPTION 'forced grant failure for %', NEW.user_id; END IF;
			RETURN NEW; END $$`,
		`CREATE TRIGGER fail_bad_members BEFORE INSERT ON member FOR EACH ROW EXECUTE FUNCTION fail_bad_members()`,
	} {
		if _, err := pool.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
}

// addPayer adds an account with a $25 paid payment under its own email.
func addPayer(t *testing.T, pool *pgxpool.Pool, id string) {
	t.Helper()
	email := id + "@example.test"
	for _, sql := range []string{
		`INSERT INTO "user" (id, email, name) VALUES ('` + id + `', '` + email + `', NULL)`,
		`INSERT INTO stripe_payment (stripe_session_id, customer_email, customer_name, amount_total, payment_status) VALUES ('sess-` + id + `', '` + email + `', 'P', 2500, 'paid')`,
	} {
		if _, err := pool.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
}

// One grant failing does not stop the rest: the others are linked, the failed
// payment is listed, and the call still returns an error.
func TestLinkPaymentsApplyReportsAFailedGrantAndStillLinksTheRest(t *testing.T) {
	t.Parallel()
	pool := linkFixture(t)
	addPayer(t, pool, "bad1")
	failMemberInserts(t, pool)

	var failedPayment string
	if err := pool.QueryRow(t.Context(), `SELECT id::text FROM stripe_payment WHERE stripe_session_id = 'sess-bad1'`).Scan(&failedPayment); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	err := linkPayments(t.Context(), pool, true, linkNow, &out)
	if err == nil || !strings.Contains(err.Error(), "link-payments: 1 grant(s) failed") {
		t.Fatalf("err = %v\n%s", err, out.String())
	}
	got := out.String()
	for _, want := range []string{"Linked: 1", "Failed: 1", "  " + failedPayment + ": "} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	if n := count(t, pool, `SELECT count(*) FROM member WHERE user_id = 'u1'`); n != 1 {
		t.Errorf("u1 has %d memberships, want 1", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM stripe_payment WHERE linked_user_id = 'bad1'`) + count(t, pool, `SELECT count(*) FROM member WHERE user_id = 'bad1'`); n != 0 {
		t.Errorf("the failed grant left %d rows behind", n)
	}
}

// Past 20 failures the output shows 20 lines and counts the rest.
func TestLinkPaymentsApplyCapsListedFailuresAtTwenty(t *testing.T) {
	t.Parallel()
	pool := linkFixture(t)
	for i := range 23 {
		addPayer(t, pool, fmt.Sprintf("bad%02d", i))
	}
	failMemberInserts(t, pool)

	var out bytes.Buffer
	err := linkPayments(t.Context(), pool, true, linkNow, &out)
	if err == nil || !strings.Contains(err.Error(), "link-payments: 23 grant(s) failed") {
		t.Fatalf("err = %v\n%s", err, out.String())
	}
	got := out.String()
	if !strings.Contains(got, "Failed: 23") || !strings.Contains(got, "  ...and 3 more") {
		t.Errorf("output:\n%s", got)
	}
	if n := strings.Count(got, "forced grant failure"); n != 20 {
		t.Errorf("%d failure lines, want 20\n%s", n, got)
	}
}
