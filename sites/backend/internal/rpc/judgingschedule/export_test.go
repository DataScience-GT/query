// ports: none, what the tests reach into the service with
package judgingschedule

import (
	"time"

	"github.com/DataScience-GT/query/sites/backend/internal/judging/schedule"
)

// SetClock makes the service read now from f.
func (s *Service) SetClock(f func() time.Time) { s.now = f }

// SetSolver swaps the built-in solver, so a test can make it miss or fail.
func (s *Service) SetSolver(f func(schedule.PlanInputs) (schedule.SolverResult, error)) { s.solver = f }
