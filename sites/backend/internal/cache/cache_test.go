// ports: packages/api/src/middleware/cache.test.ts (CacheService: getOrSet, null results, deletePattern, cleanup)
// ports: packages/api/src/.internal-tests/shared-redis.test.ts (cache without Redis)
// Not ported: `has` that is not a read, and the hit and miss counters, which Go does not have because nothing reads them.
package cache_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/DataScience-GT/query/sites/backend/internal/cache"
)

// clock is a test clock.
type clock struct{ t time.Time }

func (c *clock) now() time.Time          { return c.t }
func (c *clock) advance(d time.Duration) { c.t = c.t.Add(d) }

func newClock() *clock { return &clock{t: time.Date(2027, 2, 26, 12, 0, 0, 0, time.UTC)} }

// Callers that miss together share one load.
func TestGetOrSetRunsTheLoadOnceForCallersThatAllMiss(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := cache.New(cache.Options{})
		var calls atomic.Int32
		release := make(chan struct{})
		load := func(context.Context) (string, error) {
			calls.Add(1)
			<-release
			return "value", nil
		}
		var wg sync.WaitGroup
		got := make([]string, 25)
		for i := range got {
			wg.Go(func() { got[i], _ = cache.GetOrSet(t.Context(), c, "k", time.Minute, load) })
		}
		synctest.Wait() // all 25 are waiting on the one load
		close(release)
		wg.Wait()
		if calls.Load() != 1 {
			t.Errorf("%d loads, want 1", calls.Load())
		}
		for i, v := range got {
			if v != "value" {
				t.Errorf("caller %d got %q", i, v)
			}
		}
	})
}

func TestGetOrSetServesTheStoredValueOnceTheLoadSettled(t *testing.T) {
	c := cache.New(cache.Options{})
	calls := 0
	load := func() int {
		v, _ := cache.GetOrSet(t.Context(), c, "k", time.Minute, func(context.Context) (int, error) { calls++; return calls, nil })
		return v
	}
	first, second := load(), load()
	if first != 1 || second != 1 || calls != 1 {
		t.Errorf("got %d then %d after %d loads, want 1 then 1 after 1", first, second, calls)
	}
}

func TestGetOrSetLetsTheNextCallerRetryAfterAFailedLoad(t *testing.T) {
	c := cache.New(cache.Options{})
	calls := 0
	load := func(context.Context) (string, error) {
		calls++
		if calls == 1 {
			return "", errors.New("first call fails")
		}
		return "second", nil
	}
	if _, err := cache.GetOrSet(t.Context(), c, "k", time.Minute, load); err == nil || err.Error() != "first call fails" {
		t.Errorf("first: got %v", err)
	}
	if v, err := cache.GetOrSet(t.Context(), c, "k", time.Minute, load); err != nil || v != "second" || calls != 2 {
		t.Errorf("second: got %q, %v after %d loads", v, err, calls)
	}
}

func TestGetOrSetHandsTheSameFailureToEveryoneWaiting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := cache.New(cache.Options{})
		var calls atomic.Int32
		release := make(chan struct{})
		boom := errors.New("boom")
		var wg sync.WaitGroup
		errs := make([]error, 3)
		for i := range errs {
			wg.Go(func() {
				_, errs[i] = cache.GetOrSet(t.Context(), c, "k", time.Minute, func(context.Context) (string, error) {
					calls.Add(1)
					<-release
					return "", boom
				})
			})
		}
		synctest.Wait()
		close(release)
		wg.Wait()
		if calls.Load() != 1 {
			t.Errorf("%d loads, want 1", calls.Load())
		}
		for i, err := range errs {
			if !errors.Is(err, boom) {
				t.Errorf("caller %d got %v", i, err)
			}
		}
	})
}

func TestGetOrSetDoesNotCollapseDifferentKeys(t *testing.T) {
	c := cache.New(cache.Options{})
	var seen sync.Map
	var wg sync.WaitGroup
	for _, key := range []string{"a", "b", "c"} {
		wg.Go(func() {
			_, _ = cache.GetOrSet(t.Context(), c, key, time.Minute, func(context.Context) (string, error) { seen.Store(key, true); return key, nil })
		})
	}
	wg.Wait()
	for _, key := range []string{"a", "b", "c"} {
		if _, ok := seen.Load(key); !ok {
			t.Errorf("%s was never loaded", key)
		}
	}
}

// The load outlives a first caller that hangs up, because the others wait on it.
func TestGetOrSetLoadsOnForACallerThatHungUp(t *testing.T) {
	c := cache.New(cache.Options{})
	ctx, cancel := context.WithCancel(t.Context())
	v, err := cache.GetOrSet(ctx, c, "k", time.Minute, func(ctx context.Context) (string, error) {
		cancel()
		return "done", ctx.Err()
	})
	if v != "done" || err != nil {
		t.Errorf("got %q, %v: the load saw its caller's cancel", v, err)
	}
}

