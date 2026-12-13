// ports: packages/api/src/routers/user.ts (hasSafeScheme, which asks new URL() for the protocol); no TS test
package jstext

import (
	"encoding/json"
	"os"
	"testing"
)

// Every string in testdata/urls.json was given to new URL() in Node, which
// answered with a protocol or threw. The Go parser must answer the same.
func TestURLProtocolMatchesNode(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("testdata/urls.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Input    string  `json:"input"`
		Protocol *string `json:"protocol"`
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	bad := 0
	for _, c := range cases {
		got, ok := URLProtocol(c.Input)
		if ok != (c.Protocol != nil) || (ok && got != *c.Protocol) {
			bad++
			if bad <= 40 {
				want := "throws"
				if c.Protocol != nil {
					want = *c.Protocol
				}
				t.Errorf("URLProtocol(%q) = %q, %v; node: %s", c.Input, got, ok, want)
			}
		}
	}
	if bad > 0 {
		t.Errorf("%d of %d differ", bad, len(cases))
	}
}
