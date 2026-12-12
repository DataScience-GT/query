// ports: none, new in the Go backend
package judgingresults

import "time"

// SetClock makes the service read now as the time.
func (s *Service) SetClock(now func() time.Time) { s.now = now }

// Wait holds until the notices sent after a response have gone.
func (s *Service) Wait() { s.background.Wait() }
