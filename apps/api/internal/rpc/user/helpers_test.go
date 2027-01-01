package user_test

import (
	"errors"
	"net/http"
	"slices"
	"testing"

	validate "buf.build/gen/go/bufbuild/protovalidate/protocolbuffers/go/buf/validate"
	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/apps/api/internal/gen/query/v1/queryv1connect"
	"github.com/DataScience-GT/query/apps/api/internal/photos"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/rpctest"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/user"
	"github.com/DataScience-GT/query/apps/api/internal/testdb"
)

// rig is the user service behind the real mux, over a fresh database.
type rig struct {
	pool *pgxpool.Pool
	srv  *rpctest.Server
}

func newRig(t *testing.T) *rig {
	t.Helper()
	return newRigStoring(t, nil)
}

// newRigStoring is a rig whose uploads go to store.
func newRigStoring(t *testing.T, store photos.Store) *rig {
	t.Helper()
	pool, _ := testdb.New(t)
	srv := rpctest.Start(t, pool, func(opts ...connect.HandlerOption) (string, http.Handler) {
		return queryv1connect.NewUserServiceHandler(user.New(pool, store), opts...)
	})
	return &rig{pool: pool, srv: srv}
}

// as is a client that calls as the user id, or anonymously when it is empty.
func (r *rig) as(id string) queryv1connect.UserServiceClient {
	var opts []connect.ClientOption
	if id != "" {
		opts = append(opts, rpctest.As(id))
	}
	return queryv1connect.NewUserServiceClient(http.DefaultClient, r.srv.URL, opts...)
}

func (r *rig) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := r.pool.Exec(t.Context(), sql, args...); err != nil {
		t.Fatal(err)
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
		if v, ok := mustValue(d).(*validate.Violations); ok {
			for _, violation := range v.GetViolations() {
				messages = append(messages, violation.GetMessage())
			}
		}
	}
	return messages
}

func mustValue(d *connect.ErrorDetail) any {
	v, err := d.Value()
	if err != nil {
		return nil
	}
	return v
}

// invalid fails the test unless err is an InvalidArgument whose violations are
// exactly want.
func invalid(t *testing.T, what string, err error, want ...string) {
	t.Helper()
	if connect.CodeOf(err) != connect.CodeInvalidArgument || !slices.Equal(violations(err), want) {
		t.Errorf("%s: got %v with violations %q, want invalid_argument with %q", what, err, violations(err), want)
	}
}
