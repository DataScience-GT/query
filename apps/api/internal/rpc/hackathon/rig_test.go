// ports: none, the rig the other test files in this package share
package hackathon_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	validate "buf.build/gen/go/bufbuild/protovalidate/protocolbuffers/go/buf/validate"
	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/DataScience-GT/query/apps/api/internal/auth"
	"github.com/DataScience-GT/query/apps/api/internal/cache"
	domain "github.com/DataScience-GT/query/apps/api/internal/discord"
	"github.com/DataScience-GT/query/apps/api/internal/discord/discordtest"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/gen/query/v1/queryv1connect"
	"github.com/DataScience-GT/query/apps/api/internal/mail/mailtest"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
	rpcdiscord "github.com/DataScience-GT/query/apps/api/internal/rpc/discord"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/hackathon"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/rpctest"
	"github.com/DataScience-GT/query/apps/api/internal/testdb"
)

const (
	day     = 24 * time.Hour
	unknown = "00000000-0000-4000-8000-000000000000"
)

// rig is the hackathon service behind the real mux, over a fresh database. It
// serves the Discord service too, which is how a test links an account, and it
// has a cache, which rpctest.Start has not.
type rig struct {
	t      *testing.T
	pool   *pgxpool.Pool
	url    string
	cache  *cache.Cache
	outbox *mailtest.Outbox
	world  *discordtest.World
	svc    *hackathon.Service
	d      *domain.Discord
	// trips is set by a call made with counting on.
	trips func() int
}

func newRig(t *testing.T) *rig { return newRigEnv(t, nil) }

// newRigEnv is a rig whose service reads env as its environment.
func newRigEnv(t *testing.T, env map[string]string) *rig {
	t.Helper()
	pool, _ := testdb.New(t)
	// Queries that start together share a round trip only when each has a
	// connection to start on, so the pool is warm before a test counts them.
	var held []*pgxpool.Conn
	for range 4 {
		c, err := pool.Acquire(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, c)
	}
	for _, c := range held {
		c.Release()
	}
	r := &rig{t: t, pool: pool, cache: cache.New(cache.Options{}), outbox: &mailtest.Outbox{}, world: discordtest.New(t)}
	t.Cleanup(r.cache.Close)
	d := domain.New(pool, domain.Options{
		Config: &domain.Config{ClientID: "client-1", ClientSecret: "secret-1", InviteURL: "https://discord.gg/test"},
		Secret: "tttttttttttttttttttttttttttttttttttttttt", API: r.world.URL(), Origin: "https://datasciencegt.org",
	})
	r.d = d
	r.svc = hackathon.New(pool, d, r.outbox, func(k string) string { return env[k] })
	m := rpc.NewMux(rpc.Config{
		Store: auth.NewStore(pool), Cache: r.cache,
		Authenticate: func(_ context.Context, h http.Header) (*auth.User, error) {
			id := h.Get("x-test-caller")
			if id == "" {
				return nil, nil
			}
			return &auth.User{ID: id, Email: id + "@gatech.edu"}, nil
		},
	})
	// What a handler sees is counted when a test asks for it: the interceptor is
	// innermost, so the roles the mux reads come before it and are not part of the count.
	count := connect.WithInterceptors(connect.UnaryInterceptorFunc(func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			if req.Header().Get("x-count") != "" {
				// The delay keeps List's two concurrent reads overlapping on a busy
				// runner, where the goroutine can otherwise start after the first ends.
				ctx, r.trips = testdb.CountQueriesWithDelay(ctx, 50*time.Millisecond)
			}
			return next(ctx, req)
		}
	}))
	for _, newHandler := range []func(...connect.HandlerOption) (string, http.Handler){
		func(opts ...connect.HandlerOption) (string, http.Handler) {
			return queryv1connect.NewHackathonServiceHandler(r.svc, append(opts, count)...)
		},
		func(opts ...connect.HandlerOption) (string, http.Handler) {
			return queryv1connect.NewDiscordServiceHandler(rpcdiscord.New(pool, d), opts...)
		},
	} {
		if err := m.Register(newHandler); err != nil {
			t.Fatal(err)
		}
	}
	srv := httptest.NewServer(m)
	t.Cleanup(srv.Close)
	r.url = srv.URL + rpc.Prefix
	return r
}

