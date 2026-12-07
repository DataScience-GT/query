package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"text/tabwriter"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/sites/backend/internal/db"
	"github.com/DataScience-GT/query/sites/backend/internal/seed"
)

const seedUsage = "usage: queryctl seed [--scale N]"

// localPool opens DATABASE_URL, which must be a local database: fake data and
// session tokens never go anywhere else.
func localPool(ctx context.Context) (*pgxpool.Pool, string, error) {
	dbURL := os.Getenv("DATABASE_URL")
	if err := seed.Guard(dbURL); err != nil {
		return nil, "", err
	}
	pool, err := db.Connect(ctx, dbURL, os.Getenv)
	return pool, dbURL, err
}

// seedCommand is `queryctl seed [--scale N]`: fake people, events and one
// hackathon in a local database, safe to run again.
func seedCommand(ctx context.Context, args []string, out io.Writer) error {
	flags := flag.NewFlagSet("seed", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	scale := flags.Int("scale", 1, "")
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 {
		return errors.New(seedUsage)
	}
	pool, dbURL, err := localPool(ctx)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := seed.Run(ctx, pool, seed.Options{Scale: *scale}); err != nil {
		return err
	}

	// The writer holds its text until Flush, which reports a write that failed.
	table := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintf(table, "seeded %s at scale %d, sign in with an email code or `queryctl session --email <email>`\n\nROLE\tEMAIL\tUSER ID\n", target(dbURL), *scale)
	for _, a := range seed.Accounts {
		_, _ = fmt.Fprintf(table, "%s\t%s\t%s\n", a.Role, a.Email(), a.UserID)
	}
	return table.Flush()
}
