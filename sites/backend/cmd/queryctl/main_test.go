// ports: none, new in the Go backend
package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/DataScience-GT/query/sites/backend/internal/migrate"
	"github.com/DataScience-GT/query/sites/backend/internal/testdb"
)

func TestRunNamesTheCommands(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{nil, {"nope"}, {"migrate"}, {"migrate", "down"}, {"migrate", "up", "extra"}} {
		var out bytes.Buffer
		err := run(t.Context(), args, &out)
		if err == nil || !strings.Contains(err.Error(), "usage: ") {
			t.Errorf("run(%q) = %v, want a usage error", args, err)
		}
	}
}

func TestMigrateURLMapsAPoolerToItsDirectHost(t *testing.T) {
	t.Parallel()
	env := func(vars map[string]string) func(string) string {
		return func(key string) string { return vars[key] }
	}
	got, err := migrateURL(env(map[string]string{"DATABASE_URL": "postgresql://u@ep-cool-rain-123456-pooler.us-east-2.aws.neon.tech/neondb?sslmode=require"}))
	if want := "postgresql://u@ep-cool-rain-123456.us-east-2.aws.neon.tech/neondb?sslmode=require"; err != nil || got != want {
		t.Errorf("migrateURL = %q, %v, want %q", got, err, want)
	}
	if _, err := migrateURL(env(nil)); err == nil || !strings.Contains(err.Error(), "DATABASE_URL is not set") {
		t.Errorf("migrateURL with no DATABASE_URL = %v, want it named", err)
	}
	if _, err := migrateURL(env(map[string]string{"DATABASE_URL": "postgresql://u@db-pooler.example.com/query"})); err == nil {
		t.Error("migrateURL accepted a pooler it cannot map")
	}
}

func TestTargetHidesTheCredentials(t *testing.T) {
	t.Parallel()
	if got, want := target("postgres://user:secret@db.example.com:5432/query?sslmode=require"), "db.example.com:5432/query"; got != want {
		t.Errorf("target = %q, want %q", got, want)
	}
}

// The commands below set DATABASE_URL, so they do not run side by side. They run
// the baseline too, which takes many locks (see the migrate tests).

func TestMigrateUpStatusAndAdoptOnAnEmptyDatabase(t *testing.T) {
	t.Setenv("DATABASE_URL", testdb.Empty(t))
	var out bytes.Buffer
	for _, step := range []struct {
		args []string
		want string
	}{
		{[]string{"migrate", "status"}, "pending\t00001_baseline.sql"},
		{[]string{"migrate", "up"}, "up 00001_baseline.sql"},
		{[]string{"migrate", "up"}, "no pending migrations"},
		{[]string{"migrate", "status"}, "applied\t00001_baseline.sql"},
		{[]string{"migrate", "adopt"}, "the baseline is already recorded, nothing changed"},
	} {
		out.Reset()
		if err := run(t.Context(), step.args, &out); err != nil {
			t.Fatalf("%v: %v", step.args, err)
		}
		if !strings.Contains(out.String(), step.want) {
			t.Errorf("%v printed %q, want %q", step.args, out.String(), step.want)
		}
	}
}

func TestMigrateOnADrizzleDatabase(t *testing.T) {
	t.Setenv("DATABASE_URL", testdb.Drizzle(t))
	var out bytes.Buffer
	err := run(t.Context(), []string{"migrate", "up"}, &out)
	if !errors.Is(err, migrate.ErrUnadopted) {
		t.Fatalf("migrate up = %v, want ErrUnadopted", err)
	}
	if err := run(t.Context(), []string{"migrate", "adopt"}, &out); err != nil {
		t.Fatalf("migrate adopt: %v", err)
	}
	// Adopt records only the baseline: the first up applies what came after it.
	if err := run(t.Context(), []string{"migrate", "up"}, &out); err != nil {
		t.Fatalf("migrate up after adopt: %v", err)
	}
	out.Reset()
	if err := run(t.Context(), []string{"migrate", "up"}, &out); err != nil || !strings.Contains(out.String(), "no pending migrations") {
		t.Fatalf("second migrate up = %v, %q, want nothing to apply", err, out.String())
	}
}