// as is a client that calls as the user id, or anonymously when it is empty.
func (r *rig) as(id string, opts ...connect.ClientOption) queryv1connect.HackathonServiceClient {
	if id != "" {
		opts = append(opts, rpctest.As(id))
	}
	return queryv1connect.NewHackathonServiceClient(http.DefaultClient, r.url, opts...)
}

// counted is as for a call whose round trips are read afterwards from r.trips.
func (r *rig) counted(id string) queryv1connect.HackathonServiceClient {
	return r.as(id, connect.WithInterceptors(connect.UnaryInterceptorFunc(func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			req.Header().Set("x-count", "1")
			return next(ctx, req)
		}
	})))
}

func call[Req, Res any](t *testing.T, f func(context.Context, *connect.Request[Req]) (*connect.Response[Res], error), req *Req) *Res {
	t.Helper()
	res, err := f(t.Context(), connect.NewRequest(req))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg
}

// refused calls f and fails the test unless it is refused with code and message.
func refused[Req, Res any](t *testing.T, what string, f func(context.Context, *connect.Request[Req]) (*connect.Response[Res], error), req *Req, code connect.Code, message string) {
	t.Helper()
	_, err := f(t.Context(), connect.NewRequest(req))
	rpctest.Refused(t, what, err, code, message)
}

func (r *rig) exec(sql string, args ...any) {
	r.t.Helper()
	if _, err := r.pool.Exec(r.t.Context(), sql, args...); err != nil {
		r.t.Fatalf("%s: %v", sql, err)
	}
}

func (r *rig) id(sql string, args ...any) string {
	r.t.Helper()
	var id string
	if err := r.pool.QueryRow(r.t.Context(), sql, args...).Scan(&id); err != nil {
		r.t.Fatalf("%s: %v", sql, err)
	}
	return id
}

func (r *rig) count(sql string, args ...any) int {
	r.t.Helper()
	var n int
	if err := r.pool.QueryRow(r.t.Context(), sql, args...).Scan(&n); err != nil {
		r.t.Fatalf("%s: %v", sql, err)
	}
	return n
}

func (r *rig) user(tag string) string { return rpctest.User(r.t, r.pool, "hc-"+tag) }

func (r *rig) staff(tag, role string) string {
	id := r.user(tag)
	rpctest.Admin(r.t, r.pool, id, role)
	return id
}

// edition inserts an edition that starts in `from` and runs two days.
func (r *rig) edition(tag, status string, from time.Duration) string {
	r.t.Helper()
	start := time.Now().Add(from).Truncate(time.Millisecond)
	return r.id(`INSERT INTO hackathon (name, start_date, end_date, status) VALUES ($1, $2, $3, $4) RETURNING id`,
		"HC "+tag, start, start.Add(2*day), status)
}

func (r *rig) participant(h, u, status string) string {
	r.t.Helper()
	return r.id(`INSERT INTO hackathon_participant (hackathon_id, user_id, registration_status) VALUES ($1, $2, $3) RETURNING id`, h, u, status)
}

func (r *rig) ban(email string) {
	r.exec(`INSERT INTO hackathon_ban (email, reason) VALUES ($1, 'test')`, email)
}

