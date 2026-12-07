package judge_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	validate "buf.build/gen/go/bufbuild/protovalidate/protocolbuffers/go/buf/validate"
	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/sites/backend/internal/audit"
	"github.com/DataScience-GT/query/sites/backend/internal/auth"
	"github.com/DataScience-GT/query/sites/backend/internal/cache"
	"github.com/DataScience-GT/query/sites/backend/internal/checkin"
	"github.com/DataScience-GT/query/sites/backend/internal/discord"
	"github.com/DataScience-GT/query/sites/backend/internal/discord/discordtest"
	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1/queryv1connect"
	"github.com/DataScience-GT/query/sites/backend/internal/mail/mailtest"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/judge"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/rpctest"
	"github.com/DataScience-GT/query/sites/backend/internal/testdb"
)

const (
	day         = 24 * time.Hour
	tokenSecret = "tttttttttttttttttttttttttttttttttttttttt"
	origin      = "https://datasciencegt.org"
)

var discordApp = discord.Config{ClientID: "client-1", ClientSecret: "secret-1", InviteURL: "https://discord.gg/test"}

// rig is the judge service behind the real mux, over a fresh database, with a fake
// Discord and an outbox that holds the mail.
type rig struct {
	pool    *pgxpool.Pool
	srv     *rpctest.Server
	out     *mailtest.Outbox
	world   *discordtest.World
	discord *discord.Discord
	cache   *cache.Cache
}

func newRig(t *testing.T) *rig {
	t.Helper()
	pool, _ := testdb.New(t)
	return build(t, pool, nil)
}

// cached is a rig whose mux has a cache, which rpctest does not give.
func cached(t *testing.T) *rig {
	t.Helper()
	pool, _ := testdb.New(t)
	c := cache.New(cache.Options{})
	t.Cleanup(c.Close)
	return build(t, pool, c)
}

func build(t *testing.T, pool *pgxpool.Pool, c *cache.Cache) *rig {
	t.Helper()
	world := discordtest.New(t)
	d := discord.New(pool, discord.Options{Config: &discordApp, Secret: tokenSecret, API: world.URL(), Origin: origin})
	out := &mailtest.Outbox{}
	desk := checkin.New(pool, audit.New(pool), d)
	r := &rig{pool: pool, out: out, world: world, discord: d, cache: c}
	handler := func(opts ...connect.HandlerOption) (string, http.Handler) {
		return queryv1connect.NewJudgeServiceHandler(judge.New(pool, desk, d, out, origin), opts...)
	}
	if c == nil {
		r.srv = rpctest.Start(t, pool, handler)
		return r
	}
	m := rpc.NewMux(rpc.Config{
		Store: auth.NewStore(pool),
		Cache: c,
		Authenticate: func(_ context.Context, h http.Header) (*auth.User, error) {
			if id := h.Get("x-test-caller"); id != "" {
				return &auth.User{ID: id, Email: id + "@gatech.edu"}, nil
			}
			return nil, nil
		},
	})
	if err := m.Register(handler); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(m)
	t.Cleanup(srv.Close)
	r.srv = &rpctest.Server{URL: srv.URL + rpc.Prefix}
	return r
}

// as is a client that calls as the user id, or anonymously when it is empty.
func (r *rig) as(id string) queryv1connect.JudgeServiceClient {
	var opts []connect.ClientOption
	if id != "" {
		opts = append(opts, rpctest.As(id))
	}
	return queryv1connect.NewJudgeServiceClient(http.DefaultClient, r.srv.URL, opts...)
}

