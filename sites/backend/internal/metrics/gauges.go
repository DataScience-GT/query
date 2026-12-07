package metrics

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"

	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	"github.com/DataScience-GT/query/sites/backend/internal/jstime"
)

// The database-derived gauges. Nothing collects them on its own: Refresher
// decides when a query may run, and its cache is what keeps a scrape loop off the
// database. Nothing here writes to Postgres, which is a 0.5 GB Neon instance.
var (
	membersActive = gauge("dsgt_members_active", "Members whose paid term has not run out.")
	membersLapsed = gauge("dsgt_members_lapsed", "Member rows whose term has run out.")
	// bootcampEnrolled is labelled by term, so it is a vec of one.
	bootcampEnrolled = gaugeVec("dsgt_bootcamp_enrolled", "Members enrolled in the bootcamp for a given term.", "term")
	// paymentsByPlan answers "was the $15 plan worth adding". It is read from what
	// was charged, not the member row: the plan is not a column, it rides on the
	// payment.
	paymentsByPlan = gaugeVec("dsgt_payments_by_plan", "Paid payments, by the plan their metadata says was bought.", "plan")
	// paymentsUnlinked is paid and attached to nobody. It is not zero and is not
	// meant to be: most are people who paid through Stripe and have not signed
	// in since. A climb faster than sign-ins clear it is a bug in the link paths.
	paymentsUnlinked = gauge("dsgt_payments_unlinked", "Payments marked paid that no account has claimed.")
	resumesStored    = gauge("dsgt_resumes_stored", "Resumes on file.")
	// resumeBytesStored is read from the metadata rows, not from the bucket: this
	// is what the club is paying Cloud Storage to hold, and it only ever grows.
	resumeBytesStored = gauge("dsgt_resume_bytes_stored", "Bytes of resumes held in Cloud Storage.")

	refreshFailures = promauto.With(Registry).NewCounter(prometheus.CounterOpts{
		Name: "dsgt_metrics_refresh_failures_total",
		Help: "Times the gauge collectors could not read the database.",
	})

	participantGauge     = gaugeVec("dsgt_hackathon_participants", "Registrations for a live hackathon edition, by status.", "edition", "phase", "status")
	projectGauge         = editionGauge("dsgt_hackathon_projects", "Submitted projects for a live edition, excluding admin withdrawals and drafts.")
	checkinsTodayGauge   = editionGauge("dsgt_hackathon_checkins_today", "Hackathon badge scans since midnight Eastern, for a live edition.")
	judgingProjectsGauge = editionGauge("dsgt_hackathon_judging_projects", "Projects on the judging floor for a live edition, excluding withdrawals.")
	votesGauge           = editionGauge("dsgt_hackathon_votes", "Judge scores recorded for a live edition.")
	judgingActiveGauge   = editionGauge("dsgt_hackathon_judging_active", "1 when judging is switched on for a live edition, otherwise 0.")
	editionGauges        = []*prometheus.GaugeVec{participantGauge, projectGauge, checkinsTodayGauge, judgingProjectsGauge, votesGauge, judgingActiveGauge}
)

func gauge(name, help string) prometheus.Gauge {
	return promauto.With(Registry).NewGauge(prometheus.GaugeOpts{Name: name, Help: help})
}

func gaugeVec(name, help string, labels ...string) *prometheus.GaugeVec {
	return promauto.With(Registry).NewGaugeVec(prometheus.GaugeOpts{Name: name, Help: help}, labels)
}

func editionGauge(name, help string) *prometheus.GaugeVec {
	return gaugeVec(name, help, "edition", "phase")
}

// participantStatuses are the registration statuses the participant gauge
// carries, each of them for every live edition.
var participantStatuses = []string{"pending", "approved", "rejected", "waitlisted", "checked_in"}

// LiveHackathon is one edition that is open, closed (registration shut, event
// not finished) or in progress, with the counts the gauges and the admin
// analytics page show.
type LiveHackathon struct {
	Edition       string
	Phase         string
	JudgingActive bool
	Projects      int64
	// CheckinsToday is hackathon badge scans since midnight Eastern, not club
	// door check-ins.
	CheckinsToday   int64
	JudgingProjects int64
	Votes           int64
	// Participants holds every status in participantStatuses.
	Participants map[string]int64
}

