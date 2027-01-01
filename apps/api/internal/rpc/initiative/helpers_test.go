package initiative_test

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

	"github.com/DataScience-GT/query/apps/api/internal/gen/query/v1/queryv1connect"
	"github.com/DataScience-GT/query/apps/api/internal/mail/mailtest"
	"github.com/DataScience-GT/query/apps/api/internal/membership"
	"github.com/DataScience-GT/query/apps/api/internal/resumefiles"
	"github.com/DataScience-GT/query/apps/api/internal/resumefiles/resumefilestest"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/initiative"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/rpctest"
	"github.com/DataScience-GT/query/apps/api/internal/testdb"
)

const day = 24 * time.Hour

// rig is the initiative service behind the real mux, over a fresh database.
type rig struct {
	pool *pgxpool.Pool
	srv  *rpctest.Server
	out  *mailtest.Outbox
	// files is the resume bucket.
	files *resumefilestest.Store
}

func newRig(t *testing.T) *rig {
	t.Helper()
	pool, _ := testdb.New(t)
	return newRigOn(t, pool, pool)
}

// newRigOn serves the service on db, which reads and writes through pool.
func newRigOn(t *testing.T, pool *pgxpool.Pool, db initiative.DB) *rig {
	t.Helper()
	files := &resumefilestest.Store{}
	r := newRigWith(t, pool, db, files)
	r.files = files
	return r
}

// newRigWith is newRigOn with the bucket given, which may be nil.
func newRigWith(t *testing.T, pool *pgxpool.Pool, db initiative.DB, files resumefiles.Store) *rig {
	t.Helper()
	out := &mailtest.Outbox{}
	srv := rpctest.Start(t, pool, func(opts ...connect.HandlerOption) (string, http.Handler) {
		return queryv1connect.NewInitiativeServiceHandler(initiative.New(db, out, files), opts...)
	})
	r := &rig{pool: pool, srv: srv, out: out}
	// The tests list and join, which needs the semester being prepared open.
	r.exec(t, `INSERT INTO club_project_opening (term) VALUES ($1) ON CONFLICT DO NOTHING`, membership.ProjectsTerm(time.Now()))
	return r
}

// as is a client that calls as the user id, or anonymously when it is empty.
func (r *rig) as(id string) queryv1connect.InitiativeServiceClient {
	var opts []connect.ClientOption
	if id != "" {
		opts = append(opts, rpctest.As(id))
	}
	return queryv1connect.NewInitiativeServiceClient(http.DefaultClient, r.srv.URL, opts...)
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

// users makes users with these ids, whose email is "<id>@gatech.edu".
func (r *rig) users(t *testing.T, ids ...string) {
	t.Helper()
	for _, id := range ids {
		rpctest.User(t, r.pool, id)
	}
}

// leader gives the user an active project leader row.
func (r *rig) leader(t *testing.T, id string) {
	t.Helper()
	r.exec(t, `INSERT INTO project_leader (user_id) VALUES ($1)`, id)
}

// member gives the user a membership that ends at end.
func (r *rig) member(t *testing.T, id string, end time.Time) {
	t.Helper()
	r.exec(t, `INSERT INTO member (user_id, first_name, last_name, membership_start_date, membership_end_date)
		VALUES ($1, 'Ada', 'Lovelace', now() - interval '1 year', $2)`, id, end)
}

// initiative makes an initiative led by leader, with a cap of max (0 for none).
func (r *rig) initiative(t *testing.T, leader, status string, max int) string {
	t.Helper()
	var capacity *int
	if max > 0 {
		capacity = &max
	}
	var id string
	r.scan(t, `INSERT INTO initiative (leader_user_id, title, status, max_members) VALUES ($1, 'Sensor Net', $2, $3) RETURNING id`,
		leader, status, capacity)(&id)
	return id
}

// apply files an application of the user to the initiative.
func (r *rig) apply(t *testing.T, initiativeID, userID, status string) {
	t.Helper()
	r.exec(t, `INSERT INTO initiative_application (initiative_id, user_id, status, pitch) VALUES ($1, $2, $3, 'Why me')`, initiativeID, userID, status)
}

func (r *rig) status(t *testing.T, initiativeID, userID string) string {
	t.Helper()
	var status string
	r.scan(t, `SELECT status FROM initiative_application WHERE initiative_id = $1 AND user_id = $2`, initiativeID, userID)(&status)
	return status
}

func (r *rig) count(t *testing.T, sql string, args ...any) int {
	t.Helper()
	var n int
	r.scan(t, sql, args...)(&n)
	return n
}

// beforeExec runs hook ahead of every statement a transaction executes, as if
// another request had got in between a read and a write. The hook sees the
// statement and the transaction.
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
