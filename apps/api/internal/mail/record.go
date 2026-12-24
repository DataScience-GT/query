package mail

import (
	"context"
	"log/slog"
	"time"
)

// recordTimeout keeps a slow database from holding up a send that already failed.
const recordTimeout = 2 * time.Second

type recording struct {
	next   Sender
	record func(context.Context) error
}

// RecordLimits is next, calling record after any send whose error Limited reads
// as the sending account's. The send's own error is returned as it was.
func RecordLimits(next Sender, record func(context.Context) error) Sender {
	return recording{next: next, record: record}
}

func (r recording) Send(ctx context.Context, e Email) error {
	err := r.next.Send(ctx, e)
	if Limited(err) {
		// A request that has been cancelled still found out the account is limited.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), recordTimeout)
		defer cancel()
		if recordErr := r.record(ctx); recordErr != nil {
			slog.ErrorContext(ctx, "could not record the mail limit", "error", recordErr)
		}
	}
	return err
}