// LiveHackathons reads the live editions and their counts as of now. A completed
// edition is not in it, so last year does not sit on a dashboard as current.
func LiveHackathons(ctx context.Context, q *dbq.Queries, now time.Time) ([]LiveHackathon, error) {
	editions, err := q.LiveHackathons(ctx)
	if err != nil || len(editions) == 0 {
		return nil, err
	}
	ids := make([]string, len(editions))
	for i, e := range editions {
		ids[i] = e.ID
	}

	statuses := map[string]map[string]int64{}
	rows, err := q.ParticipantsByStatus(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		counts := statuses[r.HackathonID]
		if counts == nil {
			counts = blankParticipants()
			statuses[r.HackathonID] = counts
		}
		if _, known := counts[r.RegistrationStatus]; known {
			counts[r.RegistrationStatus] = r.Total
		}
	}

	projects, err := q.SubmittedProjects(ctx, ids)
	if err != nil {
		return nil, err
	}
	scans, err := q.BadgeScansSince(ctx, dbq.BadgeScansSinceParams{HackathonIds: ids, Since: jstime.StartOfEasternDay(now)})
	if err != nil {
		return nil, err
	}
	judging, err := q.JudgingProjects(ctx, ids)
	if err != nil {
		return nil, err
	}
	votes, err := q.JudgeVotes(ctx, ids)
	if err != nil {
		return nil, err
	}
	projectTotals, scanTotals, judgingTotals, voteTotals := countBy(projects), countBy(scans), countBy(judging), countBy(votes)

	out := make([]LiveHackathon, len(editions))
	for i, e := range editions {
		counts := statuses[e.ID]
		if counts == nil {
			counts = blankParticipants()
		}
		out[i] = LiveHackathon{
			Edition:         e.Name,
			Phase:           e.Status,
			JudgingActive:   e.JudgingActive,
			Projects:        projectTotals[e.ID],
			CheckinsToday:   scanTotals[e.ID],
			JudgingProjects: judgingTotals[e.ID],
			Votes:           voteTotals[e.ID],
			Participants:    counts,
		}
	}
	return out, nil
}

func blankParticipants() map[string]int64 {
	counts := make(map[string]int64, len(participantStatuses))
	for _, s := range participantStatuses {
		counts[s] = 0
	}
	return counts
}

// countBy is the total of each edition in rows, which every count query returns
// in the same shape.
func countBy[R ~struct {
	HackathonID string
	Total       int64
}](rows []R) map[string]int64 {
	totals := make(map[string]int64, len(rows))
	for _, r := range rows {
		c := struct {
			HackathonID string
			Total       int64
		}(r)
		totals[c.HackathonID] = c.Total
	}
	return totals
}

const (
	// gaugeTTL is long enough that a 30 s scrape loop cannot turn into a query loop.
	gaugeTTL = time.Minute
	// refreshTimeout bounds a refresh, as the pool has no acquire deadline.
	refreshTimeout = 15 * time.Second
)

// Refresher recomputes the database-derived gauges, at most once a minute. Every
// query is a count behind an index-friendly predicate, and a failure leaves the
// previous values in place: metrics must never take a request path down.
type Refresher struct {
	q   *dbq.Queries
	now func() time.Time

	mu   sync.Mutex // held for a whole refresh, so one runs at a time
	last time.Time  // when the last refresh ended, whether or not it worked
}

// NewRefresher reads through db.
func NewRefresher(db dbq.DBTX) *Refresher { return &Refresher{q: dbq.New(db), now: time.Now} }

// Refresh runs a refresh unless one ended less than a minute ago. A caller that
// arrives mid-refresh waits for it, so a second scraper does not start its own
// round of counts against a student-club database. The refresh does not stop when
// the caller gives up: its answer is everyone's for the next minute.
func (r *Refresher) Refresh(ctx context.Context) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.last.IsZero() && r.now().Sub(r.last) < gaugeTTL {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), refreshTimeout)
	defer cancel()
	if err := r.run(ctx, r.now()); err != nil {
		// Stale gauges beat a 500 on the scrape endpoint. The counter says it
		// failed; the log says why.
		slog.Warn("metrics: gauge refresh failed", "err", err)
		refreshFailures.Inc()
	}
	r.last = r.now()
}

