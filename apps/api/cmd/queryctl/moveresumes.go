package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/DataScience-GT/query/apps/api/internal/db"
	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	"github.com/DataScience-GT/query/apps/api/internal/ptr"
	"github.com/DataScience-GT/query/apps/api/internal/resumefiles"
)

const moveResumesUsage = "usage: queryctl move-project-resumes [--apply]"

// moveBatch is small because each row holds up to 2MB.
const moveBatch = 10

// moveResumesCommand is `queryctl move-project-resumes`: moves the project
// application resumes still stored in DATABASE_URL to the RESUME_BUCKET bucket.
// Without --apply it only counts them.
func moveResumesCommand(ctx context.Context, args []string, out io.Writer) error {
	flags := flag.NewFlagSet("move-project-resumes", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	apply := flags.Bool("apply", false, "")
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 {
		return errors.New(moveResumesUsage)
	}
	dbURL, bucket := os.Getenv("DATABASE_URL"), os.Getenv("RESUME_BUCKET")
	if dbURL == "" {
		return errors.New("DATABASE_URL is not set")
	}
	if *apply && bucket == "" {
		return errors.New("RESUME_BUCKET is not set")
	}
	pool, err := db.Connect(ctx, dbURL, os.Getenv)
	if err != nil {
		return err
	}
	defer pool.Close()
	q := dbq.New(pool)
	if *apply {
		return moveResumes(ctx, q, resumefiles.NewGCS(bucket), out)
	}
	due, err := q.InitiativeResumesInRows(ctx)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "%d resumes (%d bytes) in %s would move to the bucket, nothing was changed. Run with --apply to move them.\n",
		due.Count, due.Bytes, target(dbURL))
	return err
}

// moveResumes uploads each resume and then points its row at the object, only if
// the row still holds what was uploaded. It prints counts and object keys, never
// anything of a person. Safe to stop and run again.
func moveResumes(ctx context.Context, q *dbq.Queries, files resumefiles.Store, out io.Writer) error {
	var moved, changed, unreadable int
	// An object nothing points at is still somebody's resume, and nothing expires
	// it, so one that will not delete is named for a person to remove.
	discard := func(key string) {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if err := resumefiles.DeleteProjectKey(ctx, files, key); err != nil {
			_, _ = fmt.Fprintf(out, "could not delete %s: %v\n", key, err)
		}
	}
	// By id, so a row that is left in place is not picked up again by this run.
	after := "00000000-0000-0000-0000-000000000000"
	for {
		rows, err := q.InitiativeResumeBatch(ctx, dbq.InitiativeResumeBatchParams{After: after, Batch: moveBatch})
		if err != nil {
			return fmt.Errorf("after moving %d: %w", moved, err)
		}
		for _, row := range rows {
			after = row.ID
			data := ptr.Deref(row.ResumeData)
			pdf, ok := resumefiles.FromDataURL(data)
			if !ok {
				unreadable++
				continue
			}
			key := resumefiles.NewProjectKey()
			if err := files.Put(ctx, key, pdf); err != nil {
				// It may have landed all the same.
				discard(key)
				return fmt.Errorf("after moving %d, uploading %s: %w", moved, key, err)
			}
			n, err := q.InitiativeResumeMoved(ctx, dbq.InitiativeResumeMovedParams{ID: row.ID, Key: key, Data: data})
			if err != nil {
				// The update may have happened, so nothing is deleted.
				keys := key
				if row.ResumeKey != nil {
					keys += " and " + *row.ResumeKey
				}
				return fmt.Errorf("after moving %d, check %s against resume_key: %w", moved, keys, err)
			}
			if n == 0 {
				changed++
				discard(key)
				continue
			}
			moved++
			// A key beside the data is one the data replaced.
			if row.ResumeKey != nil {
				discard(*row.ResumeKey)
			}
		}
		if len(rows) < moveBatch {
			break
		}
	}
	_, err := fmt.Fprintf(out, "moved %d, changed meanwhile %d, not a PDF and left in the database %d\n",
		moved, changed, unreadable)
	return err
}
