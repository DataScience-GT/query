// ports: none, new in the Go backend
package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/DataScience-GT/query/apps/api/internal/testdb"
)

func TestCleanupTakesNoArgumentsAndNeedsADatabase(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	for _, args := range [][]string{{"cleanup", "--delete"}, {"cleanup", "extra"}} {
		if err := run(t.Context(), args, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "usage: queryctl cleanup") {
			t.Errorf("run(%q) = %v, want a usage error", args, err)
		}
	}
	if err := run(t.Context(), []string{"cleanup"}, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "DATABASE_URL is not set") {
		t.Errorf("queryctl cleanup with no DATABASE_URL = %v, want it named", err)
	}
}

func TestCleanupPrintsWhatIsDueAndDeletesNothing(t *testing.T) {
	pool, dbURL := testdb.New(t)
	t.Setenv("DATABASE_URL", dbURL)
	if _, err := pool.Exec(t.Context(), `WITH u AS (INSERT INTO "user" (id, email) VALUES ('secret-id', 'private@example.test') RETURNING id)
		INSERT INTO session ("sessionToken", "userId", expires) SELECT 'secret-token', id, now() - interval '8 days' FROM u`); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := run(t.Context(), []string{"cleanup"}, &out); err != nil {
		t.Fatal(err)
	}
	var lines []string
	for line := range strings.SplitSeq(out.String(), "\n") {
		lines = append(lines, strings.Join(strings.Fields(line), " "))
	}
	got := strings.Join(lines, "\n")
	for _, want := range []string{"nothing was changed", "codes 0", "drafts 0", "resumes 0", "sessions 1", "throttles 0"} {
		if !strings.Contains(got, want) {
			t.Errorf("output has no %q:\n%s", want, out.String())
		}
	}
	for _, private := range []string{"secret-id", "private@example.test", "secret-token"} {
		if strings.Contains(out.String(), private) {
			t.Errorf("output shows %q", private)
		}
	}
	var sessions int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM session`).Scan(&sessions); err != nil || sessions != 1 {
		t.Errorf("%d sessions after the preview, %v", sessions, err)
	}
}
