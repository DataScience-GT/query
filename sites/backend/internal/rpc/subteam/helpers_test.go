package subteam_test

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	validate "buf.build/gen/go/bufbuild/protovalidate/protocolbuffers/go/buf/validate"
	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1/queryv1connect"
	"github.com/DataScience-GT/query/sites/backend/internal/mail/mailtest"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/initiative"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/rpctest"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/subteam"
	"github.com/DataScience-GT/query/sites/backend/internal/testdb"
)

const (
	day = 24 * time.Hour
	// The form of the subteam the tests apply to: one required question, one not.
	questions = `[{"id":"q_why","prompt":"Why events?","required":true},{"id":"q_extra","prompt":"Anything else?","required":false}]`
)

// rig is the subteam service behind the real mux, over a fresh database.
type rig struct {
	pool *pgxpool.Pool
	srv  *rpctest.Server
	out  *mailtest.Outbox
}

func newRig(t *testing.T) *rig {
	t.Helper()
	pool, _ := testdb.New(t)
	return newRigOn(t, pool, pool)
}

// newRigOn serves the service on db, which reads and writes through pool.
func newRigOn(t *testing.T, pool *pgxpool.Pool, db initiative.DB) *rig {
	t.Helper()
	out := &mailtest.Outbox{}
	srv := rpctest.Start(t, pool, func(opts ...connect.HandlerOption) (string, http.Handler) {
		return queryv1connect.NewSubteamServiceHandler(subteam.New(db, out), opts...)
	})
	return &rig{pool: pool, srv: srv, out: out}
}

// as is a client that calls as the user id, or anonymously when it is empty.
func (r *rig) as(id string) queryv1connect.SubteamServiceClient {
	var opts []connect.ClientOption
	if id != "" {
		opts = append(opts, rpctest.As(id))
	}
	return queryv1connect.NewSubteamServiceClient(http.DefaultClient, r.srv.URL, opts...)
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

// users makes users with these ids, whose email is "<id>@gatech.edu".
func (r *rig) users(t *testing.T, ids ...string) {
	t.Helper()
	for _, id := range ids {
		rpctest.User(t, r.pool, id)
	}
}

// member gives the user a membership that ends at end.
func (r *rig) member(t *testing.T, id string, end time.Time) {
	t.Helper()
	r.exec(t, `INSERT INTO member (user_id, first_name, last_name, membership_start_date, membership_end_date)
		VALUES ($1, 'Ada', 'Lovelace', now() - interval '1 year', $2)`, id, end)
}

// subteam makes the subteam Events, with the questions above.
func (r *rig) subteam(t *testing.T, open bool) string {
	t.Helper()
	var id string
	r.scan(t, `INSERT INTO subteam (name, questions, is_open) VALUES ('Events', $1, $2) RETURNING id`, questions, open)(&id)
	return id
}

// apply files an application of the user to the subteam.
func (r *rig) apply(t *testing.T, subteamID, userID, status string) string {
	t.Helper()
	var id string
	r.scan(t, `INSERT INTO subteam_application (subteam_id, user_id, status, answers) VALUES ($1, $2, $3, '[]') RETURNING id`, subteamID, userID, status)(&id)
	return id
}

func (r *rig) status(t *testing.T, applicationID string) string {
	t.Helper()
	var status string
	r.scan(t, `SELECT status FROM subteam_application WHERE id = $1`, applicationID)(&status)
	return status
}

// beforeExec runs hook ahead of every statement a transaction executes, as if
// another request had got in between a read and a write.
type beforeExec struct {
	*pgxpool.Pool
	hook func(ctx context.Context, tx pgx.Tx, sql string)
}

func (b beforeExec) Begin(ctx context.Context) (pgx.Tx, error) {
	tx, err := b.Pool.Begin(ctx)
	return hooked{Tx: tx, hook: b.hook}, err
}

type hooked struct {
	pgx.Tx
	hook func(ctx context.Context, tx pgx.Tx, sql string)
}

func (h hooked) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	h.hook(ctx, h.Tx, sql)
	return h.Tx.Exec(ctx, sql, args...)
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
