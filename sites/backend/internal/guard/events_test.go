// ports: none, new in the Go backend (security.ts logged these events from a module-level queue and was never tested)
package guard

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/DataScience-GT/query/sites/backend/internal/testdb"
)

type fakeSink struct {
	mu      sync.Mutex
	batches [][]Event
	err     error
}

func (f *fakeSink) Store(_ context.Context, batch []Event) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	f.batches = append(f.batches, batch)
	return nil
}

func (f *fakeSink) stored() (n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, b := range f.batches {
		n += len(b)
	}
	return n
}

func ev(t EventType, id string) Event { return Event{Type: t, Identifier: id, Details: "d"} }

func TestEventsFlushAtABatchAndOnAnInjection(t *testing.T) {
	sink := &fakeSink{}
	e := NewEvents(sink)
	for i := range batchSize - 1 {
		e.Record(ev(ValidationError, string(rune('a'+i))))
	}
	if sink.stored() != 0 {
		t.Fatal("stored before a batch was full")
	}
	e.Record(ev(ValidationError, "z"))
	waitFor(t, func() bool { return sink.stored() == batchSize })

	e.Record(ev(InjectionAttempt, "1.2.3.4"))
	waitFor(t, func() bool { return sink.stored() == batchSize+1 })
}

func TestEventsFlushOnTheirOwnAfterAWhile(t *testing.T) {
	sink := &fakeSink{}
	e := NewEvents(sink)
	e.Record(ev(AuthFailure, "u"))
	e.Flush(t.Context())
	if sink.stored() != 1 {
		t.Errorf("stored %d", sink.stored())
	}
	e.Flush(t.Context()) // nothing queued
	if sink.stored() != 1 {
		t.Errorf("an empty flush stored %d", sink.stored())
	}
}

// A caller who keeps hitting the limit is one row an hour.
func TestRateLimitEventsOfOneIdentifierAreLoggedOncePerCooldown(t *testing.T) {
	sink := &fakeSink{}
	e := NewEvents(sink)
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	e.now = func() time.Time { return now }
	for range 5 {
		e.Record(ev(RateLimit, "user:a"))
	}
	e.Record(ev(RateLimit, "user:b"))
	e.Record(ev(ValidationError, "user:a")) // other types are not suppressed
	e.Record(ev(ValidationError, "user:a"))
	e.Flush(t.Context())
	if sink.stored() != 4 {
		t.Errorf("stored %d, want 4", sink.stored())
	}
	now = now.Add(61 * time.Minute)
	e.Record(ev(RateLimit, "user:a"))
	e.Flush(t.Context())
	if sink.stored() != 5 {
		t.Errorf("stored %d after the cooldown, want 5", sink.stored())
	}
}

func TestAFailedBatchIsTriedAgain(t *testing.T) {
	sink := &fakeSink{err: errors.New("down")}
	e := NewEvents(sink)
	e.Record(ev(AuthFailure, "u"))
	e.Flush(t.Context())
	sink.mu.Lock()
	sink.err = nil
	sink.mu.Unlock()
	e.Flush(t.Context())
	if sink.stored() != 1 {
		t.Errorf("stored %d, want the requeued event", sink.stored())
	}
}

func TestTheQueueIsBounded(t *testing.T) {
	sink := &fakeSink{err: errors.New("down")}
	e := NewEvents(sink)
	for i := range maxQueue + 100 {
		e.mu.Lock()
		if len(e.queue) < maxQueue {
			e.queue = append(e.queue, ev(ValidationError, string(rune(i))))
		}
		e.mu.Unlock()
	}
	e.Flush(t.Context())
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.queue) > maxQueue {
		t.Errorf("queue grew to %d", len(e.queue))
	}
}

func TestNilEventsAndNilSinkDropEverything(t *testing.T) {
	var e *Events
	e.Record(ev(RateLimit, "u"))
	NewEvents(nil).Record(ev(RateLimit, "u"))
}

func TestAuditSinkWritesRowsWithTheirSeverityAndUser(t *testing.T) {
	pool, _ := testdb.New(t)
	err := AuditSink{DB: pool}.Store(t.Context(), []Event{
		{RateLimit, "user:11111111-2222-3333-4444-555555555555", "Public query blocked, retry after 1s"},
		{InjectionAttempt, "11111111-2222-3333-4444-555555555555", "token=abc123&x=1 password=hunter2"},
		{AuthFailure, "203.0.113.7", ""},
		{ValidationError, "ip-203.0.113.7", "x"},
		{ValidationError, "someone", "x"},
	})
	if err != nil {
		t.Fatal(err)
	}
	rows, err := pool.Query(t.Context(), `SELECT action, user_id, resource_id, metadata::text, severity::text FROM audit_logs ORDER BY action`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	type row struct {
		action, resource, metadata, severity string
		user                                 *string
	}
	got := map[string]row{}
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.action, &r.user, &r.resource, &r.metadata, &r.severity); err != nil {
			t.Fatal(err)
		}
		got[r.action+"/"+r.resource] = r
	}
	uid := "11111111-2222-3333-4444-555555555555"
	if r := got["rate_limit/user:"+uid]; r.user == nil || *r.user != uid || r.severity != "info" || r.metadata != `{"details": "Public query blocked, retry after 1s"}` {
		t.Errorf("rate limit row: %+v", r)
	}
	if r := got["injection_attempt/"+uid]; r.user == nil || *r.user != uid || r.severity != "critical" || r.metadata != `{"details": "token=***&x=1 password=***"}` {
		t.Errorf("injection row: %+v", r)
	}
	if r := got["auth_failure/203.0.113.7"]; r.user != nil || r.severity != "warn" || r.metadata != `{}` {
		t.Errorf("auth failure row: %+v", r)
	}
	if r := got["validation_error/ip-203.0.113.7"]; r.user != nil {
		t.Errorf("an address named a user: %+v", r)
	}
	if r := got["validation_error/someone"]; r.user != nil {
		t.Errorf("a name that is not a UUID named a user: %+v", r)
	}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for range 200 {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("timed out")
}
