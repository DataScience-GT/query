// ports: packages/api/src/services/status-samples.test.ts (the error classification is in internal/metrics)
package status

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

var t0 = time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)

type harness struct {
	r     *Recorder
	clock atomic.Int64 // unix ms

	mu       sync.Mutex
	rows     []Row
	prunes   []time.Time
	failures atomic.Int32
	failing  atomic.Bool
	pings    []struct {
		ok bool
		ms int32
	}
	pinged atomic.Int32
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{}
	h.clock.Store(t0.Add(time.Second).UnixMilli())
	h.r = NewRecorder(Deps{
		Now:      func() time.Time { return time.UnixMilli(h.clock.Load()).UTC() },
		Instance: "i-1",
		Ping: func(context.Context) (bool, int32) {
			n := int(h.pinged.Add(1)) - 1
			h.mu.Lock()
			defer h.mu.Unlock()
			if n < len(h.pings) {
				return h.pings[n].ok, h.pings[n].ms
			}
			return true, 7
		},
		Write: func(_ context.Context, row Row) error {
			if h.failing.Load() {
				return errors.New("db down")
			}
			h.mu.Lock()
			h.rows = append(h.rows, row)
			h.mu.Unlock()
			return nil
		},
		Prune: func(_ context.Context, cutoff time.Time) error {
			h.mu.Lock()
			h.prunes = append(h.prunes, cutoff)
			h.mu.Unlock()
			return nil
		},
		OnWriteError: func() { h.failures.Add(1) },
		Rand:         func() float64 { return 0 },
	})
	return h
}

func (h *harness) advance(d time.Duration) { h.clock.Add(d.Milliseconds()) }

// settle waits for every write started so far.
func (h *harness) settle() { h.r.wg.Wait() }

func (h *harness) pending() int {
	h.r.mu.Lock()
	defer h.r.mu.Unlock()
	return len(h.r.queue)
}

func ms(n int) time.Duration { return time.Duration(n) * time.Millisecond }

func TestPercentileUsesNearestRankAndIsZeroWhenEmpty(t *testing.T) {
	t.Parallel()
	if got := percentile(nil, 0.95); got != 0 {
		t.Errorf("empty: %v", got)
	}
	values := make([]float64, 100)
	for i := range values {
		values[i] = float64(100 - i) // unsorted
	}
	if got := percentile(values, 0.5); got != 50 {
		t.Errorf("p50 = %v", got)
	}
	if got := percentile(values, 0.95); got != 95 {
		t.Errorf("p95 = %v", got)
	}
}

func TestABucketStartsOnTheFiveMinute(t *testing.T) {
	h := newHarness(t)
	h.clock.Store(t0.Add(4*time.Minute + 59*time.Second).UnixMilli())
	h.r.Record(ms(1), false)
	h.advance(time.Second) // now in the next bucket
	h.r.Record(ms(1), false)
	h.settle()
	if len(h.rows) != 1 || !h.rows[0].BucketStart.Equal(t0) {
		t.Errorf("rows = %+v", h.rows)
	}
}

func TestNothingIsWrittenWhileTheBucketIsOpen(t *testing.T) {
	h := newHarness(t)
	h.r.Record(ms(10), false)
	h.advance(time.Minute)
	h.r.Record(ms(20), false)
	h.settle()
	if len(h.rows) != 0 {
		t.Errorf("rows = %+v", h.rows)
	}
}

func TestTheFinishedBucketIsWrittenWhenACallLandsInALaterOne(t *testing.T) {
	h := newHarness(t)
	for i := 1; i <= 20; i++ {
		h.r.Record(ms(i*10), i == 3)
	}
	h.advance(bucketLen)
	h.r.Record(ms(5), false)
	h.settle()

	if len(h.rows) != 1 {
		t.Fatalf("rows = %+v", h.rows)
	}
	got := h.rows[0]
	p99 := int32(200)
	if !got.BucketStart.Equal(t0) || got.InstanceID != "i-1" || got.Requests != 20 || got.Errors != 1 ||
		got.P50Ms != 100 || got.P95Ms != 190 || got.P99Ms == nil || *got.P99Ms != p99 || !got.DbOk || got.DbMs != 7 {
		t.Errorf("row = %+v (p99 %v)", got, got.P99Ms)
	}
}

// A call never waits for the write, whatever the database does.
func TestRecordDoesNotWaitForTheWrite(t *testing.T) {
	h := newHarness(t)
	release := make(chan struct{})
	h.r.d.Write = func(context.Context, Row) error { <-release; return nil }
	h.r.Record(ms(10), false)
	h.advance(bucketLen)

	done := make(chan struct{})
	go func() { h.r.Record(ms(10), false); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Record waited for the write")
	}
	close(release)
	h.settle()
}

