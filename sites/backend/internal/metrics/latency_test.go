// ports: packages/api/src/services/latency.test.ts (the buckets, the quantiles and the rules; the middleware cases are in cmd/server)
package metrics

import (
	"math"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// p95 and p99 are read off a histogram, so they are only as good as its bucket
// edges: a quantile is interpolated inside whichever bucket it lands in, and a
// threshold with no edge near it is a straight line drawn across the range the
// alert fires on. These tests hold the edges, the interpolation and the rules
// that read them together.

func rules(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("../../../../monitoring/rules/payments.yml")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

type bucketCount struct {
	le    float64
	count int
}

// histogramQuantile is Prometheus' histogram_quantile, over cumulative bucket counts.
func histogramQuantile(q float64, counts []bucketCount, total int) float64 {
	rank := q * float64(total)
	for i, bucket := range counts {
		if float64(bucket.count) < rank {
			continue
		}
		var lower float64
		var lowerCount int
		if i > 0 {
			lower, lowerCount = counts[i-1].le, counts[i-1].count
		}
		if math.IsInf(bucket.le, 1) {
			return lower
		}
		span := bucket.count - lowerCount
		if span == 0 {
			return bucket.le
		}
		return lower + (bucket.le-lower)*((rank-float64(lowerCount))/float64(span))
	}
	return counts[len(counts)-1].le
}

// observe is the cumulative counts for a set of observed durations, in this metric's buckets.
func observe(durations ...float64) []bucketCount {
	var counts []bucketCount
	for _, le := range append(slices.Clone(rpcBuckets), math.Inf(1)) {
		n := 0
		for _, d := range durations {
			if d <= le {
				n++
			}
		}
		counts = append(counts, bucketCount{le, n})
	}
	return counts
}

func repeat(v float64, n int) []float64 {
	out := make([]float64, n)
	for i := range out {
		out[i] = v
	}
	return out
}

// latencyThresholds is every `> N` threshold in seconds, from the alerts that
// read this histogram. Split per alert so a counter alert next door cannot be
// mistaken for one.
func latencyThresholds(rules string) []float64 {
	var out []float64
	gt := regexp.MustCompile(`>\s*([\d.]+)`)
	for _, block := range regexp.MustCompile(`(?m)^\s*- alert:`).Split(rules, -1)[1:] {
		if !strings.Contains(block, "dsgt_rpc_duration_seconds") {
			continue
		}
		for _, m := range gt.FindAllStringSubmatch(block, -1) {
			v, _ := strconv.ParseFloat(m[1], 64)
			// The error-rate alert compares a ratio, not seconds.
			if v >= 1 {
				out = append(out, v)
			}
		}
	}
	return out
}

func TestBucketsClimbAndNeverRepeatAnEdge(t *testing.T) {
	if len(rpcBuckets) == 0 {
		t.Fatal("no buckets")
	}
	for i := 1; i < len(rpcBuckets); i++ {
		if rpcBuckets[i] <= rpcBuckets[i-1] {
			t.Errorf("bucket %v does not climb past %v", rpcBuckets[i], rpcBuckets[i-1])
		}
	}
}

// Without an edge at the threshold, the alert fires on an interpolation across
// the bucket the threshold sits inside.
func TestEveryAlertedLatencyThresholdHasAnEdge(t *testing.T) {
	thresholds := latencyThresholds(rules(t))
	if len(thresholds) == 0 {
		t.Fatal("no latency threshold found in the rules")
	}
	for _, threshold := range thresholds {
		if !slices.Contains(rpcBuckets, threshold) {
			t.Errorf("no bucket edge at %vs", threshold)
		}
	}
}

func TestTailBucketsDoNotMoreThanDouble(t *testing.T) {
	// Below 0.5 the resolution does not matter: nothing alerts there.
	var tail []float64
	for _, edge := range rpcBuckets {
		if edge >= 0.5 {
			tail = append(tail, edge)
		}
	}
	for i := 1; i < len(tail); i++ {
		if tail[i]/tail[i-1] > 2 {
			t.Errorf("%v after %v more than doubles", tail[i], tail[i-1])
		}
	}
}

func TestAHealthyServiceStaysUnderBothAlertThresholds(t *testing.T) {
	counts := observe(repeat(0.04, 1000)...)
	if got := histogramQuantile(0.95, counts, 1000); got >= 0.1 {
		t.Errorf("p95 = %v", got)
	}
	if got := histogramQuantile(0.99, counts, 1000); got >= 0.1 {
		t.Errorf("p99 = %v", got)
	}
}

// 970 fast calls, 30 slow ones: the tail moves, the median does not.
func TestP99SitsAboveP95WhichIsWhyBothAreRecorded(t *testing.T) {
	counts := observe(append(repeat(0.04, 970), repeat(4, 30)...)...)
	p95, p99 := histogramQuantile(0.95, counts, 1000), histogramQuantile(0.99, counts, 1000)
	if p95 >= p99 {
		t.Errorf("p95 %v is not below p99 %v", p95, p99)
	}
	// The p95 alert stays quiet at 2s; the p99 alert is what catches this.
	if p95 >= 2 || p99 <= 2.5 {
		t.Errorf("p95 = %v, p99 = %v", p95, p99)
	}
}

func TestASlowServiceTripsBothAlerts(t *testing.T) {
	counts := observe(repeat(6, 1000)...)
	if got := histogramQuantile(0.95, counts, 1000); got <= 2 {
		t.Errorf("p95 = %v", got)
	}
	if got := histogramQuantile(0.99, counts, 1000); got <= 5 {
		t.Errorf("p99 = %v", got)
	}
}

// Interpolation is allowed to be wrong, but only within one bucket.
func TestAQuantileStaysInsideTheBucketItLandsIn(t *testing.T) {
	for _, trueValue := range []float64{0.03, 0.3, 0.9, 1.7, 3, 7} {
		reported := histogramQuantile(0.99, observe(repeat(trueValue, 100)...), 100)
		var lower, upper float64
		for _, edge := range rpcBuckets {
			if edge < trueValue {
				lower = edge
			}
			if edge >= trueValue && upper == 0 {
				upper = edge
			}
		}
		if reported < lower || reported > upper {
			t.Errorf("value %v reported as %v, outside (%v, %v]", trueValue, reported, lower, upper)
		}
	}
}

// Everything past 10s falls in +Inf, which has no upper bound to interpolate
// towards, so 10 is the largest number this can ever say.
func TestAQuantileCannotExceedTheLastFiniteEdge(t *testing.T) {
	if got := histogramQuantile(0.99, observe(repeat(120, 100)...), 100); got != 10 {
		t.Errorf("got %v, want 10", got)
	}
}

func TestQuantilesComeFromTheBucketSeriesGroupedByLe(t *testing.T) {
	chunks := strings.Split(rules(t), "histogram_quantile(")[1:]
	if len(chunks) == 0 {
		t.Fatal("no histogram_quantile in the rules")
	}
	for _, chunk := range chunks {
		expr := chunk[:min(200, len(chunk))]
		// histogram_quantile over anything but `_bucket` grouped by `le` returns
		// nothing at all: a silent no-data alert that never fires.
		if !strings.Contains(expr, "_bucket") || !regexp.MustCompile(`sum by \(le[,)]`).MatchString(expr) {
			t.Errorf("quantile is not over _bucket grouped by le: %s", expr)
		}
	}
}

func TestP99IsRecordedForTheWholeAPIAndPerProcedure(t *testing.T) {
	r := rules(t)
	for _, name := range []string{"record: job:dsgt_rpc_duration_seconds:p99", "record: procedure:dsgt_rpc_duration_seconds:p99"} {
		if !strings.Contains(r, name) {
			t.Errorf("rules lack %q", name)
		}
	}
	perProcedure := r[strings.Index(r, "record: procedure:dsgt_rpc_duration_seconds:p99"):]
	if !regexp.MustCompile(`sum by \(le, procedure\)`).MatchString(perProcedure) {
		t.Error("the per-procedure recording does not sum by (le, procedure)")
	}
}

func TestAlertsReadOnlyRecordedNamesThatExist(t *testing.T) {
	r := rules(t)
	var recorded []string
	for _, m := range regexp.MustCompile(`record:\s*(\S+)`).FindAllStringSubmatch(r, -1) {
		recorded = append(recorded, m[1])
	}
	for _, m := range regexp.MustCompile(`expr:\s*((?:job|procedure):\S+)`).FindAllStringSubmatch(r, -1) {
		if !slices.Contains(recorded, m[1]) {
			t.Errorf("%s is read and never recorded", m[1])
		}
	}
}

// The error-rate alert counts every call that did not end in ok, as it counted
// ok="false" before.
func TestTheErrorRateAlertReadsTheCodeLabel(t *testing.T) {
	if !strings.Contains(rules(t), `dsgt_rpc_duration_seconds_count{code!="ok"}`) {
		t.Error("PortalApiErrorRate does not count code!=\"ok\"")
	}
}
