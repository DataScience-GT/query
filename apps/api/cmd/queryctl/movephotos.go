package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/DataScience-GT/query/apps/api/internal/db"
	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	"github.com/DataScience-GT/query/apps/api/internal/photos"
)

const movePhotosUsage = "usage: queryctl move-photos [--apply]"

// movePhotosBatch is how many rows are read at once. A photo is tens of KB.
const movePhotosBatch = 20

// movePhotosCommand is `queryctl move-photos [--apply]`: the photos DATABASE_URL
// still holds as data URIs, moved to the PHOTO_BUCKET bucket. Without --apply it
// only counts them.
func movePhotosCommand(ctx context.Context, args []string, out io.Writer) error {
	flags := flag.NewFlagSet("move-photos", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	apply := flags.Bool("apply", false, "")
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 {
		return errors.New(movePhotosUsage)
	}
	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		return errors.New("DATABASE_URL is not set")
	}
	store := photos.FromEnv(os.Getenv)
	if *apply && store == nil {
		return errors.New("PHOTO_BUCKET is not set")
	}
	pool, err := db.Connect(ctx, dbURL, os.Getenv)
	if err != nil {
		return err
	}
	defer pool.Close()
	q := dbq.New(pool)

	if !*apply {
		held, err := q.PhotoInlineTotals(ctx)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(out, "photos held in %s: %d (%d KB)\nnothing was changed, run with --apply to move them\n",
			target(dbURL), held.Photos, held.Bytes/1024)
		return err
	}

	// The counts are printed after a failure too: they say how far it got.
	tally, err := photos.Move(ctx, q, store, movePhotosBatch)
	_, printErr := fmt.Fprintf(out, "in %s: %d moved, %d replaced while moving, %d left because they could not be read, %d skipped as over 2 MiB\n",
		target(dbURL), tally.Moved, tally.Changed, tally.Unreadable, tally.TooLarge)
	return errors.Join(err, printErr)
}
