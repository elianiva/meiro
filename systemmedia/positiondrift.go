//go:build darwin || windows

package systemmedia

import "time"

const positionDriftTolerance = time.Second

// after is the state once elapsed has gone by with no update.
func (s State) after(elapsed time.Duration) State {
	if s.Status == Playing {
		s.Position += elapsed
		if s.Duration > 0 {
			s.Position = min(s.Position, s.Duration)
		}
	}
	return s
}
