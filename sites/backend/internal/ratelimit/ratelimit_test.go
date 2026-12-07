// ports: packages/api/src/.internal-tests/security.test.ts (7. Rate Limiting Token Bucket and Exponential Violations, 8. DDoS Burst Interception)
// ports: packages/api/src/.internal-tests/shared-redis.test.ts (shared Redis: rate limiting, off until UPSTASH_REDIS_FROM)
// ports: packages/api/src/middleware/cache.test.ts (TokenBucketLimiter.sweep)
// ports: packages/api/src/middleware/security.ts (RATE_LIMITS, BURST_LIMITS)
package ratelimit

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/DataScience-GT/query/sites/backend/internal/upstash"
	"github.com/DataScience-GT/query/sites/backend/internal/upstash/upstashtest"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time          { return c.t }
func (c *clock) advance(d time.Duration) { c.t = c.t.Add(d) }

func newClock() *clock { return &clock{t: time.Date(2027, 2, 26, 12, 0, 0, 0, time.UTC)} }

func TestBucketAllowsRequestsWithinItsCapacity(t *testing.T) {
	b := NewBucket(newClock().now)
	for range 2 {
		if !b.Consume("normal-user", Limit{5, 1}, 1).Allowed {
			t.Error("refused within capacity")
		}
	}
}

func TestBucketBlocksWhenTheTokensRunOut(t *testing.T) {
	b := NewBucket(newClock().now)
	l := Limit{Max: 2}
	b.Consume("u", l, 1)
	b.Consume("u", l, 1)
	if got := b.Consume("u", l, 1); got.Allowed || got.RetryAfter != 1 {
		t.Errorf("got %+v, want refused with 1 second", got)
	}
}

func TestBucketBacksOffExponentially(t *testing.T) {
	clk := newClock()
	b := NewBucket(clk.now)
	l := Limit{Max: 1}
	b.Consume("v", l, 1)
	for i, step := range []struct {
		wait time.Duration
		want int
	}{{0, 1}, {1100 * time.Millisecond, 2}, {2100 * time.Millisecond, 4}} {
		clk.advance(step.wait)
		if got := b.Consume("v", l, 1); got.Allowed || got.RetryAfter != step.want {
			t.Errorf("violation %d: got %+v, want %ds", i+1, got, step.want)
		}
	}
}

// One clear period forgives one violation, a second clears the slate. A caller
// who never stops violating is not forgiven, because the decay is measured from
// the last violation and not from the last call.
func TestBucketForgivesViolationsOneClearPeriodAtATime(t *testing.T) {
	clk := newClock()
	b := NewBucket(clk.now)
	l := Limit{Max: 1}
	b.Consume("u", l, 1)
	if got := b.Consume("u", l, 1).RetryAfter; got != 1 {
		t.Fatalf("first violation: %d", got)
	}
	clk.advance(1100 * time.Millisecond)
	if got := b.Consume("u", l, 1).RetryAfter; got != 2 {
		t.Fatalf("second violation: %d", got)
	}
	// Count 2 becomes 1, so the next violation is priced at 2^1 and not 2^2.
	clk.advance(11 * time.Minute)
	if got := b.Consume("u", l, 1).RetryAfter; got != 2 {
		t.Errorf("after one clear period: %d, want 2", got)
	}
	clk.advance(21 * time.Minute)
	if got := b.Consume("u", l, 1).RetryAfter; got != 1 {
		t.Errorf("after the slate is clear: %d, want 1", got)
	}
}

func TestBucketKeepsEscalatingACallerWhoNeverStops(t *testing.T) {
	clk := newClock()
	b := NewBucket(clk.now)
	l := Limit{Max: 1}
	b.Consume("p", l, 1)
	for _, want := range []int{1, 2, 4} {
		if got := b.Consume("p", l, 1).RetryAfter; got != want {
			t.Errorf("got %d, want %d", got, want)
		}
		clk.advance(time.Duration(want)*time.Second + 100*time.Millisecond)
	}
}

func TestBucketRefillsOverTime(t *testing.T) {
	clk := newClock()
	b := NewBucket(clk.now)
	l := Limit{Max: 3, Refill: 1}
	b.Consume("u", l, 3)
	if b.Consume("u", l, 1).Allowed {
		t.Fatal("an empty bucket allowed a call")
	}
	clk.advance(10 * time.Second) // the block ends, and 3 tokens are back
	if !b.Consume("u", l, 2).Allowed {
		t.Error("the bucket did not refill")
	}
}

