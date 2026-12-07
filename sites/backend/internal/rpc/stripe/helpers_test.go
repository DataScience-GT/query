// ports: none, new in the Go backend. The cases ported from TypeScript name their source at the top of their own file.
package stripe_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	stripego "github.com/stripe/stripe-go/v87"

	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1/queryv1connect"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/rpctest"
	rpcstripe "github.com/DataScience-GT/query/sites/backend/internal/rpc/stripe"
	"github.com/DataScience-GT/query/sites/backend/internal/testdb"
)

const (
	siteOrigin = "https://datasciencegt.org"
	returnURL  = siteOrigin + "/portal"
)

// request is one call the fake Stripe received.
type request struct {
	Method, Path, Version string
	Form                  [][2]string
}

// fakeStripe is the Stripe API, over httptest: no test reaches the network. It
// answers a checkout session and a payment intent create, a search and a retrieve,
// and records every request for a test to read.
type fakeStripe struct {
	srv *httptest.Server

	mu       sync.Mutex
	requests []request
	// intents are the payment intents retrieve and search find, by id.
	intents map[string]map[string]any
	// searchStatus is what search answers with; 200 serves the intents.
	searchStatus int
	// createStatus is what a create answers with; 200 serves a session or an intent.
	createStatus int
	sessionURL   any
}

func newFakeStripe(t *testing.T) *fakeStripe {
	t.Helper()
	f := &fakeStripe{intents: map[string]map[string]any{}, searchStatus: 200, createStatus: 200, sessionURL: "https://checkout.example/c/1"}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeStripe) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	raw := string(body)
	if r.Method == http.MethodGet {
		raw = r.URL.RawQuery
	}
	values, _ := url.ParseQuery(raw)
	var form [][2]string
	for k, vs := range values {
		for _, v := range vs {
			form = append(form, [2]string{k, v})
		}
	}
	slices.SortFunc(form, func(a, b [2]string) int { return strings.Compare(a[0], b[0]) })

	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, request{Method: r.Method, Path: r.URL.Path, Version: r.Header.Get("Stripe-Version"), Form: form})

	w.Header().Set("Content-Type", "application/json")
	reply := func(status int, v any) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
	boom := func(status int) {
		reply(status, map[string]any{"error": map[string]any{"type": "api_error", "message": "boom"}})
	}
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/v1/checkout/sessions":
		if f.createStatus != 200 {
			boom(f.createStatus)
			return
		}
		reply(200, map[string]any{"id": "cs_test_1", "object": "checkout.session", "url": f.sessionURL})
	case r.Method == http.MethodPost && r.URL.Path == "/v1/payment_intents":
		if f.createStatus != 200 {
			boom(f.createStatus)
			return
		}
		reply(200, map[string]any{"id": "pi_new", "object": "payment_intent", "client_secret": "pi_new_secret_abc"})
	case r.URL.Path == "/v1/payment_intents/search":
		if f.searchStatus != 200 {
			boom(f.searchStatus)
			return
		}
		data := []map[string]any{}
		for _, id := range slices.Sorted(mapsKeys(f.intents)) {
			if f.intents[id]["status"] == "succeeded" {
				data = append(data, f.intents[id])
			}
		}
		reply(200, map[string]any{"object": "search_result", "data": data, "has_more": false})
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/payment_intents/"):
		pi, ok := f.intents[strings.TrimPrefix(r.URL.Path, "/v1/payment_intents/")]
		if !ok {
			reply(404, map[string]any{"error": map[string]any{"type": "invalid_request_error", "code": "resource_missing", "message": "No such payment_intent"}})
			return
		}
		reply(200, pi)
	default:
		reply(404, map[string]any{"error": map[string]any{"message": "unexpected " + r.Method + " " + r.URL.Path}})
	}
}

func mapsKeys[V any](m map[string]V) func(func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}

// setIntent is what Stripe holds under id from now on.
func (f *fakeStripe) setIntent(id string, status string, amount int, metadata map[string]string, more map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	pi := map[string]any{"id": id, "object": "payment_intent", "status": status, "amount": amount, "currency": "usd", "metadata": metadata}
	for k, v := range more {
		pi[k] = v
	}
	f.intents[id] = pi
}

// seen is the requests so far.
func (f *fakeStripe) seen() []request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.requests)
}

// client is a Stripe client that talks to the fake, with no retries.
func (f *fakeStripe) client() *stripego.Client {
	backend := stripego.GetBackendWithConfig(stripego.APIBackend, &stripego.BackendConfig{
		URL:               stripego.String(f.srv.URL),
		MaxNetworkRetries: stripego.Int64(0),
		LeveledLogger:     &stripego.LeveledLogger{Level: stripego.LevelNull},
	})
	return stripego.NewClient("sk_test_abc", stripego.WithBackends(&stripego.Backends{API: backend}))
}

// rig is the payment service behind the real mux, over a fresh database and a
// fake Stripe.
type rig struct {
	pool   *pgxpool.Pool
	dbURL  string
	stripe *fakeStripe
	cfg    rpcstripe.Config
	svc    *rpcstripe.Service
	srv    *rpctest.Server
}

// newRig serves the service with a Stripe key and the site's own origin. A test that
// wants another setting changes cfg through opts.
func newRig(t *testing.T, opts ...func(*rpcstripe.Config)) *rig {
	t.Helper()
	pool, dbURL := testdb.New(t)
	fake := newFakeStripe(t)
	cfg := rpcstripe.Config{
		Client: fake.client(), SecretKey: "sk_test_abc", PublishableKey: "pk_test_local",
		WebhookSecret: "whsec_test", SiteOrigin: siteOrigin,
	}
	for _, opt := range opts {
		opt(&cfg)
	}
	r := &rig{pool: pool, dbURL: dbURL, stripe: fake, cfg: cfg}
	r.serve(t, pool)
	return r
}

