package ratelimit

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
)

// FloodConfig sets the thresholds of the flood guard, which sit below the
// absolute limits for headroom. A zero field is its default.
type FloodConfig struct {
	MaxPerMinute int           // DDOS_MAX_REQUESTS_PER_MINUTE, default 1000
	Suspicious   int           // DDOS_SUSPICIOUS_THRESHOLD, default 700
	BlockFor     time.Duration // DDOS_BLOCK_DURATION_MS, default 5 minutes
	Burst        int           // DDOS_BURST_THRESHOLD, default 100
	BurstWindow  time.Duration // DDOS_BURST_WINDOW_MS, default 5 seconds
	CleanupEvery time.Duration // DDOS_CLEANUP_INTERVAL_MS, default 1 minute
}

// FloodFromEnv reads the DDOS_* variables. A value that is not a positive whole number is its default.
func FloodFromEnv(getenv func(string) string) FloodConfig {
	n := func(key string) int {
		v, _ := strconv.Atoi(strings.TrimSpace(getenv(key)))
		return max(v, 0)
	}
	ms := func(key string) time.Duration { return time.Duration(n(key)) * time.Millisecond }
	return FloodConfig{
		MaxPerMinute: n("DDOS_MAX_REQUESTS_PER_MINUTE"), Suspicious: n("DDOS_SUSPICIOUS_THRESHOLD"),
		BlockFor: ms("DDOS_BLOCK_DURATION_MS"), Burst: n("DDOS_BURST_THRESHOLD"),
		BurstWindow: ms("DDOS_BURST_WINDOW_MS"), CleanupEvery: ms("DDOS_CLEANUP_INTERVAL_MS"),
	}
}

func (c FloodConfig) withDefaults() FloodConfig {
	def := func(v, d int) int {
		if v > 0 {
			return v
		}
		return d
	}
	defD := func(v, d time.Duration) time.Duration {
		if v > 0 {
			return v
		}
		return d
	}
	return FloodConfig{
		MaxPerMinute: def(c.MaxPerMinute, 1000), Suspicious: def(c.Suspicious, 700),
		BlockFor: defD(c.BlockFor, 5*time.Minute), Burst: def(c.Burst, 100),
		BurstWindow: defD(c.BurstWindow, 5*time.Second), CleanupEvery: defD(c.CleanupEvery, time.Minute),
	}
}

const maxCallers = 50000

type caller struct {
	requests     int
	first        time.Time
	suspicious   int
	blocked      bool
	blockedUntil time.Time
}

// Flood is coarse protection over all of one caller's calls: a burst, or a
// sustained rate, blocks the caller for a while. The key is a user when there is
// one and an address only when there is not, with a prefix ("user:", "ip:") so
// the two cannot collide. Keying on the address alone puts a whole venue behind
// one NAT in a single bucket, which is exactly the crowd this is meant to serve.
type Flood struct {
	cfg     FloodConfig
	now     func() time.Time
	onBlock func(key, details string)

	mu      sync.Mutex
	callers map[string]*caller
	swept   time.Time
}

// NewFlood returns a Flood. onBlock hears each block and each refused call of a
// blocked caller. A nil now is time.Now.
func NewFlood(cfg FloodConfig, now func() time.Time, onBlock func(key, details string)) *Flood {
	if now == nil {
		now = time.Now
	}
	if onBlock == nil {
		onBlock = func(string, string) {}
	}
	return &Flood{cfg: cfg.withDefaults(), now: now, onBlock: onBlock, callers: map[string]*caller{}, swept: now()}
}

// Check counts a call of key and says whether it may go on.
func (f *Flood) Check(key string) Result {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := f.now()
	f.sweep(now)
	c, ok := f.callers[key]
	if !ok {
		c = &caller{first: now}
		f.callers[key] = c
	}
	if c.blocked && now.Before(c.blockedUntil) {
		f.onBlock(key, "Blocked caller attempted access")
		return Result{RetryAfter: seconds(c.blockedUntil.Sub(now))}
	}
	elapsed := now.Sub(c.first)
	if elapsed > time.Minute {
		c.requests, c.first = 0, now
	}
	c.requests++
	switch {
	case elapsed < f.cfg.BurstWindow && c.requests > f.cfg.Burst:
		return f.block(key, c, now, fmt.Sprintf("Burst attack detected: %d requests in %dms", c.requests, elapsed.Milliseconds()))
	case c.requests > f.cfg.MaxPerMinute:
		return f.block(key, c, now, fmt.Sprintf("Sustained attack: %d requests/minute", c.requests))
	case c.requests > f.cfg.Suspicious:
		c.suspicious++
	}
	return Result{Allowed: true}
}

func (f *Flood) block(key string, c *caller, now time.Time, details string) Result {
	c.suspicious++
	c.blocked, c.blockedUntil = true, now.Add(f.cfg.BlockFor)
	f.onBlock(key, details)
	return Result{RetryAfter: seconds(f.cfg.BlockFor)}
}

// sweep lifts blocks that ended, forgets callers quiet for five minutes, and
// trims to the cap oldest first. It runs at most once per CleanupEvery. The
// caller holds f.mu.
func (f *Flood) sweep(now time.Time) {
	if now.Sub(f.swept) < f.cfg.CleanupEvery {
		return
	}
	f.swept = now
	for key, c := range f.callers {
		switch {
		case c.blocked && now.After(c.blockedUntil):
			*c = caller{first: now}
		case !c.blocked && now.Sub(c.first) > 5*time.Minute:
			delete(f.callers, key)
		}
	}
	evictOldest(f.callers, maxCallers, func(c *caller) time.Time { return c.first })
}