func TestBucketSweepTrimsToItsCapOldestFirst(t *testing.T) {
	clk := newClock()
	b := NewBucket(clk.now)
	b.max = 5
	for i := range 50 {
		b.Consume("caller-"+string(rune('A'+i)), Limit{10, 1}, 1)
		clk.advance(time.Millisecond)
	}
	clk.advance(time.Minute)
	b.Consume("caller-A", Limit{10, 1}, 1) // a call after a minute sweeps
	if len(b.records) > 6 {
		t.Errorf("%d buckets kept, want about 5", len(b.records))
	}
	if _, ok := b.records["caller-"+string(rune('A'+49))]; !ok {
		t.Error("the newest caller was evicted before older ones")
	}
}

// A healthy record has no block, so idleness alone must not be the sweep's test.
func TestBucketSweepKeepsActiveCallers(t *testing.T) {
	clk := newClock()
	b := NewBucket(clk.now)
	b.Consume("active", Limit{10, 1}, 1)
	for range 3 {
		clk.advance(2 * time.Minute)
		b.Consume("active", Limit{10, 1}, 1)
	}
	if len(b.records) != 1 {
		t.Errorf("%d buckets, want the active caller's", len(b.records))
	}
}

func flood(clk *clock) (*Flood, *[]string) {
	var events []string
	return NewFlood(FloodConfig{}, clk.now, func(key, details string) { events = append(events, key+": "+details) }), &events
}

func TestFloodAllowsABurstUpToTheThreshold(t *testing.T) {
	f, _ := flood(newClock())
	for i := range 99 {
		if !f.Check("192.168.1.50").Allowed {
			t.Fatalf("request %d refused", i+1)
		}
	}
}

func TestFloodBlocksAboveTheThreshold(t *testing.T) {
	f, events := flood(newClock())
	for range 100 {
		f.Check("192.168.1.100")
	}
	got := f.Check("192.168.1.100")
	if got.Allowed || got.RetryAfter != 300 {
		t.Errorf("got %+v, want blocked for 300s", got)
	}
	if len(*events) != 1 || !strings.Contains((*events)[0], "Burst attack detected: 101 requests") {
		t.Errorf("events %v", *events)
	}
	if f.Check("192.168.1.100").Allowed {
		t.Error("a blocked caller got through")
	}
}

func TestFloodReleasesABlockAfterTheCooldown(t *testing.T) {
	clk := newClock()
	f, _ := flood(clk)
	for range 101 {
		f.Check("192.168.1.200")
	}
	if f.Check("192.168.1.200").Allowed {
		t.Fatal("not blocked")
	}
	clk.advance(5*time.Minute + time.Second)
	if !f.Check("192.168.1.200").Allowed {
		t.Error("still blocked after the cooldown")
	}
}

func TestFloodKeepsCallersApart(t *testing.T) {
	f, _ := flood(newClock())
	for range 101 {
		f.Check("ip:10.0.0.1")
	}
	if !f.Check("user:abc").Allowed {
		t.Error("a user was blocked for an address")
	}
}

func TestFloodBlocksASustainedRate(t *testing.T) {
	clk := newClock()
	f := NewFlood(FloodConfig{Burst: 1_000_000, MaxPerMinute: 1000}, clk.now, nil)
	for i := range 1001 {
		clk.advance(50 * time.Millisecond)
		if got := f.Check("k"); got.Allowed != (i < 1000) {
			t.Fatalf("request %d: %+v", i+1, got)
		}
	}
}

func TestFloodReadsItsThresholdsFromTheEnvironment(t *testing.T) {
	env := map[string]string{"DDOS_BURST_THRESHOLD": "3", "DDOS_BLOCK_DURATION_MS": "2000", "DDOS_MAX_REQUESTS_PER_MINUTE": "junk", "DDOS_SUSPICIOUS_THRESHOLD": "-4"}
	cfg := FloodFromEnv(func(k string) string { return env[k] }).withDefaults()
	if cfg.Burst != 3 || cfg.BlockFor != 2*time.Second || cfg.MaxPerMinute != 1000 || cfg.Suspicious != 700 {
		t.Errorf("got %+v", cfg)
	}
}

const prefix = "query:test:"

func sharedAt(redis upstash.Redis, clk *clock, from time.Time, log io.Writer) (*Shared, *upstash.Link) {
	var link *upstash.Link
	if redis != nil {
		link = &upstash.Link{Redis: redis, Prefix: prefix, From: from, Now: clk.now, Log: slog.New(slog.NewTextHandler(log, nil))}
	}
	return NewShared(link, NewBucket(clk.now)), link
}

func TestSharedFallsBackToTheBucketWithNoRedis(t *testing.T) {
	s, _ := sharedAt(nil, newClock(), time.Time{}, io.Discard)
	l := Limit{2, 0.01}
	for i, want := range []bool{true, true, false} {
		if got := s.Consume(t.Context(), "u", l, 1).Allowed; got != want {
			t.Errorf("call %d: %v", i+1, got)
		}
	}
}