// serve starts the service on pool, which is the rig's database.
func (r *rig) serve(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	r.svc = rpcstripe.New(pool, r.cfg)
	r.srv = rpctest.Start(t, pool, func(o ...connect.HandlerOption) (string, http.Handler) {
		return queryv1connect.NewStripeServiceHandler(r.svc, o...)
	})
}

// mock is the setting for mock mode: no key, and a local run.
func mock(c *rpcstripe.Config) { c.Mock, c.Client, c.SecretKey = true, nil, "" }

// as is a client that calls as the user id, or anonymously when it is empty.
func (r *rig) as(id string) queryv1connect.StripeServiceClient {
	var opts []connect.ClientOption
	if id != "" {
		opts = append(opts, rpctest.As(id))
	}
	return queryv1connect.NewStripeServiceClient(http.DefaultClient, r.srv.URL, opts...)
}

func (r *rig) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := r.pool.Exec(t.Context(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

// user inserts an account.
func (r *rig) user(t *testing.T, id, email, name string) string {
	t.Helper()
	var n *string
	if name != "" {
		n = &name
	}
	r.exec(t, `INSERT INTO "user" (id, email, name) VALUES ($1, $2, $3)`, id, email, n)
	return id
}

// payment inserts a paid, unlinked payment and returns its id.
func (r *rig) payment(t *testing.T, tag, email string, amount int, metadata any) string {
	t.Helper()
	return r.paymentWith(t, tag, email, "paid", amount, metadata)
}

func (r *rig) paymentWith(t *testing.T, tag, email, status string, amount int, metadata any) string {
	t.Helper()
	var meta *string
	switch m := metadata.(type) {
	case nil:
	case string:
		meta = &m
	default:
		b, _ := json.Marshal(m)
		s := string(b)
		meta = &s
	}
	var id string
	err := r.pool.QueryRow(t.Context(), `INSERT INTO stripe_payment (stripe_session_id, customer_email, customer_name, amount_total, currency, payment_status, metadata)
		VALUES ($1, $2, 'Ada Lovelace', $3, 'usd', $4, $5) RETURNING id`, "session-"+tag, email, amount, status, meta).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// linkedTo is who a payment is linked to, or "" for nobody.
func (r *rig) linkedTo(t *testing.T, paymentID string) string {
	t.Helper()
	var linked *string
	if err := r.pool.QueryRow(t.Context(), `SELECT linked_user_id FROM stripe_payment WHERE id = $1`, paymentID).Scan(&linked); err != nil {
		t.Fatal(err)
	}
	if linked == nil {
		return ""
	}
	return *linked
}

// member is a user's member row, or ok false when there is none.
type member struct {
	IsActive       bool
	RenewalCount   int
	EndDate        *time.Time
	BootcampMember bool
	BootcampTerm   *string
	FirstName      string
	LastName       string
	UpdatedAt      time.Time
}

func (r *rig) member(t *testing.T, userID string) (m member, ok bool) {
	t.Helper()
	err := r.pool.QueryRow(t.Context(), `SELECT is_active, renewal_count, membership_end_date, bootcamp_member, bootcamp_term, first_name, last_name, updated_at
		FROM member WHERE user_id = $1`, userID).Scan(&m.IsActive, &m.RenewalCount, &m.EndDate, &m.BootcampMember, &m.BootcampTerm, &m.FirstName, &m.LastName, &m.UpdatedAt)
	if err != nil {
		return member{}, false
	}
	return m, true
}

func (r *rig) count(t *testing.T, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := r.pool.QueryRow(t.Context(), sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// payments is how many stripe_payment rows there are.
func (r *rig) payments(t *testing.T) int {
	return r.count(t, `SELECT count(*)::int FROM stripe_payment`)
}

// admin makes the user id an admin, with the account behind it.
func (r *rig) admin(t *testing.T, id string) string {
	t.Helper()
	r.user(t, id, id+"@gatech.edu", "Admin "+id)
	rpctest.Admin(t, r.pool, id, "admin")
	return id
}

// refused fails the test unless err is the Connect error with this code and message.
func refused(t *testing.T, what string, err error, code connect.Code, message string) {
	t.Helper()
	rpctest.Refused(t, what, err, code, message)
}

func checkout(returnTo string, bootcamp bool, plan string) *connect.Request[queryv1.StripeServiceCreateCheckoutSessionRequest] {
	return connect.NewRequest(&queryv1.StripeServiceCreateCheckoutSessionRequest{ReturnUrl: returnTo, Bootcamp: bootcamp, Plan: plan})
}

func intentReq(bootcamp bool, plan string) *connect.Request[queryv1.StripeServiceCreatePaymentIntentRequest] {
	return connect.NewRequest(&queryv1.StripeServiceCreatePaymentIntentRequest{Bootcamp: bootcamp, Plan: plan})
}

func confirmReq(id string) *connect.Request[queryv1.StripeServiceConfirmMembershipAfterPaymentRequest] {
	return connect.NewRequest(&queryv1.StripeServiceConfirmMembershipAfterPaymentRequest{PaymentIntentId: id})
}

// counter is a prometheus counter's value.
func counter(c prometheus.Counter) float64 {
	var m dto.Metric
	if err := c.Write(&m); err != nil {
		panic(fmt.Sprint(err))
	}
	return m.GetCounter().GetValue()
}
