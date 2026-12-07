// ports: none, new in the Go backend
package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc"
)

// rpcEngine is the server's engine with the services mounted on a pool that has
// not connected and never will: a call that gets as far as the database fails.
// An anonymous call is refused before that.
func rpcEngine(t *testing.T) *gin.Engine {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), "postgres://nobody@127.0.0.1:1/none")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	engine := newEngine(nil)
	if _, err := mountRPC(engine, pool); err != nil {
		t.Fatal(err)
	}
	return engine
}

// eachMethod calls fn with "/<service>/<method>" and the access level of every
// method of every service in the contract.
func eachMethod(t *testing.T, fn func(method string, level queryv1.Access)) {
	t.Helper()
	calls := 0
	protoregistry.GlobalFiles.RangeFiles(func(fd protoreflect.FileDescriptor) bool {
		// The registry holds every proto a dependency links in, such as the Cloud
		// Storage client's, and those are not this contract.
		if fd.Package() != "query.v1" {
			return true
		}
		for i := range fd.Services().Len() {
			sd := fd.Services().Get(i)
			for j := range sd.Methods().Len() {
				calls++
				md := sd.Methods().Get(j)
				level, _ := proto.GetExtension(md.Options(), queryv1.E_Access).(queryv1.Access)
				fn("/"+string(sd.FullName())+"/"+string(md.Name()), level)
			}
		}
		return true
	})
	if calls == 0 {
		t.Fatal("no service in the registry")
	}
}

func post(t *testing.T, h http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// Every method of every service in the contract, called with no session, is
// refused under /rpc by the access check and is not served anywhere else. A
// service mounted without the Mux's options, mounted outside the Mux, or left
// unmounted fails here, and so does a method added to the contract with no
// service behind it. A public method is served, and an internal one is served
// on /internal only.
func TestEveryMethodRefusesAnonymous(t *testing.T) {
	engine := rpcEngine(t)
	eachMethod(t, func(method string, level queryv1.Access) {
		switch level {
		case queryv1.Access_ACCESS_PUBLIC:
			// A method may answer not_found about what it was asked for, which is a
			// 404 too; only the router's own 404 says nothing serves the path.
			if rec := post(t, engine, rpc.Prefix+method); rec.Code == http.StatusNotFound && !strings.Contains(rec.Body.String(), `"not_found"`) {
				t.Errorf("%s%s is public and not served", rpc.Prefix, method)
			}
		case queryv1.Access_ACCESS_INTERNAL:
			if rec := post(t, engine, rpc.InternalPrefix+method); rec.Code == http.StatusNotFound {
				t.Errorf("%s%s is internal and not served", rpc.InternalPrefix, method)
			}
			if rec := post(t, engine, rpc.Prefix+method); rec.Code != http.StatusNotFound {
				t.Errorf("%s%s: got %d, want 404: an internal method is served on /rpc", rpc.Prefix, method, rec.Code)
			}
		default:
			rec := post(t, engine, rpc.Prefix+method)
			if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), `"unauthenticated"`) || !strings.Contains(rec.Body.String(), "Not authenticated") {
				t.Errorf("%s%s: got %d %s, want 401 unauthenticated from the access check", rpc.Prefix, method, rec.Code, rec.Body)
			}
			for _, prefix := range []string{"", rpc.InternalPrefix} {
				if rec := post(t, engine, prefix+method); rec.Code != http.StatusNotFound {
					t.Errorf("%s%s: got %d, want 404: a service is mounted outside /rpc", prefix, method, rec.Code)
				}
			}
		}
	})
}

// Without a database nothing is served, so a deploy that forgot DATABASE_URL
// looks broken and not empty.
func TestRPCWithoutADatabaseRefusesEveryMethod(t *testing.T) {
	engine := newEngine(nil)
	if _, err := mountRPC(engine, nil); err != nil {
		t.Fatal(err)
	}
	eachMethod(t, func(method string, level queryv1.Access) {
		prefix := rpc.Prefix
		if level == queryv1.Access_ACCESS_INTERNAL {
			prefix = rpc.InternalPrefix
		}
		if rec := post(t, engine, prefix+method); !strings.Contains(rec.Body.String(), "Service unavailable. Try again later.") {
			t.Errorf("%s%s: got %d %s, want the service unavailable refusal", prefix, method, rec.Code, rec.Body)
		}
	})
}

// A path that needs cleaning is 404 whatever it would reach. Gin routes on the
// path as sent, so without plainPath these would reach the handlers under /rpc,
// and the Next proxy forwards the path a browser chose.
func TestEngineRefusesPathsThatNeedCleaning(t *testing.T) {
	engine := rpcEngine(t)
	for _, path := range []string{
		"/rpc/../healthz", "/rpc/%2e%2e/healthz", "/rpc/%2E%2E/healthz", "/rpc/.%2e/healthz",
		"/rpc/./query.v1.UserService/Me", "/rpc/%2e/query.v1.UserService/Me",
		"/rpc%2Fquery.v1.UserService%2FMe", "/rpc%2fquery.v1.UserService/Me", "/rpc/query.v1.UserService%2FMe",
		"/rpc/../internal/query.v1.UserService/Me", "/internal%2Fquery.v1.UserService%2FMe",
		"//healthz", "/healthz//", "/./healthz", "/a/../healthz", "/rpc//query.v1.UserService/Me", "/rpc/query.v1.UserService//Me",
	} {
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			req := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader("{}"))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			engine.ServeHTTP(rec, req)
			if rec.Code != http.StatusNotFound || rec.Header().Get("Location") != "" {
				t.Errorf("%s %s: %d (Location %q), want 404", method, path, rec.Code, rec.Header().Get("Location"))
			}
		}
	}
	// The same paths without the oddity are served: the check is on the path and nothing else.
	if rec := serve(t, nil, http.MethodGet, "/healthz"); rec.Code != http.StatusOK {
		t.Errorf("GET /healthz: %d, want 200", rec.Code)
	}
	if rec := post(t, engine, "/rpc/query.v1.UserService/Me"); rec.Code != http.StatusUnauthorized {
		t.Errorf("POST /rpc/query.v1.UserService/Me: %d, want 401", rec.Code)
	}
}
