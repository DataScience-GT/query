package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"

	"github.com/DataScience-GT/query/sites/backend/internal/db"
	"github.com/DataScience-GT/query/sites/backend/internal/migrate"
)

const migrateUsage = "usage: queryctl migrate up|status|adopt"

// migrateURL is DATABASE_URL pointed at its direct endpoint: a Neon pooled host
// is mapped to its direct one (db.DirectURL), any other pooler is refused.
func migrateURL(getenv func(string) string) (string, error) {
	raw := getenv("DATABASE_URL")
	if raw == "" {
		return "", errors.New("DATABASE_URL is not set")
	}
	return db.DirectURL(raw)
}

// target is where a connection string goes, host and database, with no user and
// no password: what a migration prints before it runs.
func target(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "(an address that cannot be read)"
	}
	return u.Host + u.Path
}

// migrateCommand is `queryctl migrate up|status|adopt`, on the database
// DATABASE_URL names. `adopt` is the one step an owner runs by hand on a
// database that `drizzle-kit push` built.
func migrateCommand(ctx context.Context, args []string, out io.Writer) error {
	if len(args) != 1 || (args[0] != "up" && args[0] != "status" && args[0] != "adopt") {
		return errors.New(migrateUsage)
	}
	dbURL, err := migrateURL(os.Getenv)
	if err != nil {
		return err
	}
	conn, err := migrate.Open(dbURL)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	if _, err := fmt.Fprintln(out, "migrating", target(dbURL)); err != nil {
		return err
	}

	switch args[0] {
	case "up":
		results, err := migrate.Up(ctx, conn)
		if err != nil {
			return err
		}
		if len(results) == 0 {
			_, err = fmt.Fprintln(out, "no pending migrations")
			return err
		}
		for _, r := range results {
			if _, err := fmt.Fprintln(out, r); err != nil {
				return err
			}
		}
	case "status":
		statuses, err := migrate.Status(ctx, conn)
		if err != nil {
			return err
		}
		for _, s := range statuses {
			if _, err := fmt.Fprintf(out, "%s\t%s\n", s.State, s.Source.Path); err != nil {
				return err
			}
		}
	case "adopt":
		adopted, err := migrate.Adopt(ctx, conn, dbURL)
		if err != nil {
			return err
		}
		if !adopted {
			_, err = fmt.Fprintln(out, "the baseline is already recorded, nothing changed")
			return err
		}
		_, err = fmt.Fprintln(out, "the schema is the one the baseline makes; recorded it as applied in", migrate.Ledger)
		return err
	}
	return nil
}