func TestSharedCountsAcrossTwoInstances(t *testing.T) {
	redis, clk := &upstashtest.Fake{}, newClock()
	one, _ := sharedAt(redis, clk, time.Time{}, io.Discard)
	two, _ := sharedAt(redis, clk, time.Time{}, io.Discard)
	l := Limit{3, 0.01}
	for i, s := range []*Shared{one, two, one} {
		if !s.Consume(t.Context(), "u", l, 1).Allowed {
			t.Fatalf("call %d refused", i+1)
		}
	}
	denied := two.Consume(t.Context(), "u", l, 1)
	if denied.Allowed || denied.RetryAfter < 1 {
		t.Errorf("got %+v, want refused with a retry time", denied)
	}
	if !two.Consume(t.Context(), "other", l, 1).Allowed {
		t.Error("a different caller was refused")
	}
}

func TestSharedChargesTheTokenCost(t *testing.T) {
	s, _ := sharedAt(&upstashtest.Fake{}, newClock(), time.Time{}, io.Discard)
	l := Limit{5, 0.01}
	if !s.Consume(t.Context(), "u", l, 3).Allowed || s.Consume(t.Context(), "u", l, 3).Allowed {
		t.Error("a cost of 3 twice on a limit of 5")
	}
}

func TestSharedFailsOpenToTheBucketWhenRedisErrors(t *testing.T) {
	redis, log := &upstashtest.Fake{}, &bytes.Buffer{}
	redis.SetMode(upstashtest.Down)
	s, _ := sharedAt(redis, newClock(), time.Time{}, log)
	l := Limit{1, 0.01}
	if !s.Consume(t.Context(), "u", l, 1).Allowed || s.Consume(t.Context(), "u", l, 1).Allowed {
		t.Error("the bucket did not take over")
	}
	if got := strings.Count(log.String(), "\n"); got != 1 {
		t.Errorf("%d log lines, want 1", got)
	}
}

func TestSharedFailsOpenWhenRedisHangs(t *testing.T) {
	redis := &upstashtest.Fake{}
	redis.SetMode(upstashtest.Hang)
	s, _ := sharedAt(redis, newClock(), time.Time{}, io.Discard)
	started := time.Now()
	if !s.Consume(context.Background(), "u", Limit{5, 1}, 1).Allowed {
		t.Error("refused")
	}
	if time.Since(started) > time.Second {
		t.Errorf("took %v", time.Since(started))
	}
}

func TestSharedRateLimitsInMemoryBeforeTheStartAndInRedisAfter(t *testing.T) {
	redis, clk := &upstashtest.Fake{}, newClock()
	s, _ := sharedAt(redis, clk, clk.now().Add(time.Second), io.Discard)
	if !s.Consume(t.Context(), "u", Limit{5, 0.01}, 1).Allowed || redis.Commands() != 0 {
		t.Errorf("before the start: %d commands", redis.Commands())
	}
	clk.advance(time.Second)
	if !s.Consume(t.Context(), "u", Limit{5, 0.01}, 1).Allowed || redis.Commands() != 1 {
		t.Errorf("after the start: %d commands", redis.Commands())
	}
}

// The window is Max/Refill seconds, at most an hour, and a denied caller waits for the window's end.
func TestSharedWindow(t *testing.T) {
	clk := newClock()
	s, _ := sharedAt(&upstashtest.Fake{}, clk, time.Time{}, io.Discard)
	l := Limit{Max: 1, Refill: 0.1} // a 10 second window
	s.Consume(t.Context(), "u", l, 1)
	clk.advance(3 * time.Second)
	if got := s.Consume(t.Context(), "u", l, 1); got.Allowed || got.RetryAfter < 1 || got.RetryAfter > 10 {
		t.Errorf("got %+v", got)
	}
	clk.advance(10 * time.Second)
	if !s.Consume(t.Context(), "u", l, 1).Allowed {
		t.Error("the next window did not start from zero")
	}
}

// The numbers are the TypeScript's RATE_LIMITS and BURST_LIMITS, which the sites
// were tuned against; a change is a decision, not a refactor.
func TestLimitsAreTheTypeScriptOnes(t *testing.T) {
	if Public != (Rate{Limit{1000, 50}, 1, 3}) || Authenticated != (Rate{Limit{300, 5}, 1, 2}) || TenPerHour != (Limit{10, 10.0 / 3600}) {
		t.Errorf("got %+v %+v %+v", Public, Authenticated, TenPerHour)
	}
}
