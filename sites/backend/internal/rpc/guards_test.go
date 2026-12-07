// ports: none, new in the Go backend (trpc.ts ran these middleware with no test of their own; the cases they guard are ported in internal/guard, internal/ratelimit and internal/cache)
package rpc_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"
	_ "google.golang.org/protobuf/types/known/structpb" // registers struct.proto for the test file

	"github.com/DataScience-GT/query/sites/backend/internal/auth"
	"github.com/DataScience-GT/query/sites/backend/internal/cache"
	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/guard"
	"github.com/DataScience-GT/query/sites/backend/internal/ratelimit"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/rpctest"
	"github.com/DataScience-GT/query/sites/backend/internal/testdb"
)

// guardedMethods is test.v1.Guarded: every method takes a Probe, `message Probe
// { string text = 1; repeated string items = 2; }`.
type guarded struct {
	name   string
	level  queryv1.Access
	read   bool
	input  queryv1.Input
	evicts []string
	run    func(ctx context.Context) (bool, error)
}

var (
	guardedOnce sync.Once
	guardedSDs  [2]protoreflect.ServiceDescriptor // Guarded, and GuardedInside for the internal method
	errBoom     = connect.NewError(connect.CodeInternal, fmt.Errorf("boom"))
)

// insideMethods is test.v1.GuardedInside: a service may not mix internal methods with others.
func insideMethods() []guarded {
	return []guarded{{name: "Inside", level: queryv1.Access_ACCESS_INTERNAL}}
}

func guardedMethods() []guarded {
	return []guarded{
		{name: "PublicRead", level: queryv1.Access_ACCESS_PUBLIC, read: true},
		{name: "PublicWrite", level: queryv1.Access_ACCESS_PUBLIC},
		{name: "PublicShared", level: queryv1.Access_ACCESS_PUBLIC, read: true, run: func(ctx context.Context) (bool, error) {
			return rpc.SharedFrom(ctx).Consume(ctx, rpc.CallerFrom(ctx).ID, ratelimit.TenPerHour, 1).Allowed, nil
		}},
		{name: "Read", level: queryv1.Access_ACCESS_SIGNED_IN, read: true, evicts: []string{"never:*"}},
		{name: "Write", level: queryv1.Access_ACCESS_SIGNED_IN, evicts: []string{"hackathon:*:participants", "events:list*", "exact:key"}},
		{name: "WriteNothing", level: queryv1.Access_ACCESS_SIGNED_IN, evicts: nil},
		{name: "Fails", level: queryv1.Access_ACCESS_SIGNED_IN, evicts: []string{"hackathon:*"}, run: func(context.Context) (bool, error) { return false, errBoom }},
		{name: "Upload", level: queryv1.Access_ACCESS_SIGNED_IN, input: queryv1.Input_INPUT_UPLOAD},
		{name: "UploadFails", level: queryv1.Access_ACCESS_SIGNED_IN, input: queryv1.Input_INPUT_UPLOAD, run: func(context.Context) (bool, error) { return false, errBoom }},
		{name: "TextUpload", level: queryv1.Access_ACCESS_SIGNED_IN, input: queryv1.Input_INPUT_TEXT_UPLOAD},
		{name: "Admin", level: queryv1.Access_ACCESS_ADMIN},
		{name: "Plumbing", level: queryv1.Access_ACCESS_SIGNED_IN, read: true, run: func(ctx context.Context) (bool, error) {
			return rpc.CacheFrom(ctx) != nil && rpc.SharedFrom(ctx) != nil, nil
		}},
	}
}

