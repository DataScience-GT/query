// ports: none, new in the Go backend (s.trim().split(/\s+/) in splitName, packages/db/src/services/membership.ts)
package jstext

import (
	"slices"
	"testing"
)

func TestFields(t *testing.T) {
	t.Parallel()
	for in, want := range map[string][]string{
		"Ada Lovelace":         {"Ada", "Lovelace"},
		"  Ada   Lovelace  ":   {"Ada", "Lovelace"},
		"Ada\tLovelace\nByron": {"Ada", "Lovelace", "Byron"},
		"Ada\u00a0Lovelace":    {"Ada", "Lovelace"},
		"\ufeffAda\u3000Byron": {"Ada", "Byron"},
		"Ada\u0085Lovelace":    {"Ada\u0085Lovelace"}, // U+0085 is white space to Go and not to JavaScript
		"":                     nil,
		"  \t ":                nil,
		"Prince":               {"Prince"},
	} {
		if got := Fields(in); !slices.Equal(got, want) {
			t.Errorf("Fields(%q) = %q, want %q", in, got, want)
		}
	}
}
