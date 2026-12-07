// ports: sites/mainweb/app/status/load.test.ts (the deadlines); the history reads are new, from sites/mainweb/app/status/load.ts
package status

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	"github.com/DataScience-GT/query/sites/backend/internal/testdb"
)

// stalled is a database whose connection stops answering: a ping answers when
// pingOK, and everything else waits for its deadline.
type stalled struct{ pingOK bool }

func (s stalled) Exec(ctx context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
	if s.pingOK {
		return pgconn.CommandTag{}, nil
	}
	<-ctx.Done()
	return pgconn.CommandTag{}, ctx.Err()
}

func (stalled) Query(ctx context.Context, _ string, _ ...any) (pgx.Rows, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func (stalled) QueryRow(context.Context, string, ...any) pgx.Row { panic("not used") }

func quick(db dbq.DBTX) *Reader {
	r := NewReader(db)
	r.timeout = 50 * time.Millisecond
	return r
}

// A connection that stops answering must read as Down, not hang the page.
func TestAPingThatNeverAnswersIsDownWithNoHistory(t *testing.T) {
	t.Parallel()
	start := time.Now()
	got := quick(stalled{}).Summary(t.Context())
	if got.Live.DBOK || got.HistoryOK || len(got.Hours) != 0 || len(got.Days) != 0 {
		t.Errorf("got %+v", got)
	}
	if time.Since(start) > 5*time.Second {
		t.Errorf("took %v", time.Since(start))
	}
}

func TestHistoryReadsThatHangKeepTheLiveResultAndFlagTheHistory(t *testing.T) {
	t.Parallel()
	got := quick(stalled{pingOK: true}).Summary(t.Context())
	if !got.Live.DBOK || got.HistoryOK || len(got.Hours) != 0 || len(got.Days) != 0 {
		t.Errorf("got %+v", got)
	}
}

func seedSamples(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	for _, s := range []struct {
		at, instance                     string
		requests, errors, p95, p99, dbMs int
		hasP99, dbOK                     bool
	}{
		// Today, 11:55: two instances, summed. 12 of 150 is 8%, so the bucket is down.
		{"2026-01-10 11:55", "a", 100, 2, 80, 120, 5, true, true},
		{"2026-01-10 11:55", "b", 50, 10, 200, 0, 9, false, true},
		// Today, 00:00: the database did not answer.
		{"2026-01-10 00:00", "a", 10, 0, 30, 0, 1, false, false},
		// Today, 06:00: up.
		{"2026-01-10 06:00", "a", 30, 0, 40, 60, 2, true, true},
		// Yesterday, inside the 24 hours and a finished day.
		{"2026-01-09 13:00", "a", 20, 0, 25, 35, 2, true, true},
		// An older day: one bucket at 2.5% errors (up), one at 10% (not).
		{"2026-01-05 10:00", "a", 40, 1, 90, 150, 3, true, true},
		{"2026-01-05 10:05", "a", 10, 1, 70, 0, 3, false, true},
		// The first day of the window, and the one before it.
		{"2025-10-13 00:00", "a", 5, 0, 10, 0, 1, false, true},
		{"2025-10-12 23:55", "a", 5, 0, 10, 0, 1, false, true},
	} {
		var p99 any
		if s.hasP99 {
			p99 = s.p99
		}
		if _, err := pool.Exec(t.Context(),
			`INSERT INTO status_sample (bucket_start, instance_id, requests, errors, p50_ms, p95_ms, p99_ms, db_ok, db_ms) VALUES (($1 || ':00+00')::timestamptz, $2, $3, $4, 1, $5, $6, $7, $8)`,
			s.at, s.instance, s.requests, s.errors, s.p95, p99, s.dbOK, s.dbMs); err != nil {
			t.Fatal(err)
		}
	}
}

func clockAt(r *Reader, now *time.Time) { r.now = func() time.Time { return *now } }

func TestSummaryReadsTheLastDayAndNinetyDaysOfHistory(t *testing.T) {
	pool, _ := testdb.New(t)
	seedSamples(t, pool)
	now := time.Date(2026, 1, 10, 12, 3, 0, 0, time.UTC)
	r := NewReader(pool)
	clockAt(r, &now)

	got := r.Summary(t.Context())
	if !got.Live.DBOK || !got.HistoryOK {
		t.Fatalf("got %+v", got)
	}

	// Instances are summed per bucket; the slowest instance's p95 and p99 stand in.
	var starts []string
	for _, b := range got.Hours {
		starts = append(starts, b.Start.UTC().Format("01-02 15:04"))
	}
	wantStarts := []string{"01-09 13:00", "01-10 00:00", "01-10 06:00", "01-10 11:55"}
	if len(starts) != len(wantStarts) {
		t.Fatalf("hours = %v, want %v", starts, wantStarts)
	}
	for i := range starts {
		if starts[i] != wantStarts[i] {
			t.Fatalf("hours = %v, want %v", starts, wantStarts)
		}
	}
	last := got.Hours[3]
	if last.Requests != 150 || last.Errors != 12 || last.P95Ms != 200 || last.P99Ms == nil || *last.P99Ms != 120 || !last.DBOK || last.DBMs != 9 {
		t.Errorf("11:55 = %+v", last)
	}
	down := got.Hours[1]
	if down.DBOK || down.P99Ms != nil {
		t.Errorf("00:00 = %+v (p99 %v)", down, down.P99Ms)
	}

	// Days: the window's first day through yesterday from the query, then today
	// from the 24 hour rows. The bucket before the window is left out.
	type day struct {
		day              string
		requests, errors int32
		p95              int32
		p99              int32 // -1 for absent
		with, dbDown, up int32
	}
	want := []day{
		{"2025-10-13", 5, 0, 10, -1, 5, 0, 5},
		{"2026-01-05", 50, 2, 90, 150, 10, 0, 5},
		{"2026-01-09", 20, 0, 25, 35, 5, 0, 5},
		{"2026-01-10", 190, 12, 200, 120, 15, 5, 5},
	}
	if len(got.Days) != len(want) {
		t.Fatalf("days = %+v", got.Days)
	}
	for i, w := range want {
		d := got.Days[i]
		p99 := int32(-1)
		if d.WorstP99Ms != nil {
			p99 = *d.WorstP99Ms
		}
		if d.Day != w.day || d.Requests != w.requests || d.Errors != w.errors || d.WorstP95Ms != w.p95 || p99 != w.p99 ||
			d.MinutesWithData != w.with || d.MinutesDBDown != w.dbDown || d.MinutesUp != w.up {
			t.Errorf("day %d = %+v (p99 %d), want %+v", i, d, p99, w)
		}
	}
}

func TestSummaryWithNoSamplesIsEmptyButOK(t *testing.T) {
	pool, _ := testdb.New(t)
	got := NewReader(pool).Summary(t.Context())
	if !got.Live.DBOK || !got.HistoryOK || len(got.Hours) != 0 || len(got.Days) != 0 {
		t.Errorf("got %+v", got)
	}
}

// Finished days do not change, so they are read once and kept for hours, and the
// entry rolls over at midnight UTC.
func TestFinishedDaysAreCachedForSixHoursAndRollOverAtMidnight(t *testing.T) {
	pool, _ := testdb.New(t)
	now := time.Date(2026, 1, 10, 12, 3, 0, 0, time.UTC)
	r := NewReader(pool)
	clockAt(r, &now)
	if got := r.Summary(t.Context()); len(got.Days) != 0 {
		t.Fatalf("days = %+v", got.Days)
	}

	if _, err := pool.Exec(t.Context(),
		`INSERT INTO status_sample (bucket_start, instance_id, requests, errors, p95_ms, db_ok, db_ms) VALUES ('2026-01-08 10:00+00', 'a', 5, 0, 10, true, 1)`); err != nil {
		t.Fatal(err)
	}
	now = now.Add(5 * time.Hour)
	if got := r.Summary(t.Context()); len(got.Days) != 0 {
		t.Errorf("a day read inside the cache window: %+v", got.Days)
	}
	now = now.Add(2 * time.Hour) // 19:03, past six hours
	if got := r.Summary(t.Context()); len(got.Days) != 1 || got.Days[0].Day != "2026-01-08" {
		t.Errorf("days = %+v", got.Days)
	}

	if _, err := pool.Exec(t.Context(),
		`INSERT INTO status_sample (bucket_start, instance_id, requests, errors, p95_ms, db_ok, db_ms) VALUES ('2026-01-09 10:00+00', 'a', 5, 0, 10, true, 1)`); err != nil {
		t.Fatal(err)
	}
	now = time.Date(2026, 1, 11, 0, 1, 0, 0, time.UTC) // a new UTC day, inside six hours
	if got := r.Summary(t.Context()); len(got.Days) != 2 {
		t.Errorf("the cache did not roll over at midnight: %+v", got.Days)
	}
}

// failFirst fails the first history read and then answers from the real database.
type failFirst struct {
	dbq.DBTX
	failed atomic.Bool
}

func (f *failFirst) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	if f.failed.CompareAndSwap(false, true) {
		return nil, errors.New("connection reset")
	}
	return f.DBTX.Query(ctx, sql, args...)
}