// application is a valid application for h, the answers the 2027 form takes.
func application(h string) *queryv1.HackathonServiceRegisterRequest {
	return &queryv1.HackathonServiceRegisterRequest{
		HackathonId: h, FirstName: "Ada", LastName: "Lovelace", Phone: "555-0100", Age: 20,
		School: "Georgia Tech", Major: "Computer Science", GraduationYear: nextYear(),
		LevelOfStudy: "Junior", Country: "United States", WhyAttend: "I want to build with data.",
		IsGtStudent: new(true), IsDsgtMember: new(false), AttendedHacklyticsBefore: new(false),
		UsCitizen: "Yes", TravelReimbursement: new(false), TravelFromCity: "Atlanta",
		TravelFromState: new("GA"), TravelFromCountry: "United States",
		TravelDistance: "I'm already in Atlanta", TravelMethod: "Walk or transit",
		TechJourney: "My first hackathon. I have coded for two years.", HelpfulFeedback: "Ask for help sooner. It made me a better teammate.",
		TrackInterest: "Not sure yet", DreamBuild: "A tool that finds study spots with open seats.",
		ReferralSource: "A friend", RamadanFasting: new("No"), Excitement: 8,
		// A resume is required; a link satisfies it without a stored upload.
		ResumeUrl:            new("https://example.com/resume.pdf"),
		AgreeToCodeOfConduct: true, MlhCodeOfConduct: true, MlhDataSharing: true,
	}
}

// edit is the same application as the form sends it to edit one: no consents.
func edit(in *queryv1.HackathonServiceRegisterRequest) *queryv1.HackathonServiceUpdateMyRegistrationRequest {
	out := &queryv1.HackathonServiceUpdateMyRegistrationRequest{}
	b, err := proto.Marshal(in)
	if err == nil {
		err = proto.Unmarshal(b, out)
	}
	if err != nil {
		panic(err)
	}
	return out
}

func nextYear() int32 { return int32(time.Now().Year() + 1) } //nolint:gosec // a calendar year

// link makes the user link a Discord account for h, through the service, as the
// portal's routes do, and returns the account the roles are published to.
func (r *rig) link(u, h, account string) {
	r.t.Helper()
	dc := queryv1connect.NewDiscordServiceClient(http.DefaultClient, r.url, rpctest.As(u))
	started := call(r.t, dc.StartLink, &queryv1.DiscordServiceStartLinkRequest{HackathonId: &h, Then: "portal"})
	if done := call(r.t, dc.CompleteLink, &queryv1.DiscordServiceCompleteLinkRequest{State: started.GetState(), Code: "code-" + account}); !done.Ok {
		r.t.Fatalf("link %s: %v", account, done)
	}
}

// roles is what Discord was last told for the account.
func (r *rig) roles(account string) domain.Metadata {
	r.t.Helper()
	m, _ := r.world.Last(account)
	return m
}

// set gives the string field of m that name.
func set(m proto.Message, field, value string) {
	rm := m.ProtoReflect()
	rm.Set(rm.Descriptor().Fields().ByName(protoreflect.Name(field)), protoreflect.ValueOfString(value))
}

func cacheGet(r *rig, key string) (any, bool) { return cache.Get[any](r.cache, key) }

// post sends body, JSON text, to the method as the user, for what a generated
// client cannot say: a key the message does not have.
func (r *rig) post(method, user, body string) {
	r.t.Helper()
	req, err := http.NewRequestWithContext(r.t.Context(), http.MethodPost, r.url+"/query.v1.HackathonService/"+method, strings.NewReader(body))
	if err != nil {
		r.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-test-caller", user)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		r.t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK {
		r.t.Fatalf("%s: %s", method, res.Status)
	}
}

// violations are the messages of the buf.validate.Violations detail of err, in
// order: what the client reads for a request that broke a rule.
func violations(err error) []string {
	var ce *connect.Error
	if !errors.As(err, &ce) {
		return nil
	}
	var messages []string
	for _, d := range ce.Details() {
		if v, ok := valueOf(d).(*validate.Violations); ok {
			for _, violation := range v.GetViolations() {
				messages = append(messages, violation.GetMessage())
			}
		}
	}
	return messages
}

func valueOf(d *connect.ErrorDetail) any {
	v, err := d.Value()
	if err != nil {
		return nil
	}
	return v
}
