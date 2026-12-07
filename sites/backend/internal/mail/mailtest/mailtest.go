// Package mailtest is the fake of mail.Sender for the tests of everything that
// sends mail. No test reaches the network.
package mailtest

import (
	"context"
	"sync"

	"github.com/DataScience-GT/query/sites/backend/internal/mail"
)

// Outbox keeps every email it is given. Fail, when set, is asked first and an
// error it returns is the send's, so a test can make one address bounce or the
// whole account hit its quota. It is safe for concurrent use.
type Outbox struct {
	Fail func(mail.Email) error

	mu   sync.Mutex
	sent []mail.Email
}

func (o *Outbox) Send(_ context.Context, e mail.Email) error {
	if o.Fail != nil {
		if err := o.Fail(e); err != nil {
			return err
		}
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.sent = append(o.sent, e)
	return nil
}

// Sent is the emails that went out, in order.
func (o *Outbox) Sent() []mail.Email {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]mail.Email(nil), o.sent...)
}
