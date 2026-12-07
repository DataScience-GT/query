package ratelimit

import (
	"math"
	"sync"
	"time"
)

const (
	maxBuckets = 10000
	// violationDecay is how long a caller must behave for one violation to be forgiven.
	violationDecay = 10 * time.Minute
	sweepEvery     = time.Minute
	idleAfter      = 30 * time.Minute
)

type record struct {
	tokens       float64
	refilled     time.Time
	violations   int
	blockedUntil time.Time
	// lastViolation is when the caller last exceeded their bucket. It is not
	// refilled, which every call stamps, so the decay that follows it fires for a
	// caller who keeps calling. Backoff is exponential in violations, and without
	// a decay that fires, one bad afternoon escalates a legitimate user to
	// five-minute blocks for the rest of the event.
	lastViolation time.Time
}

// Bucket is a token bucket per caller, with backoff that doubles at each
// violation up to five minutes. It sweeps idle callers and keeps at most 10,000.
type Bucket struct {
	now func() time.Time
	max int

	mu      sync.Mutex
	records map[string]*record
	swept   time.Time
}

// NewBucket returns a Bucket. A nil now is time.Now.
func NewBucket(now func() time.Time) *Bucket {
	if now == nil {
		now = time.Now
	}
	return &Bucket{now: now, max: maxBuckets, records: map[string]*record{}, swept: now()}
}

// Consume takes cost tokens from the bucket of id. A caller who is short is
// blocked for 1, 2, 4, ... seconds, up to 300, and a blocked caller is refused
// until the block ends.
func (b *Bucket) Consume(id string, l Limit, cost int) Result {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	b.sweep(now)
	r, ok := b.records[id]
	if !ok {
		r = &record{tokens: l.Max, refilled: now}
		b.records[id] = r
	}
	if now.Before(r.blockedUntil) {
		return Result{RetryAfter: seconds(r.blockedUntil.Sub(now))}
	}
	r.tokens = math.Min(l.Max, r.tokens+now.Sub(r.refilled).Seconds()*l.Refill)
	r.refilled = now
	// The decay is applied before the bucket check, so a caller who waited out
	// their penalty is not re-escalated from the old count.
	if r.violations > 0 && !r.lastViolation.IsZero() {
		r.violations = max(0, r.violations-int(now.Sub(r.lastViolation)/violationDecay))
	}
	if r.tokens < float64(cost) {
		r.violations++
		r.lastViolation = now
		backoff := min(math.Pow(2, float64(r.violations-1)), 300)
		r.blockedUntil = now.Add(time.Duration(backoff) * time.Second)
		return Result{RetryAfter: int(backoff)}
	}
	r.tokens -= float64(cost)
	return Result{Allowed: true}
}

// sweep forgets callers idle for half an hour and not blocked, then the oldest
// callers while there are too many. It runs at most once a minute. A healthy
// record has no block, so idleness alone must not be the test, or every bucket
// would go. The caller holds b.mu.
func (b *Bucket) sweep(now time.Time) {
	if now.Sub(b.swept) < sweepEvery {
		return
	}
	b.swept = now
	for id, r := range b.records {
		if now.Sub(r.refilled) > idleAfter && now.After(r.blockedUntil) {
			delete(b.records, id)
		}
	}
	evictOldest(b.records, b.max, func(r *record) time.Time { return r.refilled })
}
