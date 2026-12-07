// Package rpctest serves services behind the real rpc.Mux for a test: the access
// interceptors, protovalidate and the error filter all run, as in the server.
// Who is calling comes from a header the test sets with As, not from a session
// row; internal/auth tests those. The roles are the rows in the test database.
package rpctest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/sites/backend/internal/auth"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc"
)

// callerHeader carries the id of the caller, for Authenticate to read.
const callerHeader = "x-test-caller"

// lockedWriter serializes writes, so calls that fail at the same moment do not
// race on the Log buffer.
type lockedWriter struct {
	mu sync.Mutex
	w  *bytes.Buffer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

// Server is a Mux behind an httptest server.
type Server struct {
	// URL is where a generated client points: the Mux's prefix included.
	URL string
	// InternalURL is the same for the ACCESS_INTERNAL services.
	InternalURL string
	// Log holds the rpc.error lines of the calls so far.
	Log *bytes.Buffer
}

// Start mounts each newHandler, a generated NewXServiceHandler call that applies
// the options it is given, on a Mux and serves it until the test ends. pool is
// the database the roles are read from, and may be nil for a service that no
// call asks a role of. The caller of a request is the user As names, with the
// email "<id>@gatech.edu".
func Start(t *testing.T, pool *pgxpool.Pool, newHandlers ...func(...connect.HandlerOption) (string, http.Handler)) *Server {
	t.Helper()
	log := &bytes.Buffer{}
	m := rpc.NewMux(rpc.Config{
		Log:   &lockedWriter{w: log},
		Store: auth.NewStore(pool),
		Authenticate: func(_ context.Context, h http.Header) (*auth.User, error) {
			id := h.Get(callerHeader)
			if id == "" {
				return nil, nil
			}
			return &auth.User{ID: id, Email: id + "@gatech.edu"}, nil
		},
	})
	for _, h := range newHandlers {
		if err := m.Register(h); err != nil {
			t.Fatal(err)
		}
	}
	srv := httptest.NewServer(m)
	t.Cleanup(srv.Close)
	return &Server{URL: srv.URL + rpc.Prefix, InternalURL: srv.URL + rpc.InternalPrefix, Log: log}
}

// As is the client option that sends a call as the user id. A client without it
// is anonymous.
func As(id string) connect.ClientOption {
	return connect.WithInterceptors(connect.UnaryInterceptorFunc(func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			req.Header().Set(callerHeader, id)
			return next(ctx, req)
		}
	}))
}

// Reply is what Post got back.
type Reply struct {
	Status int
	Body   map[string]any
}

// Post sends body, JSON text, to procedure (such as
// queryv1connect.UserServiceMeProcedure) as the user id, or anonymously when id
// is empty. It is for what a generated client cannot say: a field of the wrong
// type, or one the message does not have.
func (s *Server) Post(t *testing.T, procedure, id, body string) Reply {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, s.URL+procedure, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if id != "" {
		req.Header.Set(callerHeader, id)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	out := Reply{Status: res.StatusCode, Body: map[string]any{}}
	if err := json.NewDecoder(res.Body).Decode(&out.Body); err != nil {
		t.Fatalf("%s: decode reply: %v", procedure, err)
	}
	return out
}

// User inserts a user into pool and returns the id, which the email follows
// ("<id>@gatech.edu", as Start's callers have).
func User(t *testing.T, pool *pgxpool.Pool, id string) string {
	t.Helper()
	_, err := pool.Exec(t.Context(), `INSERT INTO "user" (id, email) VALUES ($1, $2)`, id, id+"@gatech.edu")
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// Admin gives the user id an active admin row with role (super_admin, admin,
// moderator, volunteer or bug_tester).
func Admin(t *testing.T, pool *pgxpool.Pool, id, role string) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), `INSERT INTO admin (user_id, role) VALUES ($1, $2)`, id, role); err != nil {
		t.Fatal(err)
	}
}

// Refused fails the test unless err is the Connect error with code and message.
func Refused(t *testing.T, what string, err error, code connect.Code, message string) {
	t.Helper()
	var ce *connect.Error
	if !errors.As(err, &ce) || ce.Code() != code || ce.Message() != message {
		t.Errorf("%s: got %v, want %s %q", what, err, code, message)
	}
}
