package service

import (
	"sync"
)

// WindowService handles window reveal handshake for Plan A anti-white-flash startup.
type WindowService struct {
	mu       sync.Mutex
	revealFn func()
}

// NewWindowService creates a WindowService.
func NewWindowService(revealFn func()) *WindowService {
	return &WindowService{revealFn: revealFn}
}

// Reveal shows and focuses the current main window once per window instance.
func (s *WindowService) Reveal() {
	s.mu.Lock()
	fn := s.revealFn
	s.mu.Unlock()
	if fn != nil {
		fn()
	}
}
