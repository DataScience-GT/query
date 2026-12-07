// ports: packages/api/src/.internal-tests/shared-redis.test.ts (cross-instance cache invalidation, off until UPSTASH_REDIS_FROM)
package cache

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/DataScience-GT/query/sites/backend/internal/upstash"
	"github.com/DataScience-GT/query/sites/backend/internal/upstash/upstashtest"
)

type testClock struct{ t atomic.Int64 }

func (c *testClock) now() time.Time          { return time.Unix(0, c.t.Load()) }
func (c *testClock) advance(d time.Duration) { c.t.Add(int64(d)) }

// instances are two caches that share fake Redis through one link, as two
// goroutines of a process would, and are polled by hand.
func instances(t *testing.T, from time.Duration) (a, b *Cache, redis *upstashtest.Fake, clk *testClock, log *bytes.Buffer) {
	t.Helper()
	redis, clk, log = &upstashtest.Fake{}, &testClock{}, &bytes.Buffer{}
	clk.advance(time.Hour)
	link := &upstash.Link{Redis: redis, Prefix: "query:test:", From: clk.now().Add(from), Now: clk.now, Log: slog.New(slog.NewTextHandler(log, nil))}
	mk := func() *Cache {
		c := New(Options{Link: link, PollEvery: time.Hour, Now: clk.now})
		t.Cleanup(c.Close)
		return c
	}
	return mk(), mk(), redis, clk, log
}

func fleet(t *testing.T) (a, b *Cache, redis *upstashtest.Fake, clk *testClock, log *bytes.Buffer) {
	t.Helper()
	return instances(t, 0)
}

// settle makes a's publishes land and b's next poll read them.
func settle(a, b *Cache) {
	a.bus.publishing.Wait()
	b.bus.poll(context.Background())
}

func has(c *Cache, key string) bool { _, ok := Get[any](c, key); return ok }

func TestADeleteOnOneInstanceEvictsTheOther(t *testing.T) {
	a, b, _, _, _ := fleet(t)
	a.Set("member:u1", 1, 0)
	b.Set("member:u1", 1, 0)
	a.Delete("member:u1")
	if has(a, "member:u1") {
		t.Error("the writer kept it")
	}
	a.bus.publishing.Wait()
	if !has(b, "member:u1") {
		t.Error("the other instance lost it before it polled")
	}
	settle(a, b)
	if has(b, "member:u1") {
		t.Error("the other instance kept it after a poll")
	}
}

func TestAPatternDeleteReachesTheOtherInstance(t *testing.T) {
	a, b, _, _, _ := fleet(t)
	b.Set("member:me:u1", 1, 0)
	b.Set("member:me:u1:x", 2, 0)
	b.Set("other", 3, 0)
	a.DeletePattern("member:me:u1*")
	settle(a, b)
	if has(b, "member:me:u1") || has(b, "member:me:u1:x") || !has(b, "other") {
		t.Error("the pattern did not reach b exactly")
	}
}

// What the writer cached again after its own delete is not wiped by its own message coming back.
func TestOwnMessagesAreNotAppliedTwice(t *testing.T) {
	a, _, _, _, _ := fleet(t)
	a.Set("k", 1, 0)
	a.Delete("k")
	a.Set("k", 2, 0)
	a.bus.publishing.Wait()
	a.bus.poll(context.Background())
	if v, _ := Get[int](a, "k"); v != 2 {
		t.Errorf("got %d, want the value cached after the delete", v)
	}
}

func TestGetOrSetCatchesUpFirstWhenThisInstanceHasNotPolledLately(t *testing.T) {
	a, b, _, clk, _ := fleet(t)
	b.Set("k", "old", 0)
	b.bus.poll(context.Background()) // b is up to date
	a.Delete("k")
	a.bus.publishing.Wait()
	clk.advance(time.Hour) // b has not polled for longer than an interval
	v, _ := GetOrSet(context.Background(), b, "k", 0, func(context.Context) (string, error) { return "fresh", nil })
	if v != "fresh" {
		t.Errorf("got %q: b answered from the entry another instance deleted", v)
	}
}

func TestRedisDownKeepsEachInstanceWorkingAndLogsOnce(t *testing.T) {
	a, b, redis, _, log := fleet(t)
	redis.SetMode(upstashtest.Down)
	a.Set("k", 1, 0)
	a.Delete("k")
	if has(a, "k") {
		t.Error("a local delete did not work")
	}
	settle(a, b)
	if v, _ := GetOrSet(context.Background(), b, "x", 0, func(context.Context) (int, error) { return 7, nil }); v != 7 {
		t.Errorf("got %d", v)
	}
	if lines := strings.Count(log.String(), "\n"); lines != 1 {
		t.Errorf("%d log lines for several failures, want 1:\n%s", lines, log)
	}
}

func TestACacheIsDroppedAfterAMissedPollOnceRedisReturns(t *testing.T) {
	_, b, redis, _, _ := fleet(t)
	b.Set("k", 1, 0)
	redis.SetMode(upstashtest.Down)
	b.bus.poll(context.Background())
	if !has(b, "k") {
		t.Error("the cache was dropped while Redis was down")
	}
	redis.SetMode(upstashtest.OK)
	b.bus.poll(context.Background())
	if has(b, "k") {
		t.Error("the cache survived a gap in what it could see")
	}
}

func TestNothingIsSentBeforeTheStartTime(t *testing.T) {
	a, b, redis, clk, _ := instances(t, 10*time.Second)

	b.Set("k", 1, 0)
	a.Delete("k")
	settle(a, b)
	if v, _ := GetOrSet(context.Background(), b, "k", 0, func(context.Context) (int, error) { return 2, nil }); v != 1 {
		t.Errorf("got %d, want b's own entry: a's delete was shared before the start", v)
	}
	if redis.Commands() != 0 {
		t.Errorf("%d commands sent before the start time", redis.Commands())
	}

	clk.advance(10 * time.Second)
	a.Delete("k")
	settle(a, b)
	if has(b, "k") {
		t.Error("the delete was not shared after the start time")
	}
}

// The poll loop does the same without a hand on it.
func TestThePollLoopAppliesDeletesWithinAnInterval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		redis := &upstashtest.Fake{}
		mk := func() *Cache {
			return New(Options{Link: &upstash.Link{Redis: redis, Prefix: "query:test:", Log: slog.New(slog.NewTextHandler(io.Discard, nil))}})
		}
		a, b := mk(), mk()
		defer a.Close()
		defer b.Close()
		a.Set("member:u1", 1, 0)
		b.Set("member:u1", 1, 0)
		a.Delete("member:u1")
		synctest.Wait()
		if !has(b, "member:u1") {
			t.Error("not yet")
		}
		time.Sleep(2100 * time.Millisecond)
		if has(b, "member:u1") {
			t.Error("b kept it after an interval")
		}
	})
}
