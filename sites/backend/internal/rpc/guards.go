package rpc

import (
	"cmp"
	"context"
	"fmt"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/DataScience-GT/query/sites/backend/internal/auth"
	"github.com/DataScience-GT/query/sites/backend/internal/cache"
	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/guard"
	"github.com/DataScience-GT/query/sites/backend/internal/ratelimit"
)

type guardsKey struct{}

// CacheFrom is the cache of the Mux that serves the call, for a handler to read
// through. It is nil when the Mux has none, and a nil Cache holds nothing, so a
// handler need not check.
func CacheFrom(ctx context.Context) *cache.Cache {
	g, _ := ctx.Value(guardsKey{}).(*guards)
	if g == nil {
		return nil
	}
	return g.cache
}

// EventsFrom is the security log of the Mux that serves the call, for a handler to
// record a refusal worth keeping. It is nil outside a Mux, and recording on nil
// drops the event.
func EventsFrom(ctx context.Context) *guard.Events {
	g, _ := ctx.Value(guardsKey{}).(*guards)
	if g == nil {
		return nil
	}
	return g.events
}

// SharedFrom is the limiter of the Mux that serves the call that holds across
// instances, for a handler of an abuse-prone method to spend tokens from. It is
// nil outside a Mux.
func SharedFrom(ctx context.Context) *ratelimit.Shared {
	g, _ := ctx.Value(guardsKey{}).(*guards)
	if g == nil {
		return nil
	}
	return g.shared
}

// guards holds the state of the guard interceptor. Each Mux has its own, so two
// servers in one process, as in tests, never share a bucket.
type guards struct {
	cache  *cache.Cache
	events *guard.Events
	bucket *ratelimit.Bucket
	flood  *ratelimit.Flood
	shared *ratelimit.Shared
}

func newGuards(cfg Config) *guards {
	g := &guards{cache: cfg.Cache, events: cfg.Events, bucket: ratelimit.NewBucket(nil)}
	// Its fallback bucket is its own: it and the public per-call bucket both key on the bare user id.
	g.shared = ratelimit.NewShared(cfg.Link, ratelimit.NewBucket(nil))
	g.flood = ratelimit.NewFlood(cfg.Flood, nil, func(key, details string) {
		g.events.Record(guard.Event{Type: guard.RateLimit, Identifier: key, Details: details})
	})
	return g
}

// intercept is what stands between a caller and the access check: a call is
// counted against its caller's limits, its input is capped and scrubbed, and a
// write that went through evicts the cache keys its method names. It runs after
// authenticate and before authorize, as the tRPC middleware did, so an
// anonymous call to a protected method is refused before it costs a token, and a
// caller without the role still pays one.
//
// A public method is checked in the order the TypeScript used, input first and
// then the limits. Every other method is checked limits first. An internal
// method has no caller to limit, and is not reachable by the browser.
func (g *guards) intercept() connect.UnaryInterceptorFunc {
	return func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			ctx = context.WithValue(ctx, guardsKey{}, g)
			md, ok := methodOf(req)
			if !ok {
				return nil, Refuse(connect.CodePermissionDenied, msgNoRule)
			}
			level := accessOf(md)
			if level == queryv1.Access_ACCESS_INTERNAL {
				return next(ctx, req)
			}
			c, err := callOf(ctx)
			if err != nil {
				return nil, err
			}
			who := who{caller: c.caller, ip: cmp.Or(req.Header().Get(auth.ClientIPHeader), "unknown")}
			read := isRead(md)
			kind := inputOf(md)
			msg, _ := req.Any().(proto.Message)

			if level == queryv1.Access_ACCESS_PUBLIC {
				if err := g.checkInput(who, kind, msg); err != nil {
					return nil, err
				}
				if err := g.limit(who, true, read); err != nil {
					return nil, err
				}
			} else {
				if err := g.limit(who, false, read); err != nil {
					return nil, err
				}
				if err := g.checkInput(who, kind, msg); err != nil {
					return nil, err
				}
			}

			res, err := next(ctx, req)
			switch {
			case err != nil && kind == queryv1.Input_INPUT_UPLOAD:
				g.events.Record(guard.Event{Type: guard.ValidationError, Identifier: cmp.Or(who.userID(), "unknown"), Details: "Upload Procedure failed"})
			case err == nil && !read:
				for _, pattern := range evictsOf(md) {
					g.cache.DeletePattern(pattern)
				}
			}
			return res, err
		}
	}
}

// who is the caller of a request, signed in or not.
type who struct {
	caller *Caller
	ip     string
}

func (w who) userID() string {
	if w.caller == nil {
		return ""
	}
	return w.caller.ID
}

func tooMany(retryAfter int) error {
	return Refuse(connect.CodeResourceExhausted, fmt.Sprintf("Too many requests. Please try again in %d seconds.", retryAfter))
}

// limit spends the call's tokens. A public method has the flood guard first,
// keyed on the signed-in user when there is one: at a 2000-person venue everyone
// shares one NAT address, so a bucket keyed on the address blocks the building.
// The prefixes keep the two namespaces apart.
func (g *guards) limit(w who, public, read bool) error {
	rate, label, id, event := ratelimit.Authenticated, "Authenticated", "auth-"+w.userID(), w.userID()
	if public {
		flood, name := "user:"+w.userID(), w.userID()
		if w.caller == nil {
			flood, name = "ip:"+w.ip, "ip-"+w.ip
		}
		if r := g.flood.Check(flood); !r.Allowed {
			return tooMany(r.RetryAfter)
		}
		rate, label, id, event = ratelimit.Public, "Public", name, name
	}
	cost, kind := rate.Mutation, "mutation"
	if read {
		cost, kind = rate.Query, "query"
	}
	r := g.bucket.Consume(id, rate.Limit, cost)
	if r.Allowed {
		return nil
	}
	g.events.Record(guard.Event{Type: guard.RateLimit, Identifier: event, Details: fmt.Sprintf("%s %s blocked, retry after %ds", label, kind, r.RetryAfter)})
	return tooMany(r.RetryAfter)
}

// checkInput refuses a request over the cap of its input kind, and one that
// holds dangerous markup, which is refused and never rewritten.
func (g *guards) checkInput(w who, kind queryv1.Input, msg proto.Message) error {
	in := guard.For(kind)
	if in.TooBig(msg) {
		g.events.Record(guard.Event{Type: guard.ValidationError, Identifier: cmp.Or(w.userID(), w.ip), Details: in.Event})
		return Refuse(connect.CodeResourceExhausted, string(in.TooLarge))
	}
	if in.Scrub {
		if err := guard.Scrub(msg); err != nil {
			return Refuse(connect.CodeInvalidArgument, err.Error())
		}
	}
	return nil
}

// inputOf reads the input option of a method.
func inputOf(md protoreflect.MethodDescriptor) queryv1.Input {
	in, _ := proto.GetExtension(md.Options(), queryv1.E_Input).(queryv1.Input)
	return in
}

// evictsOf reads the cache key patterns a write method evicts.
func evictsOf(md protoreflect.MethodDescriptor) []string {
	patterns, _ := proto.GetExtension(md.Options(), queryv1.E_Evicts).([]string)
	return patterns
}
