// ports: none, new in the Go backend. The payment-link block of app/(portal)/api/auth/verify-email/route.ts and linkPaidPaymentByVerifiedEmail in packages/auth/src/config.ts become this method, and their cases are in internal/membership.
package signin_test

import (
	"net/http"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"

	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1/queryv1connect"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/rpctest"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/signin"
	"github.com/DataScience-GT/query/sites/backend/internal/testdb"
)

type rig struct {
	pool *pgxpool.Pool
	srv  *rpctest.Server
}

func newRig(t *testing.T) *rig {
	t.Helper()
	pool, _ := testdb.New(t)
	srv := rpctest.Start(t, pool, func(opts ...connect.HandlerOption) (string, http.Handler) {
		return queryv1connect.NewSignInServiceHandler(signin.New(pool), opts...)
	})
	return &rig{pool: pool, srv: srv}
}

func (r *rig) claim(t *testing.T, userID string) (*queryv1.SignInServiceClaimPaymentsResponse, error) {
	t.Helper()
	res, err := queryv1connect.NewSignInServiceClient(http.DefaultClient, r.srv.InternalURL).
		ClaimPayments(t.Context(), connect.NewRequest(&queryv1.SignInServiceClaimPaymentsRequest{UserId: userID}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func (r *rig) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := r.pool.Exec(t.Context(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func TestClaimPaymentsLinksTheUsersOwnPaidPaymentByTheirStoredEmail(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.exec(t, `INSERT INTO "user" (id, email, name) VALUES ('u1', 'Ada@Example.test', 'Ada Lovelace'), ('u2', 'u2@example.test', NULL)`)
	r.exec(t, `INSERT INTO stripe_payment (stripe_session_id, customer_email, customer_name, amount_total, payment_status)
		VALUES ('s1', 'ada@example.test', 'Ada L', 2500, 'paid')`)

	// The caller is the Next server and names nobody's email: a forged call for
	// another user finds that user's own payments or nothing.
	got, err := r.claim(t, "u2")
	if err != nil || got.Linked || got.Reason != "no-payment" {
		t.Errorf("another user: %v, %v", got, err)
	}
	got, err = r.claim(t, "u1")
	if err != nil || !got.Linked || got.Reason != "" {
		t.Fatalf("the payer: %v, %v", got, err)
	}
	var linked, first string
	if err := r.pool.QueryRow(t.Context(), `SELECT p.linked_user_id, m.first_name FROM stripe_payment p, member m WHERE m.user_id = 'u1'`).Scan(&linked, &first); err != nil || linked != "u1" || first != "Ada" {
		t.Errorf("linked to %q, member %q, %v", linked, first, err)
	}
	// Sign-in asks every time, and a second ask changes nothing.
	got, err = r.claim(t, "u1")
	if err != nil || got.Linked || got.Reason != "already-linked" {
		t.Errorf("second ask: %v, %v", got, err)
	}
}

func TestClaimPaymentsRefusesAnUnknownUserAndAnEmptyId(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	_, err := r.claim(t, "nobody")
	rpctest.Refused(t, "unknown user", err, connect.CodeNotFound, "User not found")
	if _, err := r.claim(t, ""); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("empty id: %v", err)
	}
}

// Only the Next server reaches /internal, so the browser's /rpc mount does not
// serve this method at all.
func TestClaimPaymentsIsNotServedToTheBrowser(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, r.srv.URL+queryv1connect.SignInServiceClaimPaymentsProcedure, strings.NewReader(`{"userId":"u1"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusNotFound {
		t.Errorf("got %d", res.StatusCode)
	}
}
