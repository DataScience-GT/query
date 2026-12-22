// ports: none, new in the Go backend
package metrics

import (
	"testing"
	"time"
)

// The label is read in Eastern time, or it flips four hours early at the May and
// December boundaries.
func TestCurrentTermIsReadInEasternTime(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ now, want string }{
		{"2026-01-15T12:00:00Z", "2026-spring"},
		{"2026-06-01T01:00:00Z", "2026-spring"}, // still May 31 in Atlanta
		{"2026-06-01T05:00:00Z", "2026-fall"},
		{"2026-12-31T23:00:00Z", "2026-fall"},
		{"2027-01-01T03:00:00Z", "2026-fall"}, // still December 31 in Atlanta
		{"2027-01-01T06:00:00Z", "2027-spring"},
	} {
		now, err := time.Parse(time.RFC3339, c.now)
		if err != nil {
			t.Fatal(err)
		}
		if got := currentTerm(now); got != c.want {
			t.Errorf("currentTerm(%s) = %s, want %s", c.now, got, c.want)
		}
	}
}