func (r *rig) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := r.pool.Exec(t.Context(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func (r *rig) scan(t *testing.T, sql string, args ...any) func(dest ...any) {
	t.Helper()
	return func(dest ...any) {
		t.Helper()
		if err := r.pool.QueryRow(t.Context(), sql, args...).Scan(dest...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
}

func (r *rig) count(t *testing.T, sql string, args ...any) int {
	t.Helper()
	var n int
	r.scan(t, sql, args...)(&n)
	return n
}

// user makes a user whose email is "<id>@gatech.edu", with the admin role when one is given.
func (r *rig) user(t *testing.T, id string, role ...string) string {
	t.Helper()
	rpctest.User(t, r.pool, id)
	for _, ro := range role {
		rpctest.Admin(t, r.pool, id, ro)
	}
	return id
}

// edition makes an open, public hackathon that starts in a month, with these tracks.
func (r *rig) edition(t *testing.T, tag string, tracks ...string) string {
	t.Helper()
	var id string
	r.scan(t, `INSERT INTO hackathon (name, start_date, end_date, status, tracks) VALUES ($1, $2, $3, 'open', $4) RETURNING id`,
		"Judge "+tag, time.Now().Add(30*day), time.Now().Add(32*day), tracks)(&id)
	return id
}

// rostered makes the user a judge of the edition, approved or not, and returns the judge row's id.
func (r *rig) rostered(t *testing.T, user, hackathon string, active bool) string {
	t.Helper()
	var id string
	r.scan(t, `INSERT INTO judge (user_id, hackathon_id, name, email, is_active) VALUES ($1, $2, $3, $4, $5) RETURNING id`,
		user, hackathon, "Judge "+user, user+"@gatech.edu", active)(&id)
	return id
}

// form is the application of a judge, changed by each change.
func form(hackathon string, change ...func(*queryv1.JudgeServiceRegisterRequest)) *queryv1.JudgeServiceRegisterRequest {
	m := &queryv1.JudgeServiceRegisterRequest{
		HackathonId: hackathon, Name: "Ada Lovelace", Email: "ada@example.com", CanAttendInPerson: ptr(true),
		PreviousExperience: "Judged two hackathons", WhyJudge: "Love seeing student projects",
	}
	for _, c := range change {
		c(m)
	}
	return m
}

// edit is form as an edit of the application.
func edit(m *queryv1.JudgeServiceRegisterRequest) *queryv1.JudgeServiceUpdateMyApplicationRequest {
	return &queryv1.JudgeServiceUpdateMyApplicationRequest{
		HackathonId: m.HackathonId, Name: m.Name, Email: m.Email, Phone: m.Phone, Company: m.Company, Title: m.Title, Specialty: m.Specialty,
		LinkedinUrl: m.LinkedinUrl, GithubUrl: m.GithubUrl, PreviousExperience: m.PreviousExperience, DietaryRestrictions: m.DietaryRestrictions,
		ShirtSize: m.ShirtSize, CanAttendInPerson: m.CanAttendInPerson, WhyJudge: m.WhyJudge, PreferredTrack: m.PreferredTrack,
	}
}

func (r *rig) register(t *testing.T, user string, m *queryv1.JudgeServiceRegisterRequest) error {
	t.Helper()
	_, err := r.as(user).Register(t.Context(), connect.NewRequest(m))
	return err
}

func (r *rig) setActive(t *testing.T, admin, judgeID string, active bool) error {
	t.Helper()
	_, err := r.as(admin).SetActive(t.Context(), connect.NewRequest(&queryv1.JudgeServiceSetActiveRequest{JudgeId: judgeID, IsActive: active}))
	return err
}

// audits are the metadata of the audit rows of one action on one resource, oldest first.
func (r *rig) audits(t *testing.T, action, resource string) []map[string]any {
	t.Helper()
	return audits(t, r.pool, action, resource)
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
		if v, err := d.Value(); err == nil {
			if vs, ok := v.(*validate.Violations); ok {
				for _, violation := range vs.GetViolations() {
					messages = append(messages, violation.GetMessage())
				}
			}
		}
	}
	return messages
}

// code is the Connect code of err, or Unknown for an error that is not one.
func code(err error) connect.Code {
	var ce *connect.Error
	if errors.As(err, &ce) {
		return ce.Code()
	}
	return connect.CodeUnknown
}

func ptr[T any](v T) *T { return &v }

func audits(t *testing.T, pool *pgxpool.Pool, action, resource string) []map[string]any {
	t.Helper()
	rows, err := pool.Query(t.Context(), `SELECT metadata FROM audit_logs WHERE action = $1 AND resource_id = $2 ORDER BY created_at, id`, action, resource)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []map[string]any
	for rows.Next() {
		var m map[string]any
		if err := rows.Scan(&m); err != nil {
			t.Fatal(err)
		}
		out = append(out, m)
	}
	return out
}

// link signs the user in to Discord as their own account, the way the callback does.
func (r *rig) link(t *testing.T, user, hackathon string) {
	t.Helper()
	state, err := discord.SignState(discord.State{U: user, H: hackathon, T: "portal"}, tokenSecret, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	res, err := r.discord.Complete(t.Context(), user, state, "code-d-"+user, false)
	if err != nil || !res.OK {
		t.Fatalf("%s did not link: %+v, %v", user, res, err)
	}
}

// holds fails the test unless Discord holds want for the user's account.
func (r *rig) holds(t *testing.T, user string, want discord.Metadata) {
	t.Helper()
	if got, ok := r.world.Last("d-" + user); !ok || got != want {
		t.Errorf("Discord holds %+v (written: %v) for %s, want %+v", got, ok, user, want)
	}
}