// A load that answers nil is cached, not run again at every call, and stops
// being served once its entry expires.
func TestAStoredNilIsAHit(t *testing.T) {
	clk := newClock()
	c := cache.New(cache.Options{Now: clk.now})
	calls := 0
	load := func() *string {
		v, _ := cache.GetOrSet(t.Context(), c, "member:me:u1", 20*time.Millisecond, func(context.Context) (*string, error) { calls++; return nil, nil })
		return v
	}
	for range 3 {
		if load() != nil {
			t.Fatal("got a value")
		}
	}
	if calls != 1 {
		t.Errorf("%d loads for three calls, want 1", calls)
	}
	if v, ok := cache.Get[*string](c, "member:me:u1"); !ok || v != nil {
		t.Errorf("Get: got %v, %v, want a stored nil", v, ok)
	}
	clk.advance(40 * time.Millisecond)
	load()
	if calls != 2 {
		t.Errorf("%d loads after expiry, want 2", calls)
	}
}

func seeded(t *testing.T) *cache.Cache {
	t.Helper()
	c := cache.New(cache.Options{})
	for _, key := range []string{"hackathon:1:participants", "hackathon:2:participants", "hackathon:1:teams", "hackathons:list:public:all", "member:me:u1", "member:me:u2"} {
		c.Set(key, key, time.Minute)
	}
	return c
}

func present(c *cache.Cache, key string) bool { _, ok := cache.Get[string](c, key); return ok }

func TestDeletePattern(t *testing.T) {
	for name, tc := range map[string]struct {
		pattern string
		removed int
		gone    []string
		kept    []string
	}{
		"an exact key and nothing beside it": {"hackathon:1:teams", 1, []string{"hackathon:1:teams"}, []string{"hackathon:1:participants"}},
		"a trailing wildcard as a prefix":    {"member:me:*", 2, []string{"member:me:u1", "member:me:u2"}, []string{"hackathon:1:teams"}},
		// The anchored match keeps a hackathon write from wiping the public listing.
		"a prefix without a longer namespace": {"hackathon:*", 3, nil, []string{"hackathons:list:public:all"}},
		"a wildcard in the middle":            {"hackathon:*:participants", 2, nil, []string{"hackathon:1:teams"}},
		"nothing matching":                    {"judge:*", 0, nil, nil},
		"two wildcards":                       {"*:1:*", 2, []string{"hackathon:1:teams", "hackathon:1:participants"}, []string{"hackathon:2:participants"}},
		"a star that must match nothing":      {"member:me:u1*", 1, []string{"member:me:u1"}, []string{"member:me:u2"}},
	} {
		c := seeded(t)
		if got := c.DeletePattern(tc.pattern); got != tc.removed {
			t.Errorf("%s: removed %d, want %d", name, got, tc.removed)
		}
		for _, k := range tc.gone {
			if present(c, k) {
				t.Errorf("%s: %s survived", name, k)
			}
		}
		for _, k := range tc.kept {
			if !present(c, k) {
				t.Errorf("%s: %s was removed", name, k)
			}
		}
	}
}

// Expired entries go first, then the ones that expire soonest until the cache is under its cap.
func TestSweepDropsExpiredEntriesAndTrimsToTheCap(t *testing.T) {
	clk := newClock()
	c := cache.New(cache.Options{Max: 10, Now: clk.now})
	for i := range 20 {
		c.Set("short:"+string(rune('a'+i)), i, time.Second)
		c.Set("long:"+string(rune('a'+i)), i, 10*time.Minute)
	}
	clk.advance(time.Minute)
	c.Set("probe", 1, 10*time.Minute) // a write after a minute sweeps
	kept := 0
	for i := range 20 {
		for _, k := range []string{"short:", "long:"} {
			if _, ok := cache.Get[int](c, k+string(rune('a'+i))); ok {
				kept++
			}
		}
	}
	if kept != 9 { // 10 left after the sweep, one of them the probe
		t.Errorf("%d entries kept, want 9 and the probe", kept)
	}
	if _, ok := cache.Get[int](c, "short:a"); ok {
		t.Error("an expired entry survived")
	}
}

func TestPlainCacheWithoutRedis(t *testing.T) {
	c := cache.New(cache.Options{})
	c.Set("a", 1, 0)
	if v, ok := cache.Get[int](c, "a"); !ok || v != 1 {
		t.Errorf("get: %v %v", v, ok)
	}
	if !c.Delete("a") {
		t.Error("delete reported nothing removed")
	}
	if _, ok := cache.Get[int](c, "a"); ok {
		t.Error("deleted key still there")
	}
	c.Set("m:1", 1, 0)
	c.Set("m:2", 2, 0)
	if c.DeletePattern("m:*") != 2 {
		t.Error("pattern delete")
	}
	if v, _ := cache.GetOrSet(t.Context(), c, "k", 0, func(context.Context) (int, error) { return 5, nil }); v != 5 {
		t.Errorf("getOrSet: %d", v)
	}
	c.Close()
}

func TestAnEntryOfAnotherTypeIsAMiss(t *testing.T) {
	c := cache.New(cache.Options{})
	c.Set("k", "text", time.Minute)
	if _, ok := cache.Get[int](c, "k"); ok {
		t.Error("a string was read as an int")
	}
}

// A nil cache holds nothing and loads every time.
func TestNilCachePassesThrough(t *testing.T) {
	var c *cache.Cache
	c.Set("k", 1, 0)
	c.Delete("k")
	c.DeletePattern("*")
	c.Close()
	if _, ok := cache.Get[int](c, "k"); ok {
		t.Error("a nil cache held something")
	}
	calls := 0
	for range 2 {
		_, _ = cache.GetOrSet(t.Context(), c, "k", 0, func(context.Context) (int, error) { calls++; return 1, nil })
	}
	if calls != 2 {
		t.Errorf("%d loads, want 2", calls)
	}
}
