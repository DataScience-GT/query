// ports: none, new in the Go backend
package mail

import (
	"context"
	"errors"
	"net/textproto"
	"slices"
	"testing"
)

type failing struct{ err error }

func (f failing) Send(context.Context, Email) error { return f.err }

func TestRecordLimitsRecordsOnlyTheAccountsRefusal(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		err  error
		want []bool // the daily flag of each record
	}{
		"sent":            {nil, nil},
		"bad address":     {&textproto.Error{Code: 550, Msg: "5.1.1 no such user"}, nil},
		"quota is spent":  {&textproto.Error{Code: 550, Msg: "5.4.5 Daily user sending quota exceeded."}, []bool{true}},
		"too many logins": {&textproto.Error{Code: 454, Msg: "4.7.0 Too many login attempts"}, []bool{false}},
		"deferred":        {&textproto.Error{Code: 451, Msg: "4.3.0 Temporary local problem"}, []bool{false}},
	} {
		var records []bool
		sender := RecordLimits(failing{c.err}, func(_ context.Context, daily bool) error {
			records = append(records, daily)
			return errors.New("database is down")
		})
		if got := sender.Send(t.Context(), Email{}); !errors.Is(got, c.err) {
			t.Errorf("%s: error %v, want the send's own %v", name, got, c.err)
		}
		if !slices.Equal(records, c.want) {
			t.Errorf("%s: recorded %v, want %v", name, records, c.want)
		}
	}
}

func TestRecordLimitsRecordsAfterTheRequestIsCancelled(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	recorded := errors.New("not called")
	sender := RecordLimits(failing{&textproto.Error{Code: 421, Msg: "closing"}}, func(ctx context.Context, _ bool) error {
		recorded = ctx.Err()
		return nil
	})
	_ = sender.Send(ctx, Email{})
	if recorded != nil {
		t.Errorf("record context: %v", recorded)
	}
}
