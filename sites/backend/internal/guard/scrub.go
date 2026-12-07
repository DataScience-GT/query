package guard

import (
	"math"
	"regexp"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
)

// Refusal is why input was not let through, in words for the client.
type Refusal string

func (r Refusal) Error() string { return string(r) }

const (
	refusedMarkup Refusal = "Invalid input: HTML and script content are not allowed"
	refusedDeep   Refusal = "Input too deeply nested"
	refusedWide   Refusal = "Object too complex"
	refusedLong   Refusal = "Array too large"
	refusedNumber Refusal = "Invalid number"
)

const (
	maxDepth = 10
	maxKeys  = 50
	// maxArray is the ceiling on any list reaching a handler. It must stay at or
	// above the largest bound any method declares, or that bound is unreachable:
	// at 500 it made approving a 2000-person roster impossible. It is not the
	// payload guard, which is Policy.Max.
	maxArray = 2500
)

// Input is how a method treats what it is sent, by its (query.v1.input) option.
type Input struct {
	// Max is the largest request in bytes, measured as the serialized message.
	Max int
	// Scrub says dangerous markup is refused. An upload is not scrubbed: base64
	// and a text file are far larger than prose, and one project description that
	// quotes an <img> tag would refuse the whole file. Its own rules still shape
	// it, and it is only ever rendered escaped.
	Scrub bool
	// TooLarge is the refusal for a request over Max, and Event the same for the
	// security log.
	TooLarge Refusal
	Event    string
}

// For is the Input rules of a method.
func For(kind queryv1.Input) Input {
	switch kind {
	case queryv1.Input_INPUT_UPLOAD:
		return Input{Max: 2 << 20, TooLarge: "Image payload is too large (>2MB)", Event: "Upload payload too large (max 2MB)"}
	case queryv1.Input_INPUT_TEXT_UPLOAD:
		// 12 MiB is a 10 MB file plus the escaping of a JSON body.
		return Input{Max: 12 << 20, TooLarge: "That file is too large to upload. The limit is 10 MB.", Event: "Text upload too large (max 12MB)"}
	}
	return Input{Max: 100 << 10, Scrub: true, TooLarge: "Request payload is too large", Event: "Request payload too large"}
}

// TooBig reports whether m is over the cap of its input kind.
func (in Input) TooBig(m proto.Message) bool { return proto.Size(m) > in.Max }

// Scrub refuses dangerous markup anywhere in m, and a message that is too deep,
// too wide or too long, or a number that is not finite. Strings pass through
// byte for byte, because prose must survive: nothing is rewritten. The one
// thing it changes is a map key that is not a plain identifier, which is
// dropped, as is one that names a JavaScript prototype slot. The limits read the
// message as the JSON the browser sent: a message and a map are objects and a
// list is an array, so nesting is counted in those, the keys of an object are
// its populated fields, and a method may take at most 2500 list items.
func Scrub(m proto.Message) error { return scrubMessage(m.ProtoReflect(), 0) }

func scrubMessage(m protoreflect.Message, depth int) error {
	if depth > maxDepth {
		return refusedDeep
	}
	keys := 0
	var err error
	m.Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		if keys++; keys > maxKeys {
			err = refusedWide
		} else {
			err = scrubField(fd, v, depth+1)
		}
		return err == nil
	})
	return err
}

// scrubField checks the value of a field that sits at depth.
func scrubField(fd protoreflect.FieldDescriptor, v protoreflect.Value, depth int) error {
	switch {
	case fd.IsMap():
		if depth > maxDepth {
			return refusedDeep
		}
		mp := v.Map()
		if mp.Len() > maxKeys {
			return refusedWide
		}
		var drop []protoreflect.MapKey
		var err error
		mp.Range(func(k protoreflect.MapKey, mv protoreflect.Value) bool {
			if fd.MapKey().Kind() == protoreflect.StringKind && !plainKey(k.String()) {
				drop = append(drop, k)
				return true
			}
			err = scrubValue(fd.MapValue(), mv, depth+1)
			return err == nil
		})
		for _, k := range drop {
			mp.Clear(k)
		}
		return err
	case fd.IsList():
		if depth > maxDepth {
			return refusedDeep
		}
		list := v.List()
		if list.Len() > maxArray {
			return refusedLong
		}
		for i := range list.Len() {
			if err := scrubValue(fd, list.Get(i), depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	return scrubValue(fd, v, depth)
}

// scrubValue checks one value, which sits at depth.
func scrubValue(fd protoreflect.FieldDescriptor, v protoreflect.Value, depth int) error {
	if depth > maxDepth {
		return refusedDeep
	}
	switch fd.Kind() {
	case protoreflect.StringKind:
		if dangerous(v.String()) {
			return refusedMarkup
		}
	case protoreflect.MessageKind, protoreflect.GroupKind:
		return scrubMessage(v.Message(), depth)
	case protoreflect.DoubleKind, protoreflect.FloatKind:
		if f := v.Float(); math.IsNaN(f) || math.IsInf(f, 0) {
			return refusedNumber
		}
	}
	return nil
}

var identifier = regexp.MustCompile(`^[\w.-]{1,100}$`)

// plainKey reports whether an object key may stay: identifier characters, at most
// 100, and not a name that reaches a JavaScript prototype.
func plainKey(k string) bool {
	switch k {
	case "__proto__", "constructor", "prototype":
		return false
	}
	return identifier.MatchString(k)
}
