// Package rpc serves the Connect services. A Mux hands every handler the same
// interceptors and refuses a service whose methods are not all guarded, so a
// method cannot be reached without passing the access check.
package rpc

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"connectrpc.com/connect"
	"connectrpc.com/validate"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	"github.com/DataScience-GT/query/sites/backend/internal/auth"
	"github.com/DataScience-GT/query/sites/backend/internal/cache"
	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/guard"
	"github.com/DataScience-GT/query/sites/backend/internal/metrics"
	"github.com/DataScience-GT/query/sites/backend/internal/ratelimit"
	"github.com/DataScience-GT/query/sites/backend/internal/upstash"
)

const (
	// Prefix is where the services the browser may call sit. The Next proxy
	// forwards to this prefix and no other.
	Prefix = "/rpc"
	// InternalPrefix is where the ACCESS_INTERNAL services sit, which only the
	// Next server calls.
	InternalPrefix = "/internal"
)

// maxReadBytes caps a request body. The Next proxy refuses bodies over 13 MiB
// first, and the largest method input (an uploaded text file) is 12 MiB.
const maxReadBytes = 13 << 20

// Config wires a Mux to the rest of the server.
type Config struct {
	// Store reads sessions and roles. Nil means no database is configured, and
	// every call is refused with "Service unavailable. Try again later."
	Store *auth.Store
	// Authenticate resolves the caller. Nil reads the session header with Store.
	Authenticate Authenticate
	// Log receives one JSON line per failed call.
	Log io.Writer
	// Sample receives the duration of every call, and whether it ended in a server
	// error, for the status page. Nil drops it.
	Sample func(d time.Duration, serverError bool)
	// Cache holds the roles Store reads and what handlers keep (see CacheFrom),
	// and is where a write method evicts. Nil caches nothing.
	Cache *cache.Cache
	// Link is the shared Redis, for the limiter that holds across instances
	// (SharedFrom). Nil is Redis off.
	Link *upstash.Link
	// Events receives the security events of the guards. Nil drops them.
	Events *guard.Events
	// Flood tunes the flood guard of public methods. The zero value is the default.
	Flood ratelimit.FloodConfig
}

// Mux routes Connect requests to the registered services.
type Mux struct {
	mux  *http.ServeMux
	opts []connect.HandlerOption
}

// NewMux returns an empty Mux. The interceptors run in this order, outermost
// first: metrics, failures, authenticate, authorize, then protovalidate. The tRPC
// middleware ran in the same order, and the guards sit between authenticate and
// authorize as they sat between isAuthed and the role check.
func NewMux(cfg Config) *Mux {
	store := cfg.Store.WithCache(cfg.Cache)
	return &Mux{
		mux: http.NewServeMux(),
		opts: []connect.HandlerOption{
			connect.WithReadMaxBytes(maxReadBytes),
			// No request compression. The cap above applies to the inflated
			// bytes, but connect-go inflates the rest of an oversized body
			// into io.Discard to report its size: a small gzip body would
			// cost gigabytes of CPU before any interceptor runs.
			connect.WithCompression("gzip", nil, nil),
			connect.WithInterceptors(
				// Outside failures, to see the error the client sees.
				metrics.Interceptor(cfg.Sample),
				failures(cfg.Log),
				authenticate(store, cfg.Authenticate),
				newGuards(cfg).intercept(),
				authorize(),
				validate.NewInterceptor(),
			),
		},
	}
}

// Register mounts one service. newHandler is a generated NewXServiceHandler call
// that applies the options it is given. A closure that drops them mounts an
// unguarded service, which Register cannot see; TestEveryMethodRefusesAnonymous
// in cmd/server catches it. Register fails when any method of the service has no
// access option or is streaming, so the server never starts with an unguarded
// one. A service whose methods are ACCESS_INTERNAL is mounted under
// InternalPrefix, and every other under Prefix. A service may not mix the two.
func (m *Mux) Register(newHandler func(...connect.HandlerOption) (string, http.Handler)) error {
	path, h := newHandler(m.opts...)
	name := protoreflect.FullName(strings.Trim(path, "/"))
	d, err := protoregistry.GlobalFiles.FindDescriptorByName(name)
	if err != nil {
		return fmt.Errorf("rpc: service %s: %w", name, err)
	}
	sd, ok := d.(protoreflect.ServiceDescriptor)
	if !ok {
		return fmt.Errorf("rpc: %s is not a service", name)
	}
	prefix, err := mountOf(sd)
	if err != nil {
		return err
	}
	m.mux.Handle(prefix+path, http.StripPrefix(prefix, h))
	return nil
}

// ServeHTTP routes a request to the service it names.
func (m *Mux) ServeHTTP(w http.ResponseWriter, r *http.Request) { m.mux.ServeHTTP(w, r) }

// mountOf is where sd belongs, or why it belongs nowhere: a method with no
// access option, a streaming method (the interceptors only wrap unary calls) or
// a mix of internal and other methods.
func mountOf(sd protoreflect.ServiceDescriptor) (string, error) {
	var errs []error
	var internal, other int
	for i := range sd.Methods().Len() {
		md := sd.Methods().Get(i)
		switch {
		case md.IsStreamingClient() || md.IsStreamingServer():
			errs = append(errs, fmt.Errorf("rpc: %s is streaming; only unary methods are guarded", md.FullName()))
		case accessOf(md) == queryv1.Access_ACCESS_UNSPECIFIED:
			errs = append(errs, fmt.Errorf("rpc: %s has no access option", md.FullName()))
		case accessOf(md) == queryv1.Access_ACCESS_INTERNAL:
			internal++
		default:
			other++
		}
	}
	if internal > 0 && other > 0 {
		errs = append(errs, fmt.Errorf("rpc: %s mixes ACCESS_INTERNAL methods with others", sd.FullName()))
	}
	if err := errors.Join(errs...); err != nil {
		return "", err
	}
	if internal > 0 {
		return InternalPrefix, nil
	}
	return Prefix, nil
}
