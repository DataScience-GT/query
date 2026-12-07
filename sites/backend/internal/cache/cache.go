// Package cache is the in-memory TTL cache the handlers read through. With a
// shared Redis (see package upstash) every delete is also sent to the other
// instances, so a write served by one instance evicts the entry on all of them
// within a couple of seconds. Without Redis nothing changes: one process, one cache.
//
// A nil *Cache is a cache that holds nothing: reads miss, writes and deletes do
// nothing, and GetOrSet just loads.
package cache

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/DataScience-GT/query/sites/backend/internal/upstash"
)

const (
	// defaultTTL is how long Set keeps an entry that it is given no TTL for.
	defaultTTL = 5 * time.Minute
	// sweepEvery is how often expired entries are dropped and the size cap enforced.
	sweepEvery = time.Minute
)

// Options tune a Cache. The zero value is what production runs.
type Options struct {
	// Max is how many entries a sweep leaves, oldest expiry first. Default 10,000.
	Max int
	// Link shares deletes with the other instances. Nil keeps them in this process.
	Link *upstash.Link
	// PollEvery is how often the other instances' deletes are read. Default 2 s.
	PollEvery time.Duration
	// Now is the clock. Nil is time.Now.
	Now func() time.Time
}

type entry struct {
	value   any
	expires time.Time
}

// Cache holds values by key until their TTL passes.
type Cache struct {
	max int
	now func() time.Time
	bus *bus

	mu      sync.Mutex
	entries map[string]entry
	swept   time.Time
	// loads collapses concurrent misses on one key onto one load.
	loads singleflight.Group
}

// New returns a Cache. Close stops its polling of the other instances.
func New(o Options) *Cache {
	c := &Cache{
		max:     cmp.Or(o.Max, 10000),
		now:     o.Now,
		entries: map[string]entry{},
	}
	if c.now == nil {
		c.now = time.Now
	}
	c.swept = c.now()
	if o.Link != nil {
		c.bus = newBus(o.Link, cmp.Or(o.PollEvery, 2*time.Second), func(p string) { c.evict(p) }, c.clear)
	}
	return c
}

// Close stops the polling, and waits for the deletes still on their way out.
func (c *Cache) Close() {
	if c != nil {
		c.bus.close()
	}
}

// live is the entry under key when it has not expired. The caller holds c.mu.
func (c *Cache) live(key string) (entry, bool) {
	e, ok := c.entries[key]
	if ok && c.now().After(e.expires) {
		delete(c.entries, key)
		return entry{}, false
	}
	return e, ok
}

// Get is the value under key. A value of another type is a miss, and a stored
// zero value, such as a nil pointer, is a hit.
func Get[T any](c *Cache, key string) (T, bool) {
	var zero T
	if c == nil {
		return zero, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.live(key); ok {
		if v, ok := e.value.(T); ok {
			return v, true
		}
	}
	return zero, false
}

// Set stores value under key for ttl, or the cache's default when ttl is zero.
func (c *Cache) Set(key string, value any, ttl time.Duration) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	c.entries[key] = entry{value: value, expires: now.Add(cmp.Or(ttl, defaultTTL))}
	if now.Sub(c.swept) >= sweepEvery {
		c.sweep(now)
	}
}

// sweep drops expired entries, then the entries that expire soonest while the
// cache is over its cap. The caller holds c.mu.
func (c *Cache) sweep(now time.Time) {
	c.swept = now
	for k, e := range c.entries {
		if now.After(e.expires) {
			delete(c.entries, k)
		}
	}
	if excess := len(c.entries) - c.max; excess > 0 {
		keys := make([]string, 0, len(c.entries))
		for k := range c.entries {
			keys = append(keys, k)
		}
		slices.SortFunc(keys, func(a, b string) int { return c.entries[a].expires.Compare(c.entries[b].expires) })
		for _, k := range keys[:excess] {
			delete(c.entries, k)
		}
	}
}

// Delete removes key here and on the other instances, and reports whether it was here.
func (c *Cache) Delete(key string) bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	_, ok := c.entries[key]
	delete(c.entries, key)
	c.mu.Unlock()
	c.bus.publish(key)
	return ok
}

// DeletePattern removes the keys that match pattern here and on the other
// instances, and returns how many were here. A pattern is a key where * stands
// for any run of characters, ":" included, and the whole key must match:
// "hackathon:*" does not reach "hackathons:list".
func (c *Cache) DeletePattern(pattern string) int {
	if c == nil {
		return 0
	}
	n := c.evict(pattern)
	c.bus.publish(pattern)
	return n
}

// evict is the local half of a delete: what a message from another instance applies.
func (c *Cache) evict(pattern string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !strings.Contains(pattern, "*") {
		_, ok := c.entries[pattern]
		delete(c.entries, pattern)
		return btoi(ok)
	}
	n := 0
	for k := range c.entries {
		if matches(pattern, k) {
			delete(c.entries, k)
			n++
		}
	}
	return n
}

func (c *Cache) clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	clear(c.entries)
}

// matches reports whether key is pattern with each * replaced by some text.
func matches(pattern, key string) bool {
	first, rest, _ := strings.Cut(pattern, "*")
	if !strings.HasPrefix(key, first) {
		return false
	}
	key = key[len(first):]
	for {
		mid, tail, more := strings.Cut(rest, "*")
		if !more {
			return strings.HasSuffix(key, mid)
		}
		i := strings.Index(key, mid)
		if i < 0 {
			return false
		}
		key, rest = key[i+len(mid):], tail
	}
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// GetOrSet reads key through the cache, and loads it on a miss. Callers that
// miss together share one load: a hot key expiring under load would otherwise
// send every request in flight to the database at once. A failed load is not
// cached and reaches every caller waiting on it, and the next caller retries.
// The load keeps running if its first caller hangs up, because the others wait
// on it.
func GetOrSet[T any](ctx context.Context, c *Cache, key string, ttl time.Duration, load func(context.Context) (T, error)) (T, error) {
	if c == nil {
		return load(ctx)
	}
	// Catch up on the other instances' deletes first if this one has not lately.
	c.bus.ensureFresh(ctx)
	if v, ok := Get[T](c, key); ok {
		return v, nil
	}
	v, err, _ := c.loads.Do(key, func() (any, error) {
		v, err := load(context.WithoutCancel(ctx))
		if err == nil {
			c.Set(key, v, ttl)
		}
		return v, err
	})
	got, _ := v.(T)
	return got, err
}