// run reads every count, then sets every gauge, so a failure sets none of them.
func (r *Refresher) run(ctx context.Context, now time.Time) error {
	term := currentTerm(now)
	active, err := r.q.MembersActive(ctx, &now)
	if err != nil {
		return err
	}
	lapsed, err := r.q.MembersLapsed(ctx, &now)
	if err != nil {
		return err
	}
	bootcamp, err := r.q.BootcampEnrolled(ctx, &term)
	if err != nil {
		return err
	}
	unlinked, err := r.q.PaymentsUnlinked(ctx)
	if err != nil {
		return err
	}
	metadata, err := r.q.PaidPaymentMetadata(ctx)
	if err != nil {
		return err
	}
	// The plan lives in the payment metadata string. Rows that are not JSON are
	// skipped, and a missing plan is the only product that existed then, a year.
	// One unparseable object still fails the refresh.
	plans := map[string]int{}
	for _, m := range metadata {
		plan, err := planFromMetadata(m)
		if err != nil {
			return err
		}
		if plan != "" {
			plans[plan]++
		}
	}
	resumes, err := r.q.ResumeTotals(ctx)
	if err != nil {
		return err
	}
	live, err := LiveHackathons(ctx, r.q, now)
	if err != nil {
		return err
	}

	membersActive.Set(float64(active))
	membersLapsed.Set(float64(lapsed))
	bootcampEnrolled.WithLabelValues(term).Set(float64(bootcamp))
	paymentsUnlinked.Set(float64(unlinked))
	paymentsByPlan.Reset()
	for plan, total := range plans {
		paymentsByPlan.WithLabelValues(plan).Set(float64(total))
	}
	resumesStored.Set(float64(resumes.Files))
	resumeBytesStored.Set(float64(resumes.Bytes))

	// Reset before set: an edition that left the live set has to disappear, or
	// the dashboard keeps yesterday's registration count.
	for _, g := range editionGauges {
		g.Reset()
	}
	for _, e := range live {
		projectGauge.WithLabelValues(e.Edition, e.Phase).Set(float64(e.Projects))
		checkinsTodayGauge.WithLabelValues(e.Edition, e.Phase).Set(float64(e.CheckinsToday))
		judgingProjectsGauge.WithLabelValues(e.Edition, e.Phase).Set(float64(e.JudgingProjects))
		votesGauge.WithLabelValues(e.Edition, e.Phase).Set(float64(e.Votes))
		judgingActiveGauge.WithLabelValues(e.Edition, e.Phase).Set(boolFloat(e.JudgingActive))
		for _, status := range participantStatuses {
			participantGauge.WithLabelValues(e.Edition, e.Phase, status).Set(float64(e.Participants[status]))
		}
	}
	return nil
}

func boolFloat(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

// planFromMetadata is the plan a payment's metadata names. No metadata is a
// year, and so is metadata with no plan. Metadata that is not a JSON object is
// "", which the caller leaves out.
func planFromMetadata(metadata *string) (string, error) {
	if metadata == nil {
		return "annual", nil
	}
	if !strings.HasPrefix(*metadata, "{") {
		return "", nil
	}
	var parsed struct{ Plan any }
	if err := json.Unmarshal([]byte(*metadata), &parsed); err != nil {
		return "", fmt.Errorf("payment metadata: %w", err)
	}
	if plan, ok := parsed.Plan.(string); ok && plan != "" {
		return plan, nil
	}
	return "annual", nil
}

// currentTerm is the label of the term it is now in Eastern time, like the
// portal's own: the label flips four hours early at the May and December
// boundaries if it is read in UTC. If the two disagree the gauge is mislabelled,
// nothing more.
func currentTerm(now time.Time) string {
	local := now.In(jstime.Eastern)
	if local.Month() <= time.May {
		return strconv.Itoa(local.Year()) + "-spring"
	}
	return strconv.Itoa(local.Year()) + "-fall"
}
