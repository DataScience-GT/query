// ports: none, new in the Go backend (currentTerm in packages/db/src/services/membership.ts has no TS test)
package seed

import (
	"testing"
	"time"
)

// The term follows Atlanta's calendar, not UTC's: the evening of May 31 is still
// spring there while it is already June in UTC.
func TestTermFollowsAtlantaTime(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		utc  time.Time
		want string
	}{
		{time.Date(2026, 1, 1, 6, 0, 0, 0, time.UTC), "2026-spring"},
		{time.Date(2026, 6, 1, 3, 30, 0, 0, time.UTC), "2026-spring"}, // 11:30 pm on May 31
		{time.Date(2026, 6, 1, 4, 30, 0, 0, time.UTC), "2026-fall"},   // 12:30 am on June 1
		{time.Date(2026, 12, 6, 15, 0, 0, 0, time.UTC), "2026-fall"},
		{time.Date(2027, 1, 1, 3, 0, 0, 0, time.UTC), "2026-fall"}, // 10 pm on December 31
	} {
		if got, err := term(c.utc); err != nil || got != c.want {
			t.Errorf("term(%s) = %q, %v; want %q", c.utc, got, err, c.want)
		}
	}
}