func TestAFailedWriteIsCountedAndTheBucketRetriedOnTheNextFlush(t *testing.T) {
	h := newHarness(t)
	h.failing.Store(true)
	h.r.Record(ms(10), false)
	h.advance(bucketLen)
	h.r.Record(ms(10), true)
	h.settle()
	if got := h.failures.Load(); got != 1 {
		t.Errorf("failures = %d, want 1", got)
	}
	if got := h.pending(); got != 1 {
		t.Errorf("pending = %d, want 1", got)
	}

	h.failing.Store(false)
	h.advance(bucketLen)
	h.r.Record(ms(10), false)
	h.settle()
	if got := h.pending(); got != 0 {
		t.Errorf("pending = %d, want 0", got)
	}
	if len(h.rows) != 2 || !h.rows[0].BucketStart.Equal(t0) || !h.rows[1].BucketStart.Equal(t0.Add(bucketLen)) {
		t.Errorf("rows = %+v", h.rows)
	}
}

func TestTheDatabaseCheckTakenOnTheFirstAttemptIsKept(t *testing.T) {
	h := newHarness(t)
	h.pings = append(h.pings, struct {
		ok bool
		ms int32
	}{false, 3000})
	h.failing.Store(true)
	h.r.Record(ms(10), false)
	h.advance(bucketLen)
	h.r.Record(ms(10), false)
	h.settle()

	h.failing.Store(false)
	h.advance(bucketLen)
	h.r.Record(ms(10), false)
	h.settle()

	if len(h.rows) == 0 || h.rows[0].DbOk || h.rows[0].DbMs != 3000 {
		t.Errorf("rows = %+v", h.rows)
	}
}

func TestTheRetryQueueIsBounded(t *testing.T) {
	h := newHarness(t)
	h.failing.Store(true)
	for range 30 {
		h.r.Record(ms(10), false)
		h.advance(bucketLen)
	}
	h.settle()
	if got := h.pending(); got > retryLimit {
		t.Errorf("pending = %d, over %d", got, retryLimit)
	}
	if h.failures.Load() == 0 {
		t.Error("no failure counted")
	}
}

func TestABoundedSampleOfDurationsIsKept(t *testing.T) {
	h := newHarness(t)
	for i := range 5000 {
		h.r.Record(ms(i), false)
	}
	h.advance(bucketLen)
	h.r.Record(ms(1), false)
	h.settle()
	if len(h.rows) != 1 || h.rows[0].Requests != 5000 || h.rows[0].P95Ms <= 0 {
		t.Errorf("rows = %+v", h.rows)
	}
	if got := len(h.r.open.samples); got > maxSamples {
		t.Errorf("open bucket holds %d samples", got)
	}
}

func TestPruningRunsAtMostOnceADayToANinetyDayCutoff(t *testing.T) {
	h := newHarness(t)
	h.r.Record(ms(1), false)
	h.advance(bucketLen)
	h.r.Record(ms(1), false)
	h.settle()
	// The first flush prunes, so a short-lived instance still cleans up.
	if len(h.prunes) != 1 {
		t.Fatalf("prunes = %v", h.prunes)
	}
	if want := t0.Add(time.Second + bucketLen - retention); !h.prunes[0].Equal(want) {
		t.Errorf("first cutoff %v, want %v", h.prunes[0], want)
	}

	h.advance(bucketLen)
	h.r.Record(ms(1), false)
	h.settle()
	if len(h.prunes) != 1 {
		t.Fatalf("pruned again within a day: %v", h.prunes)
	}

	// Settle before the clock moves again: the flush this record starts prunes
	// at whatever time it reads, so the cutoff is only fixed once it has run.
	h.advance(24 * time.Hour)
	h.r.Record(ms(1), false)
	h.settle()
	h.advance(bucketLen)
	h.r.Record(ms(1), false)
	h.settle()
	if len(h.prunes) != 2 {
		t.Fatalf("prunes = %v", h.prunes)
	}
	if want := t0.Add(time.Second + 2*bucketLen + 24*time.Hour - retention); !h.prunes[1].Equal(want) {
		t.Errorf("second cutoff %v, want %v", h.prunes[1], want)
	}
}

// A stalled write may outlive its place in the queue, and removing the bucket it
// wrote must not remove the next one, which was never written.
func TestAStalledWriteDoesNotRemoveABucketItDidNotWrite(t *testing.T) {
	h := newHarness(t)
	started, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	var written []time.Time
	var mu sync.Mutex
	h.r.d.Write = func(_ context.Context, row Row) error {
		if calls.Add(1) == 1 {
			close(started)
			<-release // the first write stalls; later ones succeed at once
		}
		mu.Lock()
		written = append(written, row.BucketStart)
		mu.Unlock()
		return nil
	}
	h.r.Record(ms(1), false)
	h.advance(bucketLen)
	h.r.Record(ms(1), false) // flushes t0; its write now stalls
	<-started
	// 13 more buckets finish: the queue evicts the stalled t0 and t0+1.
	for range 13 {
		h.advance(bucketLen)
		h.r.Record(ms(1), false)
	}
	close(release)
	h.settle()

	mu.Lock()
	defer mu.Unlock()
	if len(written) == 0 || !written[0].Equal(t0) {
		t.Fatalf("written = %v", written)
	}
	found := false
	for _, w := range written {
		found = found || w.Equal(t0.Add(2*bucketLen))
	}
	if !found {
		t.Errorf("t0+2 was dropped: %v", written)
	}
	if got := h.pending(); got != 0 {
		t.Errorf("pending = %d", got)
	}
}
