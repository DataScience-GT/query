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

	validate "buf.build/gen/go/bufbuild/protovalidate/protocolbuffers/go/buf/validate"
	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/dynamicpb"
	_ "google.golang.org/protobuf/types/known/emptypb" // registers google/protobuf/empty.proto for the test files
	"google.golang.org/protobuf/types/known/structpb"

	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/rpctest"
)

// method is one method of a test service. The generated services have only
// UserService so far, so the tests build the descriptors they need and register
// them for rpc.Mux.Register to find.
type method struct {
	name   string
	level  queryv1.Access
	read   bool // marked NO_SIDE_EFFECTS, as a tRPC query was
	stream bool
	input  string // the request message; Empty when not set
	run    func(ctx context.Context) (bool, error)
}

const (
	empty   = ".google.protobuf.Empty"
	checked = ".test.v1.Checked"
)

// register builds test.v1.<name> with methods, and returns its descriptor.
func register(t testing.TB, name string, methods []method) protoreflect.ServiceDescriptor {
	t.Helper()
	svc := &descriptorpb.ServiceDescriptorProto{Name: proto.String(name)}
	for _, m := range methods {
		md := &descriptorpb.MethodDescriptorProto{
			Name:            proto.String(m.name),
			InputType:       proto.String(cmpOr(m.input, empty)),
			OutputType:      proto.String(".google.protobuf.Struct"),
			ClientStreaming: proto.Bool(m.stream),
			Options:         &descriptorpb.MethodOptions{},
		}
		if m.level != queryv1.Access_ACCESS_UNSPECIFIED {
			proto.SetExtension(md.Options, queryv1.E_Access, m.level)
		}
		if m.read {
			md.Options.IdempotencyLevel = descriptorpb.MethodOptions_NO_SIDE_EFFECTS.Enum()
		}
		svc.Method = append(svc.Method, md)
	}
	var messages []*descriptorpb.DescriptorProto
	for _, m := range methods {
		if m.input == checked {
			messages = append(messages, checkedMessage())
		}
	}
	file := "test/v1/" + strings.ToLower(name) + ".proto"
	fd, err := protodesc.NewFile(&descriptorpb.FileDescriptorProto{
		Name:        proto.String(file),
		Package:     proto.String("test.v1"),
		Syntax:      proto.String("proto3"),
		Dependency:  []string{"google/protobuf/empty.proto", "google/protobuf/struct.proto"},
		MessageType: messages,
		Service:     []*descriptorpb.ServiceDescriptorProto{svc},
	}, protoregistry.GlobalFiles)
	if err == nil {
		err = protoregistry.GlobalFiles.RegisterFile(fd)
	}
	if err != nil {
		t.Fatal(err)
	}
	return fd.Services().Get(0)
}

// checkedMessage is `message Checked { string name = 1 [(buf.validate.field).string.min_len = 3]; }`.
func checkedMessage() *descriptorpb.DescriptorProto {
	rules := &descriptorpb.FieldOptions{}
	proto.SetExtension(rules, validate.E_Field, &validate.FieldRules{
		Type: &validate.FieldRules_String_{String_: &validate.StringRules{MinLen: proto.Uint64(3)}},
	})
	return &descriptorpb.DescriptorProto{
		Name: proto.String("Checked"),
		Field: []*descriptorpb.FieldDescriptorProto{{
			Name: proto.String("name"), Number: proto.Int32(1), JsonName: proto.String("name"),
			Type: descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(), Label: descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
			Options: rules,
		}},
	}
}

func cmpOr(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// handler is the generated NewXServiceHandler call for a test service: every
// method runs its method's run and answers with the result.
func handler(sd protoreflect.ServiceDescriptor, methods []method) func(...connect.HandlerOption) (string, http.Handler) {
	return func(opts ...connect.HandlerOption) (string, http.Handler) {
		inner := http.NewServeMux()
		root := "/" + string(sd.FullName()) + "/"
		for i, m := range methods {
			md := sd.Methods().Get(i)
			inner.Handle(root+m.name, connect.NewUnaryHandler(root+m.name,
				func(ctx context.Context, _ *connect.Request[dynamicpb.Message]) (*connect.Response[structpb.Struct], error) {
					ok := true
					if m.run != nil {
						var err error
						if ok, err = m.run(ctx); err != nil {
							return nil, err
						}
					}
					answer, err := structpb.NewStruct(map[string]any{"value": ok})
					return connect.NewResponse(answer), err
				},
				connect.WithSchema(md),
				connect.WithRequestInitializer(func(_ connect.Spec, msg any) error {
					dynamic, ok := msg.(*dynamicpb.Message)
					if !ok {
						return fmt.Errorf("unexpected message type %T", msg)
					}
					*dynamic = *dynamicpb.NewMessage(md.Input())
					return nil
				}),
				connect.WithHandlerOptions(opts...)))
		}
		return root, inner
	}
}

var (
	gatesOnce sync.Once
	gatesSD   protoreflect.ServiceDescriptor
	reached   sync.Map // method name to the caller its handler saw
)

// gateMethods is test.v1.Gates, one method per access level, each as a read
// and a write where the level tells them apart.
func gateMethods() []method {
	seen := func(name string) func(context.Context) (bool, error) {
		return func(ctx context.Context) (bool, error) {
			reached.Store(name, rpc.CallerFrom(ctx))
			return true, nil
		}
	}
	m := func(name string, level queryv1.Access, read bool) method {
		return method{name: name, level: level, read: read, run: seen(name)}
	}
	return []method{
		m("Public", queryv1.Access_ACCESS_PUBLIC, true),
		m("SignedIn", queryv1.Access_ACCESS_SIGNED_IN, true),
		m("ScannerRead", queryv1.Access_ACCESS_SCANNER, true),
		m("ScannerWrite", queryv1.Access_ACCESS_SCANNER, false),
		m("AdminRead", queryv1.Access_ACCESS_ADMIN, true),
		m("AdminWrite", queryv1.Access_ACCESS_ADMIN, false),
		m("SuperRead", queryv1.Access_ACCESS_SUPER_ADMIN, true),
		m("SuperWrite", queryv1.Access_ACCESS_SUPER_ADMIN, false),
		m("Leader", queryv1.Access_ACCESS_PROJECT_LEADER, false),
		{name: "NotBanned", level: queryv1.Access_ACCESS_SIGNED_IN, run: func(ctx context.Context) (bool, error) {
			return true, rpc.RequireNotBanned(ctx)
		}},
		{name: "Staff", level: queryv1.Access_ACCESS_PUBLIC, read: true, run: rpc.IsStaff},
		{name: "Checked", level: queryv1.Access_ACCESS_SIGNED_IN, input: checked},
	}
}

func gates(t testing.TB) (protoreflect.ServiceDescriptor, []method) {
	t.Helper()
	gatesOnce.Do(func() { gatesSD = register(t, "Gates", gateMethods()) })
	return gatesSD, gateMethods()
}

// rig is the real Mux on a fresh database with the Gates service.
type rig struct {
	pool *pgxpool.Pool
	srv  *rpctest.Server
}

func raw(t testing.TB, url, header, value string) (int, map[string]any) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, url, strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if header != "" {
		req.Header.Set(header, value)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	body := map[string]any{}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil && res.StatusCode != http.StatusNotFound {
		t.Fatalf("%s: decode reply: %v", url, err)
	}
	return res.StatusCode, body
}

func serve(t testing.TB, m *rpc.Mux, path string, h http.Header) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range h {
		req.Header[k] = v
	}
	rec := httptest.NewRecorder()
	m.ServeHTTP(rec, req)
	return rec
}
