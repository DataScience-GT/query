// ports: packages/api/src/services/judging/claims.test.ts (golden vectors)
package judging

import "testing"

func TestClaimLinkTokenEscapingMatchesEncodeURIComponent(t *testing.T) {
	t.Parallel()
	for _, c := range golden.Encoded {
		if got := encodeURIComponent(c.Value); got != c.Encoded {
			t.Errorf("encodeURIComponent(%q): got %s, want %s", c.Value, got, c.Encoded)
		}
	}
}
