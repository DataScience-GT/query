// ports: none, new in the Go backend
package jstime

import (
	"testing"
	"time"
)

func TestMillis(t *testing.T) {
	t.Parallel()
	est := time.FixedZone("EST", -5*3600)
	in := time.Date(2026, 4, 1, 10, 0, 0, 123_999_999, est)
	got := Millis(in)
	want := time.Date(2026, 4, 1, 15, 0, 0, 123_000_000, time.UTC)
	if !got.Equal(want) || got.Location() != time.UTC {
		t.Errorf("Millis(%v) = %v, want %v in UTC", in, got, want)
	}
}