func guardedServices(t testing.TB) (sds [2]protoreflect.ServiceDescriptor, methods [2][]method) {
	t.Helper()
	guardedOnce.Do(func() {
		field := func(name string, n int32, label descriptorpb.FieldDescriptorProto_Label) *descriptorpb.FieldDescriptorProto {
			return &descriptorpb.FieldDescriptorProto{Name: proto.String(name), Number: proto.Int32(n), JsonName: proto.String(name), Label: label.Enum(), Type: descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum()}
		}
		service := func(name string, list []guarded) *descriptorpb.ServiceDescriptorProto {
			svc := &descriptorpb.ServiceDescriptorProto{Name: proto.String(name)}
			for _, m := range list {
				opts := &descriptorpb.MethodOptions{}
				proto.SetExtension(opts, queryv1.E_Access, m.level)
				if m.input != queryv1.Input_INPUT_UNSPECIFIED {
					proto.SetExtension(opts, queryv1.E_Input, m.input)
				}
				if m.evicts != nil {
					proto.SetExtension(opts, queryv1.E_Evicts, m.evicts)
				}
				if m.read {
					opts.IdempotencyLevel = descriptorpb.MethodOptions_NO_SIDE_EFFECTS.Enum()
				}
				svc.Method = append(svc.Method, &descriptorpb.MethodDescriptorProto{
					Name: proto.String(m.name), InputType: proto.String(".test.v1.Probe"), OutputType: proto.String(".google.protobuf.Struct"), Options: opts,
				})
			}
			return svc
		}
		fd, err := protodesc.NewFile(&descriptorpb.FileDescriptorProto{
			Name: proto.String("test/v1/guarded.proto"), Package: proto.String("test.v1"), Syntax: proto.String("proto3"),
			Dependency: []string{"google/protobuf/struct.proto"},
			MessageType: []*descriptorpb.DescriptorProto{{Name: proto.String("Probe"), Field: []*descriptorpb.FieldDescriptorProto{
				field("text", 1, descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL), field("items", 2, descriptorpb.FieldDescriptorProto_LABEL_REPEATED),
			}}},
			Service: []*descriptorpb.ServiceDescriptorProto{service("Guarded", guardedMethods()), service("GuardedInside", insideMethods())},
		}, protoregistry.GlobalFiles)
		if err == nil {
			err = protoregistry.GlobalFiles.RegisterFile(fd)
		}
		if err != nil {
			t.Fatal(err)
		}
		guardedSDs = [2]protoreflect.ServiceDescriptor{fd.Services().Get(0), fd.Services().Get(1)}
	})
	for i, list := range [][]guarded{guardedMethods(), insideMethods()} {
		for _, m := range list {
			methods[i] = append(methods[i], method{name: m.name, run: m.run})
		}
	}
	return guardedSDs, methods
}

// sink collects the events the guards record.
type sink struct {
	mu     sync.Mutex
	events []guard.Event
}

func (s *sink) Store(_ context.Context, batch []guard.Event) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, batch...)
	return nil
}

func (s *sink) all() []guard.Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]guard.Event(nil), s.events...)
}

// server is the Guarded service behind a Mux with a cache and an event sink. Who
// calls comes from the x-test-caller header, as in rpctest.
type server struct {
	t        *testing.T
	pool     *pgxpool.Pool
	url      string
	internal string
	cache    *cache.Cache
	events   *guard.Events
	sink     *sink
}

func newServer(t *testing.T, flood ratelimit.FloodConfig) *server {
	t.Helper()
	pool, _ := testdb.New(t)
	s := &server{t: t, pool: pool, cache: cache.New(cache.Options{}), sink: &sink{}}
	s.events = guard.NewEvents(s.sink)
	m := rpc.NewMux(rpc.Config{
		Store: auth.NewStore(pool), Cache: s.cache, Events: s.events, Flood: flood,
		Authenticate: func(_ context.Context, h http.Header) (*auth.User, error) {
			if id := h.Get("x-test-caller"); id != "" {
				return &auth.User{ID: id, Email: id + "@gatech.edu"}, nil
			}
			return nil, nil
		},
	})
	sds, methods := guardedServices(t)
	for i := range sds {
		if err := m.Register(handler(sds[i], methods[i])); err != nil {
			t.Fatal(err)
		}
	}
	srv := httptest.NewServer(m)
	t.Cleanup(srv.Close)
	s.url = srv.URL + rpc.Prefix + "/test.v1.Guarded/"
	s.internal = srv.URL + rpc.InternalPrefix + "/test.v1.GuardedInside/"
	return s
}

type reply struct {
	status int
	body   map[string]any
}

// post calls method with a JSON body as caller, or anonymously when caller is
// empty. headers are name, value pairs.
func (s *server) post(method, caller, body string, headers ...string) reply {
	s.t.Helper()
	return s.postTo(s.url+method, caller, body, headers...)
}

