// ports: packages/api/src/services/judging/appointment-status.test.ts
package judging_test

import (
	"testing"
	"time"

	"github.com/DataScience-GT/query/apps/api/internal/judging"
)

func at(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

var (
	startsAt   = at("2027-02-08T15:00:00Z")
	deadlineAt = at("2027-02-08T15:08:00Z")
	before     = at("2027-02-08T14:59:00Z")
	during     = at("2027-02-08T15:04:00Z")
	after      = at("2027-02-08T15:10:00Z")
)

func status(evaluations []judging.Evaluation, now time.Time) string {
	return judging.AppointmentStatus(startsAt, deadlineAt, evaluations, now)
}

func complete(ok ...bool) []judging.Evaluation {
	var out []judging.Evaluation
	for _, c := range ok {
		out = append(out, judging.Evaluation{RatingsComplete: c})
	}
	return out
}

func TestAppointmentStatus(t *testing.T) {
	t.Parallel()
	// Grading closes 15s after the deadline; teardown runs to endsAt.
	for name, c := range map[string]struct {
		now  time.Time
		want string
	}{
		"before the slot":    {before, judging.StatusFuture},
		"during the slot":    {during, judging.StatusPending},
		"after the slot":     {after, judging.StatusMissed},
		"14 s past deadline": {at("2027-02-08T15:08:14Z"), judging.StatusPending},
		"15 s past deadline": {at("2027-02-08T15:08:15Z"), judging.StatusMissed},
	} {
		if got := status(nil, c.now); got != c.want {
			t.Errorf("follows the clock while nothing is submitted, %s: got %s, want %s", name, got, c.want)
		}
	}

	for name, now := range map[string]time.Time{"during": during, "after": after} {
		if got := status(complete(true, true), now); got != judging.StatusComplete {
			t.Errorf("complete when every submitted evaluation holds every rating, %s: got %s", name, got)
		}
	}
	if got := status(complete(true, false), after); got != judging.StatusIncomplete {
		t.Errorf("incomplete when an evaluation was auto-submitted short of a rating: got %s", got)
	}
	if got := status(complete(true), before); got != judging.StatusComplete {
		t.Errorf("evaluations outrank the clock: got %s", got)
	}
}
