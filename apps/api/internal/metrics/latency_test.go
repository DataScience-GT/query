// ports: packages/api/src/services/latency.test.ts (the buckets, the quantiles and the rules; the middleware cases are in cmd/server)
package metrics

import (
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// p95 and p99 are read off a histogram, so an alert threshold needs a bucket
// edge on it, and every recording an alert reads has to exist.

func rules(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("../../../../monitoring/rules/app.yml")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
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

// The error-rate alert counts every call that did not end in ok.
func TestTheErrorRateAlertReadsTheCodeLabel(t *testing.T) {
	if !strings.Contains(rules(t), `dsgt_rpc_duration_seconds_count{code!="ok"}`) {
		t.Error("PortalApiErrorRate does not count code!=\"ok\"")
	}
}
