// ports: none, new in the Go backend (seed-local.ts had no TS tests)
package main

import (
	"bytes"
	"net/url"
	"strings"
	"testing"

	"github.com/DataScience-GT/query/sites/backend/internal/testdb"
)

func TestSeedAndSessionRefuseARemoteDatabase(t *testing.T) {
	for _, remote := range []string{
		"postgres://u:p@db.example.com/query?sslmode=require",
		"postgres://u:p@ep-cool-rain-123456.us-east-2.aws.neon.tech/neondb?sslmode=require",
	} {
		t.Setenv("DATABASE_URL", remote)
		for _, args := range [][]string{{"seed"}, {"session", "--email", "admin@example.test"}} {
			var out bytes.Buffer
			err := run(t.Context(), args, &out)
			if err == nil || !strings.Contains(err.Error(), "not a local database") || out.Len() != 0 {
				t.Errorf("queryctl %v on %s: err %v, output %q; want a refusal and no output", args, remote, err, out.String())
			}
		}
	}
	t.Setenv("DATABASE_URL", "")
	if err := run(t.Context(), []string{"seed"}, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "DATABASE_URL is not set") {
		t.Errorf("queryctl seed with no DATABASE_URL = %v, want it named", err)
	}
}

func TestSeedAndSessionUsage(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{
		{"seed", "extra"}, {"seed", "--scale"}, {"seed", "--scale", "many"}, {"seed", "--nope"},
		{"session"}, {"session", "--email"}, {"session", "--email", "a@example.test", "extra"},
	} {
		if err := run(t.Context(), args, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "usage: queryctl ") {
			t.Errorf("run(%q) = %v, want a usage error", args, err)
		}
	}
}

func TestSeedPrintsTheAccountsAndSessionSignsOneIn(t *testing.T) {
	_, dbURL := testdb.New(t)
	t.Setenv("DATABASE_URL", dbURL)
	var out bytes.Buffer
	if err := run(t.Context(), []string{"seed", "--scale", "2"}, &out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"at scale 2", "ROLE", "super admin", "admin@example.test", "bug tester", "volunteer", "judge", "member", "hacker", "banned hacker"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("seed output has no %q:\n%s", want, out.String())
		}
	}
	if u, err := url.Parse(dbURL); err != nil {
		t.Fatal(err)
	} else if pw, _ := u.User.Password(); pw != "" && strings.Contains(out.String(), pw) {
		t.Errorf("seed output shows the connection string:\n%s", out.String())
	}

	out.Reset()
	if err := run(t.Context(), []string{"session", "--email", "admin@example.test"}, &out); err != nil {
		t.Fatal(err)
	}
	if token := strings.TrimSuffix(out.String(), "\n"); len(token) != 36 || strings.ContainsAny(token, " \n") {
		t.Errorf("session printed %q, want just a token and a newline", out.String())
	}
	if err := run(t.Context(), []string{"session", "--email", "nobody@example.test"}, &out); err == nil || !strings.Contains(err.Error(), "no user with the email") {
		t.Errorf("session for an unknown email = %v, want it named", err)
	}
}
