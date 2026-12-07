// ports: packages/api/src/services/status-samples.test.ts (error classification)
package metrics_test

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"connectrpc.com/connect"
	dto "github.com/prometheus/client_model/go"

	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1/queryv1connect"
	"github.com/DataScience-GT/query/sites/backend/internal/metrics"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/rpctest"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/user"
	"github.com/DataScience-GT/query/sites/backend/internal/testdb"
)

// metric is the series of family named name whose labels are all of labels, or nil.
func metric(t *testing.T, name string, labels map[string]string) *dto.Metric {
	t.Helper()
	families, err := metrics.Registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range families {
		if f.GetName() != name {
			continue
		}
	next:
		for _, m := range f.GetMetric() {
			for _, l := range m.GetLabel() {
				if want, ok := labels[l.GetName()]; !ok || want != l.GetValue() {
					continue next
				}
			}
			if len(m.GetLabel()) == len(labels) {
				return m
			}
		}
	}
	return nil
}

func calls(t *testing.T, procedure, code string) uint64 {
	t.Helper()
	m := metric(t, "dsgt_rpc_duration_seconds", map[string]string{"procedure": procedure, "code": code})
	if m == nil {
		return 0
	}
	return m.GetHistogram().GetSampleCount()
}

// Every call is timed under its procedure and outcome, the ones a guard refuses
// included: a request the rate limiter rejects is still a request.
func TestEveryCallIsTimedByProcedureAndOutcome(t *testing.T) {
	pool, _ := testdb.New(t)
	rpctest.User(t, pool, "u1")
	srv := rpctest.Start(t, pool, func(opts ...connect.HandlerOption) (string, http.Handler) {
		return queryv1connect.NewUserServiceHandler(user.New(pool), opts...)
	})
	const me = queryv1connect.UserServiceMeProcedure
	okBefore, refusedBefore := calls(t, me, "ok"), calls(t, me, "unauthenticated")

	signedIn := queryv1connect.NewUserServiceClient(http.DefaultClient, srv.URL, rpctest.As("u1"))
	anonymous := queryv1connect.NewUserServiceClient(http.DefaultClient, srv.URL)
	for range 5 {
		if _, err := signedIn.Me(t.Context(), connect.NewRequest(&queryv1.UserServiceMeRequest{})); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := anonymous.Me(t.Context(), connect.NewRequest(&queryv1.UserServiceMeRequest{})); err == nil {
		t.Fatal("an anonymous call was served")
	}

	if got := calls(t, me, "ok") - okBefore; got != 5 {
		t.Errorf("ok calls = %d, want 5", got)
	}
	if got := calls(t, me, "unauthenticated") - refusedBefore; got != 1 {
		t.Errorf("unauthenticated calls = %d, want 1", got)
	}
}

// Only the 5xx-class codes are downtime on the status page. A client error is the
// caller's mistake.
func TestOnlyServerErrorsCountAsErrorsOnTheStatusPage(t *testing.T) {
	for code, want := range map[connect.Code]bool{
		connect.CodeInternal:         true,
		connect.CodeUnknown:          true,
		connect.CodeDataLoss:         true,
		connect.CodeUnimplemented:    true,
		connect.CodeUnavailable:      true,
		connect.CodeDeadlineExceeded: true,

		connect.CodeUnauthenticated:    false,
		connect.CodePermissionDenied:   false,
		connect.CodeInvalidArgument:    false,
		connect.CodeNotFound:           false,
		connect.CodeResourceExhausted:  false,
		connect.CodeAlreadyExists:      false,
		connect.CodeFailedPrecondition: false,
		connect.CodeAborted:            false,
		connect.CodeCanceled:           false,
	} {
		var gotDuration time.Duration
		var gotErr, called bool
		sample := func(d time.Duration, serverError bool) { gotDuration, gotErr, called = d, serverError, true }
		next := func(context.Context, connect.AnyRequest) (connect.AnyResponse, error) {
			time.Sleep(time.Millisecond)
			return nil, connect.NewError(code, errors.New("x"))
		}
		_, err := metrics.Interceptor(sample)(next)(t.Context(), connect.NewRequest(&queryv1.UserServiceMeRequest{}))
		if connect.CodeOf(err) != code || !called || gotErr != want || gotDuration < time.Millisecond {
			t.Errorf("%s: sampled (%v, error %v), want error %v", code, gotDuration, gotErr, want)
		}
	}
}

func TestASuccessfulCallIsNotAnError(t *testing.T) {
	var gotErr = true
	next := func(context.Context, connect.AnyRequest) (connect.AnyResponse, error) { return nil, nil }
	_, err := metrics.Interceptor(func(_ time.Duration, serverError bool) { gotErr = serverError })(next)(t.Context(), connect.NewRequest(&queryv1.UserServiceMeRequest{}))
	if err != nil || gotErr {
		t.Errorf("err %v, serverError %v", err, gotErr)
	}
}
