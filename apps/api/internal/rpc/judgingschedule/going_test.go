// ports: none, a run that panics must not leave its edition marked as running
package judgingschedule

import (
	"context"
	"testing"

	"github.com/DataScience-GT/query/apps/api/internal/judging/schedule"
)

// A context that panics when the runner asks it a question stands in for any panic
// inside the run.
type panickingContext struct{ context.Context }

func (panickingContext) Err() error { panic("the run panicked") }

func TestMakeAssignmentsReleasesTheEditionWhenTheRunPanics(t *testing.T) {
	t.Parallel()
	cpsat := schedule.NewRunner(func(name string) string {
		if name == "JUDGING_CPSAT_URL" {
			return "http://127.0.0.1:1"
		}
		return ""
	})
	s := &Service{cpsat: cpsat}

	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("the run did not panic, so the test checks nothing")
			}
		}()
		s.makeAssignments(panickingContext{t.Context()}, "hackathon", &judgingState{}, 5)
	}()

	if !s.going.start("hackathon") {
		t.Error("the edition is still marked as running after the panic, so no run can start for it again")
	}
}
