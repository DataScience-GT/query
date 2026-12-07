// ports: none, new in the Go backend
package mailtest

import (
	"errors"
	"testing"

	"github.com/DataScience-GT/query/sites/backend/internal/mail"
)

func TestOutbox(t *testing.T) {
	t.Parallel()
	bounce := errors.New("bounced")
	o := &Outbox{Fail: func(e mail.Email) error {
		if e.To == "bad@example.com" {
			return bounce
		}
		return nil
	}}

	if err := o.Send(t.Context(), mail.Email{To: "ada@example.com"}); err != nil {
		t.Fatal(err)
	}
	if err := o.Send(t.Context(), mail.Email{To: "bad@example.com"}); !errors.Is(err, bounce) {
		t.Errorf("err = %v, want the bounce", err)
	}
	if sent := o.Sent(); len(sent) != 1 || sent[0].To != "ada@example.com" {
		t.Errorf("Sent = %+v, want only the one that went out", sent)
	}
}
