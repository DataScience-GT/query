package admin_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	validate "buf.build/gen/go/bufbuild/protovalidate/protocolbuffers/go/buf/validate"
	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/apps/api/internal/auth"
	"github.com/DataScience-GT/query/apps/api/internal/cache"
	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	"github.com/DataScience-GT/query/apps/api/internal/discord"
	"github.com/DataScience-GT/query/apps/api/internal/discord/discordtest"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/gen/query/v1/queryv1connect"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/admin"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/rpctest"
	"github.com/DataScience-GT/query/apps/api/internal/testdb"
)

const (
	notAdmin    = "Admin access required"
	needSuper   = "Super admin access required"
	readOnly    = "Bug testers have read-only access. Ask an admin to make this change."
	tokenSecret = "tttttttttttttttttttttttttttttttttttttttt"
	origin      = "https://datasciencegt.org"
)

var discordApp = discord.Config{ClientID: "client-1", ClientSecret: "secret-1", InviteURL: "https://discord.gg/test"}

// rig is the admin service behind the real mux, over a fresh database, with the
// cache the server gives it and a fake Discord.
type rig struct {
	pool    *pgxpool.Pool
	cache   *cache.Cache
	url     string
	world   *discordtest.World
	discord *discord.Discord
}

func newRig(t *testing.T) *rig {
	t.Helper()
	pool, _ := testdb.New(t)
	return newRigOn(t, pool, pool)
}

func newRigOn(t *testing.T, pool *pgxpool.Pool, db dbq.DBTX) *rig {
	t.Helper()
	world := discordtest.New(t)
	d := discord.New(pool, discord.Options{Config: &discordApp, Secret: tokenSecret, API: world.URL(), Origin: origin})
	c := cache.New(cache.Options{})
	t.Cleanup(c.Close)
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
	if err := m.Register(func(opts ...connect.HandlerOption) (string, http.Handler) {
		return queryv1connect.NewAdminServiceHandler(admin.New(db, d), opts...)
	}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(m)
	t.Cleanup(srv.Close)
	return &rig{pool: pool, cache: c, url: srv.URL + rpc.Prefix, world: world, discord: d}
}

// beforeWrite runs hook ahead of every query the service sends to Postgres, as
// if another request committed between the authorization read and the write.
type beforeWrite struct {
	*pgxpool.Pool
	hook func(ctx context.Context, sql string)
}

func (b beforeWrite) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	b.hook(ctx, sql)
	return b.Pool.Exec(ctx, sql, args...)
}

func (b beforeWrite) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	b.hook(ctx, sql)
	return b.Pool.QueryRow(ctx, sql, args...)
}

// as is a client that calls as the user id, or anonymously when it is empty.
func (r *rig) as(id string) queryv1connect.AdminServiceClient {
	var opts []connect.ClientOption
	if id != "" {
		opts = append(opts, rpctest.As(id))
	}
	return queryv1connect.NewAdminServiceClient(http.DefaultClient, r.url, opts...)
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

// user makes a user whose email is "<id>@gatech.edu", with the admin role when one
// is given.
func (r *rig) user(t *testing.T, id string, role ...string) string {
	t.Helper()
	rpctest.User(t, r.pool, id)
	for _, ro := range role {
		rpctest.Admin(t, r.pool, id, ro)
	}
	return id
}

// row is the id of the user's admin row.
func (r *rig) row(t *testing.T, userID string) string {
	t.Helper()
	var id string
	r.scan(t, `SELECT id FROM admin WHERE user_id = $1`, userID)(&id)
	return id
}

// trail is the latest audit row of an action on a user: who wrote it, how loudly,
// and its metadata.
func (r *rig) trail(t *testing.T, action, resource string) (by, severity string, metadata map[string]any) {
	t.Helper()
	var raw []byte
	r.scan(t, `SELECT user_id, severity::text, metadata FROM audit_logs WHERE action = $1 AND resource_id = $2 ORDER BY created_at DESC, id DESC LIMIT 1`, action, resource)(&by, &severity, &raw)
	if err := json.Unmarshal(raw, &metadata); err != nil {
		t.Fatal(err)
	}
	return by, severity, metadata
}

// edition makes an open hackathon, which is what a volunteer's Discord role needs.
func (r *rig) edition(t *testing.T, name string) string {
	t.Helper()
	var id string
	r.scan(t, `INSERT INTO hackathon (name, start_date, end_date, status) VALUES ($1, now(), now() + interval '2 days', 'open') RETURNING id`, name)(&id)
	return id
}

// linked makes the user a judge of the edition and signs them in to Discord as their
// own account, the way the callback does. A judge holds a role there, so they may
// link before they are given the volunteer tier.
func (r *rig) linked(t *testing.T, user, hackathon string) {
	t.Helper()
	r.exec(t, `INSERT INTO judge (user_id, hackathon_id, name, email, is_active) VALUES ($1, $2, 'Judge', $3, true)`, user, hackathon, user+"@gatech.edu")
	state, err := discord.SignState(discord.State{U: user, H: hackathon, T: "portal"}, tokenSecret, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	res, err := r.discord.Complete(t.Context(), user, state, "code-"+account(user), false)
	if err != nil || !res.OK {
		t.Fatalf("%s did not link: %+v, %v", user, res, err)
	}
}

func account(user string) string { return "d-" + user }

// holds fails the test unless Discord was last told that the user holds want.
func (r *rig) holds(t *testing.T, user string, want discord.Metadata) {
	t.Helper()
	if got, ok := r.world.Last(account(user)); !ok || got != want {
		t.Errorf("Discord holds %+v (written: %v) for %s, want %+v", got, ok, user, want)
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

// create calls Create as the user.
func (r *rig) create(t *testing.T, caller string, m *queryv1.AdminServiceCreateRequest) (*queryv1.AdminServiceCreateResponse, error) {
	t.Helper()
	res, err := r.as(caller).Create(t.Context(), connect.NewRequest(m))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

// update calls Update as the user.
func (r *rig) update(t *testing.T, caller string, m *queryv1.AdminServiceUpdateRequest) (*queryv1.AdminServiceUpdateResponse, error) {
	t.Helper()
	res, err := r.as(caller).Update(t.Context(), connect.NewRequest(m))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

// remove calls Remove as the user.
func (r *rig) remove(t *testing.T, caller, adminID string) error {
	t.Helper()
	_, err := r.as(caller).Remove(t.Context(), connect.NewRequest(&queryv1.AdminServiceRemoveRequest{AdminId: adminID}))
	return err
}
