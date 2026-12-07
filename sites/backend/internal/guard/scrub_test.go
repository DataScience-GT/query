// ports: packages/api/src/.internal-tests/security.test.ts (1. executable markup, 2. object shape, 3. complexity limits, 6. payload size)
// ports: packages/api/src/.internal-tests/resilience.test.ts (1. Zalgo Character Abuse, 2. double file extensions)
package guard

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/dynamicpb"

	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
)

// The messages the scrub is tried on, as the proto they stand for:
//
//	message Node { string text = 1; repeated string items = 2; map<string, Node> named = 3;
//	               Node next = 4; double num = 5; repeated Node kids = 6; }
//	message Wide { int32 f0 = 1; ... int32 f50 = 51; }
var node, wide = func() (protoreflect.MessageDescriptor, protoreflect.MessageDescriptor) {
	field := func(name string, n int32, t descriptorpb.FieldDescriptorProto_Type, label descriptorpb.FieldDescriptorProto_Label, typeName string) *descriptorpb.FieldDescriptorProto {
		f := &descriptorpb.FieldDescriptorProto{Name: proto.String(name), Number: proto.Int32(n), Type: t.Enum(), Label: label.Enum(), JsonName: proto.String(name)}
		if typeName != "" {
			f.TypeName = proto.String(typeName)
		}
		return f
	}
	opt, rep := descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL, descriptorpb.FieldDescriptorProto_LABEL_REPEATED
	str, msg, dbl, i32 := descriptorpb.FieldDescriptorProto_TYPE_STRING, descriptorpb.FieldDescriptorProto_TYPE_MESSAGE, descriptorpb.FieldDescriptorProto_TYPE_DOUBLE, descriptorpb.FieldDescriptorProto_TYPE_INT32
	wideFields := []*descriptorpb.FieldDescriptorProto{}
	for i := range 51 {
		wideFields = append(wideFields, field(fmt.Sprintf("f%d", i), int32(i+1), i32, opt, ""))
	}
	fd, err := protodesc.NewFile(&descriptorpb.FileDescriptorProto{
		Name: proto.String("guard/test.proto"), Package: proto.String("guard"), Syntax: proto.String("proto3"),
		MessageType: []*descriptorpb.DescriptorProto{
			{
				Name: proto.String("Node"),
				Field: []*descriptorpb.FieldDescriptorProto{
					field("text", 1, str, opt, ""), field("items", 2, str, rep, ""), field("named", 3, msg, rep, ".guard.Node.NamedEntry"),
					field("next", 4, msg, opt, ".guard.Node"), field("num", 5, dbl, opt, ""), field("kids", 6, msg, rep, ".guard.Node"),
				},
				NestedType: []*descriptorpb.DescriptorProto{{
					Name:    proto.String("NamedEntry"),
					Field:   []*descriptorpb.FieldDescriptorProto{field("key", 1, str, opt, ""), field("value", 2, msg, opt, ".guard.Node")},
					Options: &descriptorpb.MessageOptions{MapEntry: proto.Bool(true)},
				}},
			},
			{Name: proto.String("Wide"), Field: wideFields},
		},
	}, nil)
	if err != nil {
		panic(err)
	}
	return fd.Messages().ByName("Node"), fd.Messages().ByName("Wide")
}()

// text is a Node holding s.
func text(s string) *dynamicpb.Message {
	m := dynamicpb.NewMessage(node)
	m.Set(node.Fields().ByName("text"), protoreflect.ValueOfString(s))
	return m
}

func set(m *dynamicpb.Message, name string, v protoreflect.Value) {
	m.Set(m.Descriptor().Fields().ByName(protoreflect.Name(name)), v)
}

// chain is d Nodes, each in the one before, with s in the last: the string sits at depth d.
func chain(d int, s string) *dynamicpb.Message {
	m := text(s)
	for range d - 1 {
		outer := dynamicpb.NewMessage(node)
		set(outer, "next", protoreflect.ValueOfMessage(m))
		m = outer
	}
	return m
}

func list(m *dynamicpb.Message, name string, n int, item func(i int) protoreflect.Value) {
	l := m.Mutable(m.Descriptor().Fields().ByName(protoreflect.Name(name))).List()
	for i := range n {
		l.Append(item(i))
	}
}

func str(s string) func(int) protoreflect.Value {
	return func(int) protoreflect.Value { return protoreflect.ValueOfString(s) }
}

func named(m *dynamicpb.Message, key string, v *dynamicpb.Message) {
	m.Mutable(node.Fields().ByName("named")).Map().Set(protoreflect.ValueOfString(key).MapKey(), protoreflect.ValueOfMessage(v))
}

func TestScrubRefusesMarkupWhereverItIs(t *testing.T) {
	const bad = `<script>alert("xss")</script>hello`
	nested := text("ok")
	set(nested, "next", protoreflect.ValueOfMessage(text(bad)))
	inList := text("ok")
	list(inList, "items", 3, str("fine"))
	list(inList, "items", 1, str(bad))
	inMap := text("ok")
	named(inMap, "k", text(bad))
	inKids := text("ok")
	list(inKids, "kids", 1, func(int) protoreflect.Value { return protoreflect.ValueOfMessage(text(bad)) })
	for name, m := range map[string]proto.Message{"a field": text(bad), "a nested message": nested, "a list item": inList, "a map value": inMap, "a message in a list": inKids} {
		if err := Scrub(m); !errors.Is(err, refusedMarkup) {
			t.Errorf("%s: got %v, want the markup refusal", name, err)
		}
	}
}

