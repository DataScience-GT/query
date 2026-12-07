package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/DataScience-GT/query/sites/backend/internal/seed"
)

const sessionUsage = "usage: queryctl session --email <email>"

// sessionCommand is `queryctl session --email <email>`: a new Auth.js session
// for that user in a local database, its token on stdout, to send as the
// x-query-session header or the authjs.session-token cookie.
func sessionCommand(ctx context.Context, args []string, out io.Writer) error {
	flags := flag.NewFlagSet("session", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	email := flags.String("email", "", "")
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 || *email == "" {
		return errors.New(sessionUsage)
	}
	pool, _, err := localPool(ctx)
	if err != nil {
		return err
	}
	defer pool.Close()
	token, err := seed.CreateSession(ctx, pool, *email)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, token)
	return err
}
