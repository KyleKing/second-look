package lsp

import "time"

// Idle shortens how long an unasked server is kept.
func (s *Session) Idle(d time.Duration) { s.idle = d }

// Running is how many servers are up.
func (s *Session) Running() int {
	s.mu.Lock()
	defer s.mu.Unlock()

	return len(s.running)
}