// Dangerous markup is refused, never rewritten: the strings that pass are untouched.
func TestScrubPassesProseByteForByte(t *testing.T) {
	prose := "picks the class where loss<threshold, then retrains vector<int> a<b"
	m := text(prose)
	list(m, "items", 1, str("onboarding = great"))
	if err := Scrub(m); err != nil {
		t.Fatal(err)
	}
	if m.Get(node.Fields().ByName("text")).String() != prose {
		t.Error("the string was rewritten")
	}
}

// Map keys that are not plain identifiers, or name a JavaScript prototype slot, are dropped, and the rest stay.
func TestScrubDropsOddMapKeys(t *testing.T) {
	m := text("ok")
	for _, k := range []string{"__proto__", "constructor", "prototype", "$where", "has space", "", strings.Repeat("k", 101), "validKey", "a.b-c_1", strings.Repeat("k", 100)} {
		named(m, k, text("v"))
	}
	if err := Scrub(m); err != nil {
		t.Fatal(err)
	}
	var kept []string
	m.Get(node.Fields().ByName("named")).Map().Range(func(k protoreflect.MapKey, _ protoreflect.Value) bool {
		kept = append(kept, k.String())
		return true
	})
	if len(kept) != 3 {
		t.Errorf("kept %q, want validKey, a.b-c_1 and the 100-character key", kept)
	}
}

func TestScrubAllowsTenLevelsOfNestingAndRefusesEleven(t *testing.T) {
	for d, want := range map[int]error{9: nil, 10: nil, 11: refusedDeep} {
		if err := Scrub(chain(d, "leaf")); !errors.Is(err, want) {
			t.Errorf("depth %d: got %v, want %v", d, err, want)
		}
	}
	// A list adds a level, as an array did.
	kids := text("x")
	list(kids, "kids", 1, func(int) protoreflect.Value { return protoreflect.ValueOfMessage(chain(9, "leaf")) })
	if err := Scrub(kids); !errors.Is(err, refusedDeep) {
		t.Errorf("a chain of 9 inside a list: got %v", err)
	}
}

func TestScrubAllowsFiftyKeysAndRefusesFiftyOne(t *testing.T) {
	for n, want := range map[int]error{50: nil, 51: refusedWide} {
		m := dynamicpb.NewMessage(wide)
		for i := range n {
			m.Set(wide.Fields().ByNumber(protoreflect.FieldNumber(i+1)), protoreflect.ValueOfInt32(1))
		}
		if err := Scrub(m); !errors.Is(err, want) {
			t.Errorf("%d fields: got %v, want %v", n, err, want)
		}
	}
	m := text("x")
	for i := range 51 {
		named(m, fmt.Sprint("k", i), text("v"))
	}
	if err := Scrub(m); !errors.Is(err, refusedWide) {
		t.Errorf("a map of 51: got %v", err)
	}
}

// The cap must stay at or above the largest bound any method declares: it sat at
// 500 while one method allowed 2500.
func TestScrubAllowsTwentyFiveHundredListItemsAndRefusesMore(t *testing.T) {
	for n, want := range map[int]error{2500: nil, 2501: refusedLong} {
		m := text("x")
		list(m, "items", n, str("valid"))
		if err := Scrub(m); !errors.Is(err, want) {
			t.Errorf("%d items: got %v, want %v", n, err, want)
		}
	}
}

func TestScrubRefusesANumberThatIsNotFinite(t *testing.T) {
	for _, f := range []float64{math.Inf(1), math.Inf(-1), math.NaN()} {
		m := text("x")
		set(m, "num", protoreflect.ValueOfFloat64(f))
		if err := Scrub(m); !errors.Is(err, refusedNumber) {
			t.Errorf("%v: got %v", f, err)
		}
	}
	m := text("x")
	set(m, "num", protoreflect.ValueOfFloat64(1.5))
	if err := Scrub(m); err != nil {
		t.Errorf("1.5: got %v", err)
	}
}

func TestScrubPassesLongPlainStringsAndOddFileNames(t *testing.T) {
	for _, s := range []string{strings.Repeat("b", 15000), "A" + strings.Repeat("\u0301", 5000), "document.pdf.png", "photo-display\u202Egpj.exe"} {
		if err := Scrub(text(s)); err != nil {
			t.Errorf("%.20q: %v", s, err)
		}
	}
}

// The size caps by input kind, with the words of the TypeScript refusals.
func TestInputRules(t *testing.T) {
	for _, tc := range []struct {
		kind  queryv1.Input
		max   int
		scrub bool
		said  Refusal
	}{
		{queryv1.Input_INPUT_UNSPECIFIED, 100 << 10, true, "Request payload is too large"},
		{queryv1.Input_INPUT_UPLOAD, 2 << 20, false, "Image payload is too large (>2MB)"},
		{queryv1.Input_INPUT_TEXT_UPLOAD, 12 << 20, false, "That file is too large to upload. The limit is 10 MB."},
	} {
		in := For(tc.kind)
		if in.Max != tc.max || in.Scrub != tc.scrub || in.TooLarge != tc.said {
			t.Errorf("%v: got %+v", tc.kind, in)
		}
	}
	small, big := text(strings.Repeat("a", 100)), text(strings.Repeat("a", 600))
	if For(queryv1.Input_INPUT_UNSPECIFIED).TooBig(small) || For(queryv1.Input_INPUT_UNSPECIFIED).TooBig(big) {
		t.Error("600 bytes is under 100 KiB")
	}
	if !For(queryv1.Input_INPUT_UNSPECIFIED).TooBig(text(strings.Repeat("a", 101<<10))) {
		t.Error("101 KiB is over 100 KiB")
	}
	if For(queryv1.Input_INPUT_UPLOAD).TooBig(text(strings.Repeat("a", 101<<10))) {
		t.Error("an upload takes 2 MiB")
	}
}