func (s *server) postTo(url, caller, body string, headers ...string) reply {
	s.t.Helper()
	req, err := http.NewRequestWithContext(s.t.Context(), http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		s.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if caller != "" {
		req.Header.Set("x-test-caller", caller)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		s.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	out := reply{status: res.StatusCode, body: map[string]any{}}
	_ = json.NewDecoder(res.Body).Decode(&out.body)
	return out
}

func probe(text string) string {
	b, _ := json.Marshal(map[string]string{"text": text})
	return string(b)
}

func (r reply) refused(code, message string) bool {
	return r.body["code"] == code && r.body["message"] == message
}

func TestInputIsScrubbedOnPublicAndSignedInMethods(t *testing.T) {
	s := newServer(t, ratelimit.FloodConfig{})
	const refusal = "Invalid input: HTML and script content are not allowed"
	for _, method := range []string{"PublicRead", "PublicWrite", "Read", "Write"} {
		caller := ""
		if method == "Read" || method == "Write" {
			caller = "ada"
		}
		if got := s.post(method, caller, probe(`<script>alert("xss")</script>`)); !got.refused("invalid_argument", refusal) || got.status != http.StatusBadRequest {
			t.Errorf("%s: got %d %v, want invalid_argument %q", method, got.status, got.body, refusal)
		}
		if got := s.post(method, caller, probe("picks the class where loss<threshold, then retrains vector<int>")); got.status != http.StatusOK {
			t.Errorf("%s with prose: got %d %v", method, got.status, got.body)
		}
	}
	items := `{"items":["fine","onerror=x", "<img src=x onerror=alert(1)>"]}`
	if got := s.post("Read", "ada", items); !got.refused("invalid_argument", refusal) {
		t.Errorf("a list item: got %v", got.body)
	}
}

func TestInputIsCappedByItsKind(t *testing.T) {
	s := newServer(t, ratelimit.FloodConfig{})
	big := func(n int) string { return probe(strings.Repeat("a", n)) }
	for name, tc := range map[string]struct {
		method  string
		bytes   int
		code    string
		message string
	}{
		"a default request over 100 KiB": {"Read", 101 << 10, "resource_exhausted", "Request payload is too large"},
		"an upload over 2 MiB":           {"Upload", 2<<20 + 1, "resource_exhausted", "Image payload is too large (>2MB)"},
		"a text file over 12 MiB":        {"TextUpload", 12<<20 + 1, "resource_exhausted", "That file is too large to upload. The limit is 10 MB."},
	} {
		got := s.post(tc.method, "ada", big(tc.bytes))
		if !got.refused(tc.code, tc.message) || got.status != http.StatusTooManyRequests {
			t.Errorf("%s: got %d %v", name, got.status, got.body)
		}
	}
	// Under the cap, and an upload is not scrubbed: a file that quotes an <img> is not refused.
	for name, tc := range map[string]struct{ method, body string }{
		"a default request just under 100 KiB": {"Read", big(100<<10 - 100)},
		"an upload of a megabyte":              {"Upload", big(1 << 20)},
		"an upload that quotes markup":         {"Upload", probe(`<img src=x onerror=alert(1)> and javascript:alert(1)`)},
		"a text file that quotes markup":       {"TextUpload", probe(strings.Repeat(`See <script>alert(1)</script> at javascript:void(0). `, 100000))},
	} {
		if got := s.post(tc.method, "ada", tc.body); got.status != http.StatusOK {
			t.Errorf("%s: got %d %v", name, got.status, got.body)
		}
	}
	// The size refusal is logged against the caller, and an address for an anonymous one.
	s.post("PublicRead", "", big(101<<10), auth.ClientIPHeader, "203.0.113.9")
	s.events.Flush(t.Context())
	var seen []string
	for _, ev := range s.sink.all() {
		seen = append(seen, string(ev.Type)+" "+ev.Identifier+" "+ev.Details)
	}
	for _, want := range []string{"validation_error ada Request payload too large", "validation_error ada Upload payload too large (max 2MB)", "validation_error ada Text upload too large (max 12MB)", "validation_error 203.0.113.9 Request payload too large"} {
		if !contains(seen, want) {
			t.Errorf("no event %q in %q", want, seen)
		}
	}
}

func contains(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

// drain calls method until a call is refused, and returns how many went through,
// the refusal, and how long it took, which is what the bucket refilled over.
func (s *server) drain(method, caller string, headers ...string) (allowed int, refused reply, took time.Duration) {
	s.t.Helper()
	start := time.Now()
	for range 2000 {
		got := s.post(method, caller, "{}", headers...)
		if got.status != http.StatusOK {
			return allowed, got, time.Since(start)
		}
		allowed++
	}
	s.t.Fatal("no call was refused")
	return
}

// within reports whether allowed calls of cost tokens fit a bucket of max that
// refills at refill a second over took: it is full at the start, and the call
// that found fewer than cost tokens left was refused.
func within(allowed, cost int, max, refill float64, took time.Duration) bool {
	spent := float64(allowed * cost)
	budget := max + refill*took.Seconds()
	return spent <= budget && spent > budget-float64(2*cost)-refill*0.05
}

// A signed-in caller has a bucket of 300 and a read costs 1: a loop of reads is
// refused soon after the 300th, with the TypeScript's words and the first
// backoff, and a write costs 2.
func TestSignedInCallersAreRateLimitedPerUser(t *testing.T) {
	s := newServer(t, ratelimit.FloodConfig{})
	allowed, refused, took := s.drain("Read", "ada")
	if !within(allowed, 1, 300, 5, took) {
		t.Errorf("%d reads allowed in %v from a bucket of 300", allowed, took)
	}
	if !refused.refused("resource_exhausted", "Too many requests. Please try again in 1 seconds.") || refused.status != http.StatusTooManyRequests {
		t.Errorf("got %d %v", refused.status, refused.body)
	}
	if got := s.post("Read", "grace", "{}"); got.status != http.StatusOK {
		t.Errorf("another user: got %d %v", got.status, got.body)
	}
	// ada paid for the refused call too, and stays blocked for the backoff.
	if got := s.post("Write", "ada", "{}"); got.status != http.StatusTooManyRequests {
		t.Errorf("a write while blocked: got %d %v", got.status, got.body)
	}
	s.events.Flush(t.Context())
	found := false
	for _, ev := range s.sink.all() {
		found = found || (ev.Type == guard.RateLimit && ev.Identifier == "ada" && strings.HasPrefix(ev.Details, "Authenticated query blocked, retry after 1s"))
	}
	if !found {
		t.Errorf("no rate limit event for ada: %v", s.sink.all())
	}

	allowed, _, took = s.drain("WriteNothing", "hopper")
	if !within(allowed, 2, 300, 5, took) {
		t.Errorf("%d writes allowed in %v from a bucket of 300, at 2 each", allowed, took)
	}
}

// Public methods have the flood guard, keyed on the signed-in user when there is
// one and on the address when there is not, so a venue behind one NAT does not
// block itself.
func TestPublicCallersAreFloodGuardedPerUserOrAddress(t *testing.T) {
	s := newServer(t, ratelimit.FloodConfig{})
	ip := func(a string) []string { return []string{auth.ClientIPHeader, a} }
	for i := range 100 {
		if got := s.post("PublicRead", "", "{}", ip("203.0.113.1")...); got.status != http.StatusOK {
			t.Fatalf("anonymous call %d: %d %v", i+1, got.status, got.body)
		}
	}
	if got := s.post("PublicRead", "", "{}", ip("203.0.113.1")...); !got.refused("resource_exhausted", "Too many requests. Please try again in 300 seconds.") {
		t.Errorf("the 101st call in a burst: got %d %v", got.status, got.body)
	}
	// Another address, and a user on the blocked address, are not blocked.
	if got := s.post("PublicRead", "", "{}", ip("203.0.113.2")...); got.status != http.StatusOK {
		t.Errorf("another address: %d %v", got.status, got.body)
	}
	if got := s.post("PublicRead", "ada", "{}", ip("203.0.113.1")...); got.status != http.StatusOK {
		t.Errorf("a user behind the blocked address: %d %v", got.status, got.body)
	}
	// A signed-in method has no flood guard, only the bucket.
	for range 120 {
		if got := s.post("Read", "grace", "{}", ip("203.0.113.1")...); got.status != http.StatusOK {
			t.Fatalf("a signed-in method was flood guarded: %d %v", got.status, got.body)
		}
	}
	s.events.Flush(t.Context())
	found := false
	for _, ev := range s.sink.all() {
		found = found || (ev.Type == guard.RateLimit && ev.Identifier == "ip:203.0.113.1" && strings.HasPrefix(ev.Details, "Burst attack detected"))
	}
	if !found {
		t.Errorf("no flood event: %v", s.sink.all())
	}
}

// The public bucket is 1000 and a write costs 3.
func TestAPublicWriteCostsThreeTokens(t *testing.T) {
	s := newServer(t, ratelimit.FloodConfig{Burst: 1_000_000, MaxPerMinute: 1_000_000})
	allowed, _, took := s.drain("PublicWrite", "", auth.ClientIPHeader, "203.0.113.5")
	if !within(allowed, 3, 1000, 50, took) {
		t.Errorf("%d public writes allowed in %v from a bucket of 1000, at 3 each", allowed, took)
	}
}

// A write that went through evicts what its method names, and nothing else.
func TestAWriteEvictsTheCacheKeysItNames(t *testing.T) {
	s := newServer(t, ratelimit.FloodConfig{})
	seed := func() {
		for _, k := range []string{"hackathon:1:participants", "hackathon:1:teams", "events:list:public", "events:my:u1", "exact:key", "never:x"} {
			s.cache.Set(k, 1, time.Minute)
		}
	}
	has := func(k string) bool { _, ok := cache.Get[int](s.cache, k); return ok }

	seed()
	s.post("Read", "ada", "{}")
	for _, k := range []string{"hackathon:1:participants", "never:x"} {
		if !has(k) {
			t.Errorf("a read evicted %s", k)
		}
	}
	s.post("Write", "ada", "{}")
	for _, k := range []string{"hackathon:1:participants", "events:list:public", "exact:key"} {
		if has(k) {
			t.Errorf("a write kept %s", k)
		}
	}
	for _, k := range []string{"hackathon:1:teams", "events:my:u1", "never:x"} {
		if !has(k) {
			t.Errorf("a write evicted %s, which it does not name", k)
		}
	}
	// An empty list evicts nothing, which is how a write says it touches no cached read.
	seed()
	s.post("WriteNothing", "ada", "{}")
	if !has("hackathon:1:participants") || !has("exact:key") {
		t.Error("a write that names nothing evicted something")
	}
	// A failed write evicts nothing, and neither does one that was refused.
	s.post("Fails", "ada", "{}")
	s.post("Write", "", "{}")
	s.post("Admin", "ada", "{}")
	if !has("hackathon:1:participants") || !has("exact:key") {
		t.Error("a write that failed evicted something")
	}
}

func TestAFailedUploadIsRecorded(t *testing.T) {
	s := newServer(t, ratelimit.FloodConfig{})
	if got := s.post("UploadFails", "ada", "{}"); got.status != http.StatusInternalServerError {
		t.Fatalf("got %d %v", got.status, got.body)
	}
	s.post("Upload", "ada", "{}")
	s.events.Flush(t.Context())
	failed := 0
	for _, ev := range s.sink.all() {
		if ev.Type == guard.ValidationError && ev.Identifier == "ada" && ev.Details == "Upload Procedure failed" {
			failed++
		}
	}
	if failed != 1 {
		t.Errorf("%d upload failures recorded, want 1: %v", failed, s.sink.all())
	}
}

// An internal method has no caller to limit and no input from a browser to scrub.
func TestInternalMethodsAreNotGuarded(t *testing.T) {
	s := newServer(t, ratelimit.FloodConfig{})
	for range 400 {
		if got := s.postTo(s.internal+"Inside", "", probe("<script>"), auth.ClientIPHeader, "203.0.113.7"); got.status != http.StatusOK {
			t.Fatalf("got %d %v", got.status, got.body)
		}
	}
}

// An anonymous call to a signed-in method is refused before it costs a token.
func TestAnAnonymousCallIsRefusedBeforeTheGuards(t *testing.T) {
	s := newServer(t, ratelimit.FloodConfig{})
	got := s.post("Read", "", probe("<script>"))
	if !got.refused("unauthenticated", "Not authenticated") {
		t.Errorf("got %d %v", got.status, got.body)
	}
}

func TestHandlersReachTheCacheAndTheSharedLimiter(t *testing.T) {
	s := newServer(t, ratelimit.FloodConfig{})
	if got := s.post("Plumbing", "ada", "{}"); got.body["value"] != true {
		t.Errorf("got %v", got.body)
	}
}

// The shared limiter's in-memory fallback and the public per-call bucket both key on the
// bare user id. They must not share a record, or public calls refill a ten-an-hour limit.
func TestPublicCallsDoNotRefillTheSharedLimit(t *testing.T) {
	s := newServer(t, ratelimit.FloodConfig{})
	for i := 1; i <= 11; i++ {
		got := s.post("PublicShared", "ada", "{}")
		if want := i <= 10; got.body["value"] != want {
			t.Fatalf("call %d: got %d %v, want allowed=%v", i, got.status, got.body, want)
		}
	}
}

// With a cache, the roles a Mux reads are kept for a while and forgotten on request.
func TestRolesAreKeptInTheCacheUntilForgotten(t *testing.T) {
	s := newServer(t, ratelimit.FloodConfig{})
	rpctest.User(t, s.pool, "boss")
	rpctest.Admin(t, s.pool, "boss", "admin")
	if got := s.post("Admin", "boss", "{}"); got.status != http.StatusOK {
		t.Fatalf("before: %d %v", got.status, got.body)
	}
	if _, err := s.pool.Exec(t.Context(), `UPDATE admin SET is_active = false WHERE user_id = 'boss'`); err != nil {
		t.Fatal(err)
	}
	if got := s.post("Admin", "boss", "{}"); got.status != http.StatusOK {
		t.Errorf("the demotion showed before the cached row lapsed: %d %v", got.status, got.body)
	}
	auth.ForgetAdmin(s.cache, "boss")
	if got := s.post("Admin", "boss", "{}"); !got.refused("permission_denied", "Admin access required") {
		t.Errorf("after forgetting: %d %v", got.status, got.body)
	}
}
