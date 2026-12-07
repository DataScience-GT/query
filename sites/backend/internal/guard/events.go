package guard

import (
	"context"
	"encoding/json"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
)

// EventType is what happened. It sets the severity in the audit log.
type EventType string

const (
	RateLimit        EventType = "rate_limit"
	InjectionAttempt EventType = "injection_attempt"
	AuthFailure      EventType = "auth_failure"
	ValidationError  EventType = "validation_error"
)

// Event is a security event. Identifier is a user id, "user:<id>" or an address.
type Event struct {
	Type       EventType
	Identifier string
	Details    string
}

const (
	flushEvery = 5 * time.Second
	// flushTimeout bounds one store: a pool has no wait of its own, and a stuck
	// flush would stop every later one.
	flushTimeout = 10 * time.Second
	// batchSize keeps the parameter count of one insert well under Postgres's limit.
	batchSize = 25
	// maxQueue stops the queue growing without bound during a log storm.
	maxQueue = 500
	// rateLimitCooldown is how long a rate limit event of one identifier is
	// logged once, so a caller who keeps hitting the limit is one row.
	rateLimitCooldown = time.Hour
	maxCooldowns      = 10000
)

// Sink stores events.
type Sink interface {
	Store(ctx context.Context, batch []Event) error
}

// Events batches security events into a Sink. Record never waits for it, and an
// event is lost only when the queue is full or the process stops.
type Events struct {
	sink Sink
	now  func() time.Time
	// AfterFlush runs after a batch is stored. The audit log's retention rides on
	// it, because the events pile up without any admin acting.
	AfterFlush func()

	mu       sync.Mutex
	queue    []Event
	cooldown map[string]time.Time
	timer    *time.Timer
	flushing bool
}

// NewEvents returns Events over sink. A nil sink drops every event.
func NewEvents(sink Sink) *Events {
	return &Events{sink: sink, now: time.Now, cooldown: map[string]time.Time{}}
}

// Record queues an event. It is safe on nil Events, and for any caller.
func (e *Events) Record(ev Event) {
	if e == nil || e.sink == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if ev.Type == RateLimit && e.suppressed(ev.Identifier) {
		return
	}
	if len(e.queue) < maxQueue {
		e.queue = append(e.queue, ev)
	}
	if ev.Type == InjectionAttempt || len(e.queue) >= batchSize {
		go e.Flush(context.Background())
	} else if e.timer == nil {
		e.timer = time.AfterFunc(flushEvery, func() { e.Flush(context.Background()) })
	}
}

// suppressed reports whether the identifier's rate limit event was logged within
// the cooldown, and notes this one if not. The caller holds e.mu.
func (e *Events) suppressed(identifier string) bool {
	now := e.now()
	if last, ok := e.cooldown[identifier]; ok && now.Sub(last) < rateLimitCooldown {
		return true
	}
	e.cooldown[identifier] = now
	if len(e.cooldown) > maxCooldowns {
		for id, at := range e.cooldown {
			if now.Sub(at) > rateLimitCooldown {
				delete(e.cooldown, id)
			}
		}
	}
	return false
}

// Flush stores one batch. A failed batch goes back to the front of the queue and
// is tried again, as far as the queue has room.
func (e *Events) Flush(ctx context.Context) {
	e.mu.Lock()
	e.timer = nil
	if e.flushing || len(e.queue) == 0 {
		e.mu.Unlock()
		return
	}
	e.flushing = true
	n := min(batchSize, len(e.queue))
	batch := append([]Event(nil), e.queue[:n]...)
	e.queue = e.queue[n:]
	e.mu.Unlock()

	ctx, cancel := context.WithTimeout(ctx, flushTimeout)
	err := e.sink.Store(ctx, batch)
	cancel()

	e.mu.Lock()
	e.flushing = false
	if err != nil {
		room := max(0, maxQueue-len(e.queue))
		e.queue = append(batch[:min(room, len(batch))], e.queue...)
		slog.Error("security events not stored", "count", len(batch), "dropped", len(batch)-min(room, len(batch)), "err", err)
	}
	if len(e.queue) > 0 && e.timer == nil {
		e.timer = time.AfterFunc(flushEvery, func() { e.Flush(context.Background()) })
	}
	e.mu.Unlock()
	if err == nil && e.AfterFlush != nil {
		e.AfterFlush()
	}
}

// AuditSink stores events as rows of the audit log.
type AuditSink struct{ DB dbq.DBTX }

var (
	uuidPattern = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	secretValue = regexp.MustCompile(`(?i)(password|token|secret)=[^&]*`)
)

// userOf is the user an identifier names: "user:<id>" or a bare UUID. An address
// names none.
func userOf(identifier string) *string {
	if id, ok := strings.CutPrefix(identifier, "user:"); ok {
		id, _, _ = strings.Cut(id, ":")
		return &id
	}
	if strings.HasPrefix(identifier, "ip-") || strings.ContainsAny(identifier, ".:") || !uuidPattern.MatchString(identifier) {
		return nil
	}
	return &identifier
}

func severity(t EventType) string {
	switch t {
	case InjectionAttempt:
		return "critical"
	case AuthFailure:
		return "warn"
	}
	return "info"
}

// Store inserts the batch in one statement. A secret in the details is masked.
func (s AuditSink) Store(ctx context.Context, batch []Event) error {
	var action, resource, metadata, sev []string
	var user []*string
	for _, ev := range batch {
		action = append(action, string(ev.Type))
		user = append(user, userOf(ev.Identifier))
		resource = append(resource, ev.Identifier)
		meta := map[string]string{}
		if ev.Details != "" {
			meta["details"] = secretValue.ReplaceAllString(ev.Details, "$1=***")
		}
		b, _ := json.Marshal(meta)
		metadata = append(metadata, string(b))
		sev = append(sev, severity(ev.Type))
	}
	_, err := s.DB.Exec(ctx, `
		INSERT INTO audit_logs (action, user_id, resource_id, metadata, severity)
		SELECT a, u, r, m::jsonb, s::security_severity
		FROM unnest($1::text[], $2::text[], $3::text[], $4::text[], $5::text[]) AS t(a, u, r, m, s)`,
		action, user, resource, metadata, sev)
	return err
}
