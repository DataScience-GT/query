// ports: none, helpers for the tests of this package
package grade_test

import (
	"errors"
	"time"

	"connectrpc.com/connect"
)

// at is a time in the tests' day.
func at(rfc3339 string) time.Time {
	t, err := time.Parse(time.RFC3339, rfc3339)
	if err != nil {
		panic(err)
	}
	return t
}

func ptr[T any](v T) *T { return &v }

// asConnect is errors.As for a *connect.Error.
func asConnect(err error, target **connect.Error) bool { return errors.As(err, target) }
