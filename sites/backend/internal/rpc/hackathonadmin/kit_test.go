package hackathonadmin_test

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"

	domain "github.com/DataScience-GT/query/sites/backend/internal/discord"
	"github.com/DataScience-GT/query/sites/backend/internal/discord/discordtest"
	"github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1/queryv1connect"
	"github.com/DataScience-GT/query/sites/backend/internal/mail/mailtest"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/hackathonadmin"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/rpctest"
	"github.com/DataScience-GT/query/sites/backend/internal/testdb"
)

const tokenSecret = "tttttttttttttttttttttttttttttttttttttttt"

var discordConfig = domain.Config{ClientID: "client-1", ClientSecret: "secret-1", InviteURL: "https://discord.gg/test"}

// rig is the service behind the real mux, over a fresh database, a fake Discord
// and an outbox that nothing leaves.
type rig struct {
	t      *testing.T
	pool   *pgxpool.Pool
	srv    *rpctest.Server
	outbox *mailtest.Outbox
	world  *discordtest.World
	d      *domain.Discord
}

// newRig starts the service. env is the process environment it reads, such as
// EMAIL_MAX_CONNECTIONS. A rig whose Discord is off is the production default
// without DISCORD_CLIENT_ID.
func newRig(t *testing.T, env map[string]string) *rig {
	t.Helper()
	pool, _ := testdb.New(t)
	world := discordtest.New(t)
	o := domain.Options{Config: &discordConfig, Secret: tokenSecret, API: world.URL(), Origin: "https://datasciencegt.org"}
	return start(t, pool, world, domain.New(pool, o), env)
}

func start(t *testing.T, pool *pgxpool.Pool, world *discordtest.World, d *domain.Discord, env map[string]string) *rig {
	outbox := &mailtest.Outbox{}
	svc := hackathonadmin.New(pool, d, outbox, func(k string) string { return env[k] })
	srv := rpctest.Start(t, pool, func(opts ...connect.HandlerOption) (string, http.Handler) {
		return queryv1connect.NewHackathonAdminServiceHandler(svc, opts...)
	})
	return &rig{t: t, pool: pool, srv: srv, outbox: outbox, world: world, d: d}
}

// as is a client that calls as the user, or anonymously when it is empty.
func (r *rig) as(user string) queryv1connect.HackathonAdminServiceClient {
	var opts []connect.ClientOption
	if user != "" {
		opts = append(opts, rpctest.As(user))
	}
	return queryv1connect.NewHackathonAdminServiceClient(http.DefaultClient, r.srv.URL, opts...)
}

func (r *rig) exec(sql string, args ...any) {
	r.t.Helper()
	if _, err := r.pool.Exec(context.Background(), sql, args...); err != nil {
		r.t.Fatalf("%s: %v", sql, err)
	}
}

func one[T any](r *rig, sql string, args ...any) T {
	r.t.Helper()
	var v T
	if err := r.pool.QueryRow(context.Background(), sql, args...).Scan(&v); err != nil {
		r.t.Fatalf("%s: %v", sql, err)
	}
	return v
}

// user is an account named "User <tag>" with the address <tag>@example.test.
func (r *rig) user(tag string) string {
	r.t.Helper()
	id := "ha-" + tag
	r.exec(`INSERT INTO "user" (id, email, name) VALUES ($1, $2, $3)`, id, tag+"@example.test", "User "+tag)
	return id
}

// staff is a user with an admin row of the role.
func (r *rig) staff(tag, role string) string {
	r.t.Helper()
	id := r.user(tag)
	rpctest.Admin(r.t, r.pool, id, role)
	return id
}

type edition struct {
	status   string
	capacity *int
	start    time.Time
}

func capacity(n int) func(*edition) { return func(e *edition) { e.capacity = &n } }
func ended(e *edition)              { e.status = "completed" }

// hackathon is an open edition.
func (r *rig) hackathon(tag string, opts ...func(*edition)) string {
	r.t.Helper()
	e := edition{status: "open", start: time.Now().Add(240 * time.Hour)}
	for _, o := range opts {
		o(&e)
	}
	return one[string](r, `INSERT INTO hackathon (name, start_date, end_date, status, max_participants) VALUES ($1, $2, $3, $4, $5) RETURNING id`,
		"HA "+tag, e.start, e.start.Add(48*time.Hour), e.status, e.capacity)
}

// participant registers the user at the edition with the status.
func (r *rig) participant(h, user, status string) string {
	r.t.Helper()
	return one[string](r, `INSERT INTO hackathon_participant (hackathon_id, user_id, registration_status) VALUES ($1, $2, $3) RETURNING id`, h, user, status)
}

// applicants registers n pending people, oldest first, and returns their participant ids.
func (r *rig) applicants(h string, n int, tag string) (participants, users []string) {
	r.t.Helper()
	for i := range n {
		u := r.user(fmt.Sprintf("%s%d", tag, i))
		participants = append(participants, one[string](r, `INSERT INTO hackathon_participant (hackathon_id, user_id, registration_status, registered_at) VALUES ($1, $2, 'pending', now() - make_interval(secs => $3)) RETURNING id`, h, u, float64(n-i)))
		users = append(users, u)
	}
	return participants, users
}

func (r *rig) status(participant string) string {
	r.t.Helper()
	return one[string](r, `SELECT registration_status FROM hackathon_participant WHERE id = $1`, participant)
}

func (r *rig) bloom(participant string) *string {
	r.t.Helper()
	return one[*string](r, `SELECT food_group FROM hackathon_participant WHERE id = $1`, participant)
}

func (r *rig) audits(action string) int {
	r.t.Helper()
	return one[int](r, `SELECT count(*)::int FROM audit_logs WHERE action = $1`, action)
}

// call is a method on a client, called and required to succeed.
func call[Q, R any](t *testing.T, method func(context.Context, *connect.Request[Q]) (*connect.Response[R], error), req *Q) *R {
	t.Helper()
	res, err := method(t.Context(), connect.NewRequest(req))
	if err != nil {
		t.Fatalf("%T: %v", req, err)
	}
	return res.Msg
}

// fails is a method on a client, called and required to fail; it returns the error.
func fails[Q, R any](t *testing.T, method func(context.Context, *connect.Request[Q]) (*connect.Response[R], error), req *Q) error {
	t.Helper()
	res, err := method(t.Context(), connect.NewRequest(req))
	if err == nil {
		t.Fatalf("%T succeeded with %v", req, res.Msg)
	}
	return err
}

func ptr[T any](v T) *T { return &v }

// link completes the Discord link of the user at the edition as the Discord account
// d-<tag>, which is what the callback route does with the code Discord sent back.
func (r *rig) link(user, hackathon, tag string, ramadan *int) {
	r.t.Helper()
	state, err := domain.SignState(domain.State{U: user, H: hackathon, R: ramadan, T: "portal"}, tokenSecret, time.Now())
	if err != nil {
		r.t.Fatal(err)
	}
	res, err := r.d.Complete(r.t.Context(), user, state, "code-d-"+tag, false)
	if err != nil || !res.OK {
		r.t.Fatalf("%s did not link: %+v %v", tag, res, err)
	}
}
