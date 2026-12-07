package ratelimit

import (
	"context"
	"math"
	"strconv"
	"time"

	"github.com/DataScience-GT/query/sites/backend/internal/upstash"
)

// sharedMaxWindow is the longest window the shared limiter uses, for buckets that never refill.
const sharedMaxWindow = time.Hour

// Shared is a limit that holds across instances. Cloud Run runs several, and a
// per-instance bucket multiplies every limit by however many are up.
//
// Redis cannot run the bucket atomically without a script, so Shared
// approximates it with a fixed window: Max tokens per window of Max/Refill
// seconds, at most an hour. That is the same sustained rate and burst size. The
// differences are a boundary burst of up to twice the limit, and no exponential
// backoff: a denied caller waits out the window.
//
// It fails open: if Redis is off, errors or times out, the call is judged by the
// in-memory bucket instead. For low-volume, abuse-prone endpoints. The per-call
// guards stay on the in-memory Bucket, because one round trip on every call is
// not worth a coarse flood limit.
type Shared struct {
	link     *upstash.Link
	fallback *Bucket
}

// NewShared returns a Shared. A nil link is Redis off.
func NewShared(link *upstash.Link, fallback *Bucket) *Shared {
	return &Shared{link: link, fallback: fallback}
}

// Consume takes cost tokens from the shared bucket of id.
func (s *Shared) Consume(ctx context.Context, id string, l Limit, cost int) Result {
	if !s.link.Live() {
		return s.fallback.Consume(id, l, cost)
	}
	window := sharedMaxWindow
	if l.Refill > 0 {
		window = time.Duration(max(1, min(math.Ceil(l.Max/l.Refill), sharedMaxWindow.Seconds()))) * time.Second
	}
	now := s.link.Time()
	index := now.UnixMilli() / window.Milliseconds()
	key := s.link.Prefix + "rl:" + id + ":" + strconv.FormatInt(index, 10)
	var used int64
	err := s.link.Do(ctx, "rate limit", func(ctx context.Context) (err error) {
		used, err = s.link.Redis.Incr(ctx, key, cost, 2*window)
		return err
	})
	if err != nil {
		return s.fallback.Consume(id, l, cost)
	}
	if float64(used) <= l.Max {
		return Result{Allowed: true}
	}
	end := time.UnixMilli((index + 1) * window.Milliseconds())
	return Result{RetryAfter: max(1, seconds(end.Sub(now)))}
}
