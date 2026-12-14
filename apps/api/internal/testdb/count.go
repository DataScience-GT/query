package testdb

import (
	"context"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

// counter records when each query of one CountQueries started and ended, on a
// logical clock that ticks at every start and end.
type counter struct {
	mu    sync.Mutex
	tick  int
	trips []trip
	delay time.Duration
}

type trip struct{ start, end int }

type (
	counterKey struct{}
	tripKey    struct{}
	openTrip   struct {
		c *counter
		i int
	}
)

// CountQueries returns a context whose database calls the pool made by New
// records, and a function that reports their round trips: the longest chain of
// queries in which each started after the one before it ended. Queries that
// overlap share a trip, as the TS tests of the hot paths count them. A call made
// with another context is not counted.
func CountQueries(ctx context.Context) (context.Context, func() int) {
	return CountQueriesWithDelay(ctx, 0)
}

// CountQueriesWithDelay is CountQueries with a simulated round-trip delay on
// each query. Fast localhost queries can otherwise finish before sibling
// goroutines launched in the same parallel wave get scheduled under -race.
func CountQueriesWithDelay(ctx context.Context, delay time.Duration) (context.Context, func() int) {
	c := &counter{delay: delay}
	return context.WithValue(ctx, counterKey{}, c), c.roundTrips
}

func (c *counter) roundTrips() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	// A trip's depth is one more than the deepest trip that ended before it
	// started. Trips are in start order, so those are all earlier in the slice.
	depth := make([]int, len(c.trips))
	longest := 0
	for i, t := range c.trips {
		best := 0
		for j := range i {
			if c.trips[j].end < t.start {
				best = max(best, depth[j])
			}
		}
		depth[i] = best + 1
		longest = max(longest, depth[i])
	}
	return longest
}

// tracer is the pgx tracer of the pools New makes.
type tracer struct{}

func (tracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	c, ok := ctx.Value(counterKey{}).(*counter)
	if !ok {
		return ctx
	}
	c.mu.Lock()
	c.tick++
	i := len(c.trips)
	c.trips = append(c.trips, trip{start: c.tick, end: 1 << 62}) // open until it ends
	delay := c.delay
	c.mu.Unlock()
	if delay > 0 {
		timer := time.NewTimer(delay)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
		}
	}
	return context.WithValue(ctx, tripKey{}, openTrip{c, i})
}

func (tracer) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryEndData) {
	o, ok := ctx.Value(tripKey{}).(openTrip)
	if !ok {
		return
	}
	o.c.mu.Lock()
	defer o.c.mu.Unlock()
	o.c.tick++
	o.c.trips[o.i].end = o.c.tick
}
