package status

import (
	"context"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
)

const (
	day = 24 * time.Hour
	// errorRateLimit is the share of server errors at which a bucket is down.
	// It is ERROR_RATE_LIMIT in the site's uptime rules, which judge a bucket the
	// same way.
	errorRateLimit = 0.05
	// readTimeout is how long one read waits: a connection that stops answering
	// must read as Down, not hang the page.
	readTimeout = 3 * time.Second
	// daysTTL is how long the finished days are kept. They do not change, so they
	// are read once and kept for hours.
	daysTTL = 6 * time.Hour
	// summaryTTL is how long a whole summary, a failed one too, is reused. The
	// method is public, and each uncached read would wake a sleeping Neon compute
	// and take a pooled connection; the page asks once every five minutes.
	summaryTTL = 15 * time.Second
	// bucketsPerDay and historyDays size the two reads: 288 buckets, 90 days.
	bucketsPerDay = int(day / bucketLen)
	historyDays   = 90
)

// Live is a database check taken while the summary was read.
type Live struct {
	DBOK      bool
	DBMs      int32
	CheckedAt time.Time
}

// Bucket is one five-minute window, summed across instances.
type Bucket struct {
	Start    time.Time
	Requests int32
	Errors   int32
	// P95Ms and P99Ms are the slowest instance's. P99Ms is nil for rows from
	// before p99 was recorded.
	P95Ms int32
	P99Ms *int32
	DBOK  bool
	DBMs  int32
}

// Day is one UTC day of buckets.
type Day struct {
	Day        string // YYYY-MM-DD
	Requests   int32
	Errors     int32
	WorstP95Ms int32
	// WorstP99Ms is nil when no bucket of the day recorded a p99.
	WorstP99Ms      *int32
	MinutesWithData int32
	MinutesDBDown   int32
	MinutesUp       int32
}

// Summary is everything /status renders: aggregates only.
type Summary struct {
	GeneratedAt time.Time
	Live        Live
	// HistoryOK is false when the history could not be read; Hours and Days are
	// then empty.
	HistoryOK bool
	// Hours is the last 24 hours, oldest first.
	Hours []Bucket
	// Days is the 89 finished UTC days before today and then today, oldest first.
	Days []Day
}

// Reader reads the history.
type Reader struct {
	q       *dbq.Queries
	now     func() time.Time
	timeout time.Duration

	mu       sync.Mutex // held while a summary is read, so one read serves every caller
	last     Summary
	lastAt   time.Time // when last was read; zero before the first read
	daysKey  string    // the UTC day the cached days were read on
	daysAt   time.Time
	pastDays []Day
}

// NewReader reads through db.
func NewReader(db dbq.DBTX) *Reader {
	return &Reader{q: dbq.New(db), now: time.Now, timeout: readTimeout}
}

// Summary pings the database and reads the history. A database that is asleep or
// unreachable gives an empty history and a Down check rather than an error.
func (r *Reader) Summary(ctx context.Context) Summary {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	if !r.lastAt.IsZero() && now.Sub(r.lastAt) < summaryTTL {
		return r.last
	}
	// The caller that starts the read may hang up while others wait on it, and its
	// answer is everyone's for the next summaryTTL.
	ctx = context.WithoutCancel(ctx)
	out := Summary{GeneratedAt: now, Live: r.ping(ctx)}
	if out.Live.DBOK {
		if hours, days, err := r.history(ctx, now); err == nil {
			out.HistoryOK, out.Hours, out.Days = true, hours, days
		}
	}
	r.last, r.lastAt = out, now
	return out
}

func (r *Reader) ping(ctx context.Context) Live {
	live := Live{CheckedAt: r.now()}
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	start := time.Now()
	live.DBOK = r.q.Ping(ctx) == nil
	live.DBMs = sinceMs(start)
	return live
}

