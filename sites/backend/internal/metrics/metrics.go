// Package metrics holds the Prometheus metrics, in the text format Prometheus
// reads. Counters and histograms are in-process, and Cloud Run autoscales, so
// each scrape reads one arbitrary instance and a scale-down throws its numbers
// away: directionally useful, never exact. The gauges derived from the database
// are recomputed on scrape from shared state and are the ones worth alerting on:
// see Refresher.
package metrics

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

// Registry is where every dsgt_* metric lives, beside the process and Go
// runtime collectors, the only ones that say anything about the runtime itself.
var Registry = newRegistry()

func newRegistry() *prometheus.Registry {
	reg := prometheus.NewRegistry()
	prefixed := prometheus.WrapRegistererWithPrefix("dsgt_", reg)
	prefixed.MustRegister(collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))
	return reg
}

var (
	// PaymentIntents counts intents minted, by what was being bought.
	PaymentIntents = promauto.With(Registry).NewCounterVec(prometheus.CounterOpts{
		Name: "dsgt_payment_intents_total",
		Help: "Payment intents this app minted, by what was being bought.",
	}, []string{"plan", "bootcamp", "addon_only"})

	// MembershipGrants counts memberships granted, by the path that granted them.
	MembershipGrants = promauto.With(Registry).NewCounterVec(prometheus.CounterOpts{
		Name: "dsgt_membership_grants_total",
		Help: "Memberships granted, by the path that granted them.",
	}, []string{"source", "plan"})

	// MembershipGrantFailures is the one that matters. Every grant path records
	// the payment first and grants afterwards, so a failure here means money
	// taken and nothing given: recoverable, but only if somebody knows to look.
	MembershipGrantFailures = promauto.With(Registry).NewCounterVec(prometheus.CounterOpts{
		Name: "dsgt_membership_grant_failures_total",
		Help: "Grants that failed after the payment was already recorded.",
	}, []string{"source"})

	// PaymentsRecovered counts charges that reconcile found unrecorded.
	PaymentsRecovered = promauto.With(Registry).NewCounter(prometheus.CounterOpts{
		Name: "dsgt_payments_recovered_total",
		Help: "Charges reconcile found that this app had never recorded.",
	})

	// StatusSampleWriteFailures counts status buckets that were not stored.
	StatusSampleWriteFailures = promauto.With(Registry).NewCounter(prometheus.CounterOpts{
		Name: "dsgt_status_sample_write_failures_total",
		Help: "Status page samples that could not be written to Postgres.",
	})

	// RPCDuration times every call by procedure ("/query.v1.UserService/Me") and
	// outcome: the Connect code, or "ok". The procedures are a fixed set, so
	// there are no unbounded label values.
	//
	// The buckets are tuned for a Neon round trip from a serverless instance, not
	// for a CDN. 0.75, 1.5 and 2 exist for the tail specifically: a quantile is
	// interpolated inside whichever bucket it lands in, and p99 sits above p95,
	// so with 1 and 2.5 adjacent the number the alert fires on was a straight
	// line drawn across the range where it actually lives. 2 and 5 are there
	// because they are the thresholds PortalApiSlow and PortalApiTailSlow fire
	// on, and a threshold with no edge under it is alerting on an interpolation.
	RPCDuration = promauto.With(Registry).NewHistogramVec(prometheus.HistogramOpts{
		Name:    "dsgt_rpc_duration_seconds",
		Help:    "Portal API call duration, by procedure and outcome.",
		Buckets: rpcBuckets,
	}, []string{"procedure", "code"})
)

var rpcBuckets = []float64{0.01, 0.05, 0.1, 0.25, 0.5, 0.75, 1, 1.5, 2, 2.5, 5, 10}
