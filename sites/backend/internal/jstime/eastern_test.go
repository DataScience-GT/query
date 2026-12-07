// ports: packages/api/src/.internal-tests/eastern-day.test.ts
package jstime

import (
	"testing"
	"time"
)

func TestStartOfEasternDay(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ now, want string }{
		// Evening in Atlanta is already tomorrow in UTC; today still began at
		// Eastern midnight.
		{"2026-09-25T00:30:00Z", "2026-09-24T04:00:00Z"},
		{"2026-12-25T03:00:00Z", "2026-12-24T05:00:00Z"},
		// The DST days: midnight is before the 2am switch, so it keeps the
		// offset the day started with.
		{"2026-03-08T20:00:00Z", "2026-03-08T05:00:00Z"},
		{"2026-11-01T20:00:00Z", "2026-11-01T04:00:00Z"},
	} {
		now, err := time.Parse(time.RFC3339, c.now)
		if err != nil {
			t.Fatal(err)
		}
		if got := StartOfEasternDay(now).Format(time.RFC3339); got != c.want {
			t.Errorf("StartOfEasternDay(%s) = %s, want %s", c.now, got, c.want)
		}
	}
}