// history reads the last 24 hours and the finished days together. Today is
// folded from the 24 hour rows, not scanned again.
func (r *Reader) history(ctx context.Context, now time.Time) ([]Bucket, []Day, error) {
	now = now.UTC()
	lastBucket := now.Truncate(bucketLen)
	todayStart := now.Truncate(day)

	var hours []Bucket
	var past []Day
	g, ctx := errgroup.WithContext(ctx)
	g.Go(func() error {
		ctx, cancel := context.WithTimeout(ctx, r.timeout)
		defer cancel()
		rows, err := r.q.StatusBuckets(ctx, lastBucket.Add(-time.Duration(bucketsPerDay-1)*bucketLen))
		for _, row := range rows {
			b := Bucket{Start: row.BucketStart, Requests: row.Requests, Errors: row.Errors, P95Ms: row.P95Ms, DBOK: row.DbOk, DBMs: row.DbMs}
			if row.HasP99 {
				b.P99Ms = &row.P99Ms
			}
			hours = append(hours, b)
		}
		return err
	})
	g.Go(func() (err error) {
		past, err = r.finishedDays(ctx, now, todayStart)
		return err
	})
	if err := g.Wait(); err != nil {
		return nil, nil, err
	}

	if today := dayFromBuckets(hours, todayStart.Format(time.DateOnly)); today != nil {
		past = append(past[:len(past):len(past)], *today)
	}
	return hours, past, nil
}

// finishedDays reads the days before today, or reuses the last read. The cache
// is keyed on the UTC day, so it rolls over at midnight, and a failed read is
// never cached, so it is retried on the next call.
func (r *Reader) finishedDays(ctx context.Context, now, todayStart time.Time) ([]Day, error) {
	key := todayStart.Format(time.DateOnly)
	if r.daysKey == key && now.Sub(r.daysAt) < daysTTL {
		return r.pastDays, nil
	}
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	rows, err := r.q.StatusDays(ctx, dbq.StatusDaysParams{
		ErrorRateLimit: errorRateLimit,
		Since:          todayStart.Add(-(historyDays - 1) * day),
		Until:          todayStart,
	})
	if err != nil {
		return nil, err
	}
	days := make([]Day, len(rows))
	for i, row := range rows {
		days[i] = Day{
			Day:             row.Day,
			Requests:        row.Requests,
			Errors:          row.Errors,
			WorstP95Ms:      row.WorstP95Ms,
			MinutesWithData: row.Buckets * minutesPerBucket,
			MinutesDBDown:   row.BucketsDbDown * minutesPerBucket,
			MinutesUp:       row.BucketsUp * minutesPerBucket,
		}
		if row.HasP99 {
			days[i].WorstP99Ms = &row.WorstP99Ms
		}
	}
	r.daysKey, r.daysAt, r.pastDays = key, now, days
	return days, nil
}

const minutesPerBucket = int32(bucketLen / time.Minute)

// isUp is the uptime rule for a bucket: the database answered and fewer than 5%
// of requests were server errors.
func (b Bucket) isUp() bool {
	return b.DBOK && (b.Requests == 0 || float64(b.Errors)/float64(b.Requests) < errorRateLimit)
}

// dayFromBuckets is one UTC day's entry, aggregated from that day's buckets the
// way the history query does it, or nil when the day has no buckets.
func dayFromBuckets(buckets []Bucket, date string) *Day {
	var d Day
	var n int32
	for _, b := range buckets {
		if b.Start.UTC().Format(time.DateOnly) != date {
			continue
		}
		n++
		d.Requests += b.Requests
		d.Errors += b.Errors
		d.WorstP95Ms = max(d.WorstP95Ms, b.P95Ms)
		if b.P99Ms != nil && (d.WorstP99Ms == nil || *b.P99Ms > *d.WorstP99Ms) {
			d.WorstP99Ms = b.P99Ms
		}
		if !b.DBOK {
			d.MinutesDBDown += minutesPerBucket
		}
		if b.isUp() {
			d.MinutesUp += minutesPerBucket
		}
	}
	if n == 0 {
		return nil
	}
	d.Day, d.MinutesWithData = date, n*minutesPerBucket
	return &d
}
