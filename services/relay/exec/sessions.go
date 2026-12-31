package exec

import (
	"context"
	"sync"

	"github.com/alexsviridov/linuxlab/relay/pkg/relaybase"
)

// Sessions closes the terminals of a lab when its user finishes it.
type Sessions struct {
	finished func(attemptID string) bool

	mu   sync.Mutex
	open map[string]map[*context.CancelCauseFunc]struct{} // by attempt ID
}

// NewSessions needs a function that reports whether a lab is finished. It must do so before Close
// is called for the lab.
func NewSessions(finished func(attemptID string) bool) *Sessions {
	return &Sessions{finished: finished, open: make(map[string]map[*context.CancelCauseFunc]struct{})}
}

// start returns a context that is cancelled with relaybase.ErrFinished when the lab is finished.
// end must be called after the session.
func (s *Sessions) start(ctx context.Context, attemptID string) (_ context.Context, end func()) {
	ctx, cancel := context.WithCancelCause(ctx)
	s.mu.Lock()
	if s.open[attemptID] == nil {
		s.open[attemptID] = make(map[*context.CancelCauseFunc]struct{})
	}
	s.open[attemptID][&cancel] = struct{}{}
	s.mu.Unlock()

	// Only now: a lab that is finished from here on finds the session in the map.
	if s.finished(attemptID) {
		cancel(relaybase.ErrFinished)
	}
	return ctx, func() {
		cancel(nil)
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.open[attemptID], &cancel)
		if len(s.open[attemptID]) == 0 {
			delete(s.open, attemptID)
		}
	}
}

// Close ends all terminals of a lab.
func (s *Sessions) Close(attemptID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for cancel := range s.open[attemptID] {
		(*cancel)(relaybase.ErrFinished)
	}
}
