package cache

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/DataScience-GT/query/sites/backend/internal/upstash"
)

// Cross-instance invalidation over a Redis stream.
//
// Why a bus and not a shared cache: the cache holds live Go values and is read
// from the hot path. A shared cache would put a network hop on every read. The
// bug being fixed is a stale read after a write on another instance, and that
// only needs the invalidation shared. Each instance keeps its fast in-memory
// cache. A delete on any of them is appended to one stream, and every instance
// polls the stream and applies the same delete locally.
//
// A write on instance A is visible on instance B within one poll interval plus
// a round trip, as long as B is running. GetOrSet also catches up before it
// answers if B has not polled within an interval, which covers an idle instance
// that was throttled. If a poll fails the cursor does not move, so the next one
// replays what was missed, and after any failed poll the whole local cache is
// dropped on recovery, because the stream may have been trimmed meanwhile.

const (
	streamMaxLen = 500
	pollBatch    = 200
)

type bus struct {
	link      *upstash.Link
	stream    string
	nonce     string // tells our own messages, already applied here, from the others'
	pollEvery time.Duration
	apply     func(pattern string)
	clearAll  func()

	mu      sync.Mutex
	cursor  string
	lastAt  time.Time
	missed  bool
	polling singleflight.Group

	stop       chan struct{}
	stopped    chan struct{}
	publishing sync.WaitGroup
}

func newBus(link *upstash.Link, pollEvery time.Duration, apply func(string), clearAll func()) *bus {
	nonce := make([]byte, 8)
	_, _ = rand.Read(nonce)
	b := &bus{
		link: link, stream: link.Prefix + "cache:inv", nonce: hex.EncodeToString(nonce),
		pollEvery: pollEvery, apply: apply, clearAll: clearAll, cursor: "0-0",
		stop: make(chan struct{}), stopped: make(chan struct{}),
	}
	go b.loop()
	return b
}

func (b *bus) loop() {
	defer close(b.stopped)
	t := time.NewTicker(b.pollEvery)
	defer t.Stop()
	for {
		select {
		case <-t.C:
			b.poll(context.Background())
		case <-b.stop:
			return
		}
	}
}

func (b *bus) close() {
	if b != nil {
		close(b.stop)
		<-b.stopped
		b.publishing.Wait()
	}
}

// publish sends pattern to the other instances without making the caller wait:
// the local delete already happened, and a failure is only logged.
func (b *bus) publish(pattern string) {
	if b == nil || !b.link.Live() {
		return
	}
	b.publishing.Add(1)
	go func() {
		defer b.publishing.Done()
		_ = b.link.Do(context.Background(), "cache invalidation publish", func(ctx context.Context) error {
			return b.link.Redis.Add(ctx, b.stream, streamMaxLen, "n", b.nonce, "p", pattern)
		})
	}()
}

// ensureFresh polls if the last poll is older than an interval.
func (b *bus) ensureFresh(ctx context.Context) {
	if b == nil {
		return
	}
	b.mu.Lock()
	stale := b.link.Time().Sub(b.lastAt) >= b.pollEvery
	b.mu.Unlock()
	if stale {
		b.poll(ctx)
	}
}

// poll applies what the other instances deleted. Callers that arrive while a
// poll runs wait for it.
func (b *bus) poll(ctx context.Context) {
	if !b.link.Live() {
		return
	}
	_, _, _ = b.polling.Do("poll", func() (any, error) {
		b.pollOnce(ctx)
		return nil, nil
	})
}

func (b *bus) pollOnce(ctx context.Context) {
	// Stamped before the attempt: while Redis is down, GetOrSet pays the timeout
	// once per interval, not once per call.
	b.mu.Lock()
	b.lastAt = b.link.Time()
	cursor := b.cursor
	b.mu.Unlock()
	for {
		var batch []upstash.Entry
		err := b.link.Do(ctx, "cache invalidation poll", func(ctx context.Context) (err error) {
			batch, err = b.link.Redis.Range(ctx, b.stream, "("+cursor, pollBatch)
			return err
		})
		b.mu.Lock()
		if err != nil {
			b.missed = true
			b.mu.Unlock()
			return
		}
		missed := b.missed
		b.missed = false
		b.mu.Unlock()
		if missed {
			b.clearAll()
		}
		for _, e := range batch {
			if e.Fields["n"] != b.nonce && e.Fields["p"] != "" {
				b.apply(e.Fields["p"])
			}
			cursor = e.ID
		}
		b.mu.Lock()
		b.cursor = cursor
		b.mu.Unlock()
		if len(batch) < pollBatch {
			return
		}
	}
}
