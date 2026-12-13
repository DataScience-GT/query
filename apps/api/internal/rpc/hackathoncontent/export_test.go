package hackathoncontent

import "time"

// SetClock makes the service read now as the time.
func (s *Service) SetClock(now func() time.Time) { s.now = now }
