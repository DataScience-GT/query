package initiative

import (
	"fmt"

	"github.com/DataScience-GT/query/sites/backend/internal/jstext"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc"
)

// Form checks the strings of a request that zod trimmed before it measured
// them. The schema cannot say that: protovalidate counts the raw string in code
// points, and zod counted the trimmed one in UTF-16 code units. SubteamService
// shares it.
type Form struct{ bad []rpc.Violation }

// Text is value trimmed. A length outside min..max is a violation of field, with
// minMessage in place of the default for a value that is too short.
func (f *Form) Text(field, value string, min, max int, minMessage string) string {
	value = jstext.Trim(value)
	switch n := utf16Len(value); {
	case n < min:
		if minMessage == "" {
			minMessage = fmt.Sprintf("value length must be at least %d characters", min)
		}
		f.Violate(field, minMessage)
	case n > max:
		f.Violate(field, fmt.Sprintf("value length must be at most %d characters", max))
	}
	return value
}

// Optional is Text for a field that may be left out, which stays nil. Present, it
// may be empty.
func (f *Form) Optional(field string, value *string, max int) *string {
	if value == nil {
		return nil
	}
	trimmed := f.Text(field, *value, 0, max, "")
	return &trimmed
}

// Violate records a violation of field.
func (f *Form) Violate(field, message string) {
	f.bad = append(f.bad, rpc.Violation{Field: field, Message: message})
}

// Err is the invalid-argument error of every violation so far, or nil.
func (f *Form) Err() error {
	if len(f.bad) == 0 {
		return nil
	}
	return rpc.Invalid(f.bad...)
}

// utf16Len is s.length in JavaScript: a character above U+FFFF counts twice.
func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		n++
		if r > 0xFFFF {
			n++
		}
	}
	return n
}
