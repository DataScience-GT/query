// ports: none, new in the Go backend
package mail

import (
	"context"
	"errors"
	"net/textproto"
	"testing"
)

type failing struct{ err error }

func (f failing) Send(context.Context, Email) error { return f.err }

func TestRecordLimitsRecordsOnlyTheAccountsRefusal(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		err  error
		want int
	}{
		"sent":           {nil, 0},
		"bad address":    {&textproto.Error{Code: 550, Msg: "5.1.1 no such user"}, 0},
		"quota is spent": {&textproto.Error{Code: 550, Msg: "5.4.5 Daily user sending quota exceeded."}, 1},
	} {
		records := 0
		sender := RecordLimits(failing{c.err}, func(context.Context) error {
			records++
			return errors.New("database is down")
		})
		if got := sender.Send(t.Context(), Email{}); got != c.err {
			t.Errorf("%s: error %v, want the send's own %v", name, got, c.err)
		}
		if records != c.want {
			t.Errorf("%s: recorded %d times, want %d", name, records, c.want)
		}
	}
}

func TestRecordLimitsRecordsAfterTheRequestIsCancelled(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	recorded := errors.New("not called")
	sender := RecordLimits(failing{&textproto.Error{Code: 421, Msg: "closing"}}, func(ctx context.Context) error {
		recorded = ctx.Err()
		return nil
	})
	_ = sender.Send(ctx, Email{})
	if recorded != nil {
		t.Errorf("record context: %v", recorded)
	}
}
