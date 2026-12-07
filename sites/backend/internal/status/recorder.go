// Package status records the uptime history behind /status and reads it back.
//
// Real traffic is the only probe: every call is counted into an in-process
// five-minute bucket, and the first call to land in a later bucket writes the
// finished one to Postgres. There is no timer and no worker, so a quiet instance
// writes nothing and a quiet hour is "no data", never "down". Rows are per
// instance because Cloud Run autoscales and in-process state dies with the
// instance; readers sum across instances.
package status

import (
	"context"
	"crypto/rand"
	"math"
	mathrand "math/rand/v2"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	"github.com/DataScience-GT/query/sites/backend/internal/metrics"
)

const (
	// bucketLen is how long one row of the history covers.
	bucketLen = 5 * time.Minute
	// retention is how long a row is kept.
	retention  = 90 * 24 * time.Hour
	pruneEvery = 24 * time.Hour
	// maxSamples is the durations kept per bucket. Beyond this, reservoir sampling.
	maxSamples = 500
	// retryLimit is one hour of failed writes. Past this the oldest is dropped.
	retryLimit = 12
	// pingTimeout stops a stalled database from holding the flush chain forever.
	pingTimeout = 3 * time.Second
	// ioTimeout bounds a write or a prune, as the pool has no acquire deadline.
	ioTimeout = 10 * time.Second
)

// Row is one finished bucket of one instance.
type Row = dbq.UpsertStatusSampleParams

// Deps is what a Recorder needs from the outside. All of it is the database's but
// the clock and the dice, which a test pins.
type Deps struct {
	Now      func() time.Time
	Instance string
	// Ping is `select 1`, timed. It must return, reporting a failure as ok false.
	Ping func(context.Context) (ok bool, ms int32)
	// Write upserts the row. A retry may repeat a write that already committed.
	Write        func(context.Context, Row) error
	Prune        func(ctx context.Context, cutoff time.Time) error
	OnWriteError func()
	// Rand is a number in [0, 1).
	Rand func() float64
}

// Recorder counts calls into buckets and writes each finished one. Writes are
// fire-and-forget: they never delay or fail the call that triggered them. A
// bucket that cannot be written is retried with the next flush, up to retryLimit
// buckets, then dropped and counted.
type Recorder struct {
	d Deps

	mu        sync.Mutex
	open      *bucket
	seen      int       // calls counted into open, for the reservoir
	lastPrune time.Time // zero, so the first flush prunes: instances are short-lived and may never live a full day
	queue     []*finished
	draining  bool
	wg        sync.WaitGroup // the drain goroutine, for a test to wait on
}

type bucket struct {
	start    time.Time
	requests int32
	errors   int32
	samples  []float64
}

// finished is a bucket waiting for its write. ping is taken on the first
// attempt and kept across retries, so a database that was down when the bucket
// closed still says so.
type finished struct {
	row  Row
	ping *pinged
}

type pinged struct {
	ok bool
	ms int32
}

// NewRecorder counts into the buckets d describes.
func NewRecorder(d Deps) *Recorder { return &Recorder{d: d} }

// NewPoolRecorder records into pool's status_sample table, as an instance of its own.
func NewPoolRecorder(pool *pgxpool.Pool) *Recorder {
	q := dbq.New(pool)
	return NewRecorder(Deps{
		Now:      time.Now,
		Instance: rand.Text(),
		Ping: func(ctx context.Context) (bool, int32) {
			ctx, cancel := context.WithTimeout(ctx, pingTimeout)
			defer cancel()
			start := time.Now()
			err := q.Ping(ctx)
			return err == nil, sinceMs(start)
		},
		Write: func(ctx context.Context, row Row) error {
			ctx, cancel := context.WithTimeout(ctx, ioTimeout)
			defer cancel()
			return q.UpsertStatusSample(ctx, row)
		},
		Prune: func(ctx context.Context, cutoff time.Time) error {
			ctx, cancel := context.WithTimeout(ctx, ioTimeout)
			defer cancel()
			return q.PruneStatusSamples(ctx, cutoff)
		},
		OnWriteError: metrics.StatusSampleWriteFailures.Inc,
		Rand:         mathrand.Float64,
	})
}

