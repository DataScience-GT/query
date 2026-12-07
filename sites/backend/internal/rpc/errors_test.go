// ports: packages/api/src/.internal-tests/routers.test.ts (4. Secure Error Formatting: the masked internal error, the zod messages kept)
package rpc_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"connectrpc.com/connect"

	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/rpctest"
	"github.com/DataScience-GT/query/sites/backend/internal/testdb"
)

func faultMethods() []method {
	fail := func(name string, err func() error) method {
		return method{name: name, level: queryv1.Access_ACCESS_SIGNED_IN, read: true, run: func(context.Context) (bool, error) { return false, err() }}
	}
	return []method{
		fail("Shown", func() error { return rpc.Refuse(connect.CodeNotFound, "No such event.") }),
		fail("Leak", func() error { return errors.New(`ERROR: relation "admin" does not exist (SQLSTATE 42P01)`) }),
		fail("Wrapped", func() error { return connect.NewError(connect.CodeNotFound, errors.New("no rows in result set")) }),
		fail("Annotated", func() error {
			return connect.NewError(connect.CodeNotFound, fmt.Errorf("lookup %s: %w", "SELECT secret FROM admin", rpc.Refuse(connect.CodeNotFound, "No such event.")))
		}),
		fail("Panic", func() error { panic("boom") }),
		fail("Invalid", func() error {
			return rpc.Invalid(rpc.Violation{Field: "gt_email", Message: "Must be a gatech.edu address"})
		}),
	}
}

// What the client sees of a failure is what a handler wrote for it with Refuse
// or Invalid. Any other message, which may carry SQL, is replaced, and the log
// line keeps the detail and who was calling.
func TestFailuresShowOnlyWhatWasWrittenForTheClient(t *testing.T) {
	pool, _ := testdb.New(t)
	methods := faultMethods()
	sd := register(t, "Faults", methods)
	srv := rpctest.Start(t, pool, handler(sd, methods))
	rpctest.User(t, pool, "ada")

	for _, tc := range []struct {
		method, code, message, level, logged string
		status                               int
	}{
		{"Shown", "not_found", "No such event.", "warn", "No such event.", http.StatusNotFound},
		{"Leak", "internal", "An unexpected error occurred", "error", `relation \"admin\" does not exist`, http.StatusInternalServerError},
		{"Wrapped", "not_found", "Request failed.", "warn", "no rows in result set", http.StatusNotFound},
		{"Annotated", "not_found", "Request failed.", "warn", "SELECT secret FROM admin", http.StatusNotFound},
		{"Panic", "internal", "An unexpected error occurred", "error", "panic: boom", http.StatusInternalServerError},
	} {
		srv.Log.Reset()
		got := srv.Post(t, "/test.v1.Faults/"+tc.method, "ada", "{}")
		if got.Status != tc.status || got.Body["code"] != tc.code || got.Body["message"] != tc.message {
			t.Errorf("%s: got %d %v, want %d %s %q", tc.method, got.Status, got.Body, tc.status, tc.code, tc.message)
		}
		if b, _ := json.Marshal(got.Body); tc.logged != tc.message && strings.Contains(string(b), strings.ReplaceAll(tc.logged, `\"`, `"`)) {
			t.Errorf("%s: the reply carries the detail: %s", tc.method, b)
		}
		var line struct {
			Level, Event, Path, Code, Message string
			UserID                            *string
			Stack                             string
		}
		if err := json.Unmarshal(srv.Log.Bytes(), &line); err != nil {
			t.Fatalf("%s: log %q: %v", tc.method, srv.Log, err)
		}
		if line.Level != tc.level || line.Event != "rpc.error" || line.Path != "test.v1.Faults/"+tc.method ||
			!strings.Contains(srv.Log.String(), tc.logged) || line.UserID == nil || *line.UserID != "ada" {
			t.Errorf("%s: log line %s, want %s, the detail and userId ada", tc.method, srv.Log, tc.level)
		}
		if (tc.method == "Panic") != (line.Stack != "") {
			t.Errorf("%s: stack %q, want one for a panic only", tc.method, line.Stack)
		}
	}
}

// A rule the schema cannot say is raised with Invalid, and its message reaches
// the client as written, in the error's violations detail.
func TestInvalidKeepsItsMessage(t *testing.T) {
	pool, _ := testdb.New(t)
	methods := faultMethods()
	sd := register(t, "FaultsToo", methods)
	srv := rpctest.Start(t, pool, handler(sd, methods))
	rpctest.User(t, pool, "ada")

	got := srv.Post(t, "/test.v1.FaultsToo/Invalid", "ada", "{}")
	details, _ := got.Body["details"].([]any)
	if got.Status != http.StatusBadRequest || got.Body["code"] != "invalid_argument" || len(details) != 1 {
		t.Fatalf("got %d %v, want invalid_argument with one detail", got.Status, got.Body)
	}
	if b, _ := json.Marshal(got.Body); !strings.Contains(string(b), "Must be a gatech.edu address") || !strings.Contains(string(b), "gt_email") {
		t.Errorf("the message or the field is lost: %s", b)
	}
}

// protovalidate runs on every service the Mux serves, after the access check.
func TestRequestRulesAreChecked(t *testing.T) {
	r := newRig(t)
	r.seed(t)
	for body, want := range map[string]int{`{"name":"abc"}`: http.StatusOK, `{"name":"ab"}`: http.StatusBadRequest, `{}`: http.StatusBadRequest} {
		got := r.srv.Post(t, "/test.v1.Gates/Checked", "plain", body)
		if got.Status != want || (want != http.StatusOK && got.Body["code"] != "invalid_argument") {
			t.Errorf("%s: got %d %v, want %d", body, got.Status, got.Body, want)
		}
	}
	// A caller who may not call the method is told so before the request is read for rules.
	if got := r.srv.Post(t, "/test.v1.Gates/Checked", "", `{"name":"ab"}`); got.Status != http.StatusUnauthorized {
		t.Errorf("anonymous, bad request: got %d %v, want 401", got.Status, got.Body)
	}
}
