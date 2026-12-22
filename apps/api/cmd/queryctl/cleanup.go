package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"text/tabwriter"
	"time"

	"github.com/DataScience-GT/query/apps/api/internal/cleanup"
	"github.com/DataScience-GT/query/apps/api/internal/db"
)

const cleanupUsage = "usage: queryctl cleanup"

// cleanupCommand is `queryctl cleanup`: how many rows each rule of the daily
// cleanup would remove from DATABASE_URL right now. It only counts, so it may be
// pointed at production, and it has no way to delete.
func cleanupCommand(ctx context.Context, args []string, out io.Writer) error {
	if len(args) != 0 {
		return errors.New(cleanupUsage)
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
	due, err := cleanup.Preview(ctx, pool, time.Now())
	if err != nil {
		return err
	}

	// The writer holds its text until Flush, which reports a write that failed.
	table := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintf(table, "due for removal in %s, nothing was changed\n\nRULE\tROWS\n", target(dbURL))
	for _, name := range slices.Sorted(maps.Keys(due)) {
		_, _ = fmt.Fprintf(table, "%s\t%d\n", name, due[name])
	}
	return table.Flush()
}