// Record counts one call. It never blocks on the database and never fails.
func (r *Recorder) Record(d time.Duration, serverError bool) {
	ms := float64(d) / float64(time.Millisecond)
	r.mu.Lock()
	defer r.mu.Unlock()
	start := r.d.Now().Truncate(bucketLen)
	if r.open != nil && start.After(r.open.start) {
		r.flush(r.open)
		r.open = nil
	}
	if r.open == nil {
		r.open = &bucket{start: start}
		r.seen = 0
	}
	r.open.requests++
	if serverError {
		r.open.errors++
	}
	r.seen++
	if len(r.open.samples) < maxSamples {
		r.open.samples = append(r.open.samples, ms)
	} else if slot := int(r.d.Rand() * float64(r.seen)); slot < maxSamples {
		r.open.samples[slot] = ms
	}
}

// flush queues a finished bucket and makes sure a drain is running. The caller
// holds r.mu.
func (r *Recorder) flush(b *bucket) {
	r.queue = append(r.queue, &finished{row: Row{
		BucketStart: b.start,
		InstanceID:  r.d.Instance,
		Requests:    b.requests,
		Errors:      b.errors,
		P50Ms:       int32(math.Round(percentile(b.samples, 0.5))),
		P95Ms:       int32(math.Round(percentile(b.samples, 0.95))),
		P99Ms:       new(int32(math.Round(percentile(b.samples, 0.99)))),
	}})
	for len(r.queue) > retryLimit {
		r.queue = r.queue[1:]
		r.d.OnWriteError()
	}
	// One drain at a time, so a slow database queues at most one writer instead of
	// piling up connections.
	if !r.draining {
		r.draining = true
		r.wg.Go(r.drain)
	}
}

// drain writes the queue and then prunes, until the queue is empty or a write
// fails. A failed write stops it: the database is probably down, and the rest
// would only fail the same way.
func (r *Recorder) drain() {
	for {
		ok := r.writeQueue()
		r.pruneIfDue()
		r.mu.Lock()
		if !ok || len(r.queue) == 0 {
			r.draining = false
			r.mu.Unlock()
			return
		}
		r.mu.Unlock()
	}
}

func (r *Recorder) writeQueue() bool {
	ctx := context.Background()
	for {
		r.mu.Lock()
		if len(r.queue) == 0 {
			r.mu.Unlock()
			return true
		}
		b := r.queue[0]
		r.mu.Unlock()

		if b.ping == nil {
			ok, ms := r.d.Ping(ctx)
			b.ping = &pinged{ok, ms}
		}
		row := b.row
		row.DbOk, row.DbMs = b.ping.ok, b.ping.ms
		if err := r.d.Write(ctx, row); err != nil {
			r.d.OnWriteError()
			return false
		}
		// By identity: a stalled write may outlive its place in the queue (evicted
		// by flush), and dropping the first element would lose the next bucket.
		r.mu.Lock()
		if i := slices.Index(r.queue, b); i >= 0 {
			r.queue = slices.Delete(r.queue, i, i+1)
		}
		r.mu.Unlock()
	}
}

func (r *Recorder) pruneIfDue() {
	now := r.d.Now()
	r.mu.Lock()
	due := now.Sub(r.lastPrune) >= pruneEvery
	if due {
		r.lastPrune = now
	}
	r.mu.Unlock()
	if due && r.d.Prune(context.Background(), now.Add(-retention)) != nil {
		r.d.OnWriteError()
	}
}

// sinceMs is the milliseconds since start, rounded. It times a database check,
// which is cut off at a few seconds.
func sinceMs(start time.Time) int32 {
	return int32(time.Since(start).Round(time.Millisecond).Milliseconds()) //nolint:gosec // bounded by the check's timeout
}

// percentile is the nearest-rank percentile of an unsorted list, 0 for an empty one.
func percentile(values []float64, q float64) float64 {
	if len(values) == 0 {
		return 0
	}
	sorted := slices.Clone(values)
	sort.Float64s(sorted)
	rank := max(1, int(math.Ceil(q*float64(len(sorted)))))
	return sorted[rank-1]
}