// A thrown error is never cached, so a failed read is retried on the next call.
func TestAFailedHistoryReadIsNotCached(t *testing.T) {
	pool, _ := testdb.New(t)
	seedSamples(t, pool)
	now := time.Date(2026, 1, 10, 12, 3, 0, 0, time.UTC)
	r := NewReader(&failFirst{DBTX: pool})
	clockAt(r, &now)

	first := r.Summary(t.Context())
	if !first.Live.DBOK || first.HistoryOK || len(first.Hours) != 0 || len(first.Days) != 0 {
		t.Errorf("first = %+v", first)
	}
	now = now.Add(summaryTTL)
	if second := r.Summary(t.Context()); !second.HistoryOK || len(second.Days) == 0 {
		t.Errorf("second = %+v", second)
	}
}

// The method is public, so a flood of calls reads the database once per
// summaryTTL: whatever it answered, a failure included, is everyone's answer.
func TestASummaryIsReusedForAShortWhile(t *testing.T) {
	pool, _ := testdb.New(t)
	now := time.Date(2026, 1, 10, 12, 3, 0, 0, time.UTC)
	r := NewReader(pool)
	clockAt(r, &now)
	if got := r.Summary(t.Context()); len(got.Hours) != 0 {
		t.Fatalf("hours = %+v", got.Hours)
	}

	if _, err := pool.Exec(t.Context(),
		`INSERT INTO status_sample (bucket_start, instance_id, requests, errors, p95_ms, db_ok, db_ms) VALUES ('2026-01-10 11:55+00', 'a', 5, 0, 10, true, 1)`); err != nil {
		t.Fatal(err)
	}
	now = now.Add(summaryTTL - time.Second)
	if got := r.Summary(t.Context()); len(got.Hours) != 0 {
		t.Errorf("read again inside the window: %+v", got.Hours)
	}
	now = now.Add(time.Second)
	if got := r.Summary(t.Context()); len(got.Hours) != 1 {
		t.Errorf("not read after the window: %+v", got.Hours)
	}
}

func TestADownAnswerIsReusedToo(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 1, 10, 12, 3, 0, 0, time.UTC)
	r := quick(stalled{})
	clockAt(r, &now)
	r.Summary(t.Context())

	start := time.Now()
	if got := r.Summary(t.Context()); got.Live.DBOK {
		t.Errorf("got %+v", got)
	}
	if time.Since(start) >= r.timeout/2 {
		t.Errorf("a second call waited on the stalled database again: %v", time.Since(start))
	}
}
