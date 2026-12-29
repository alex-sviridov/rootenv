package relaybase

import "sync"

// ConnLimiter caps concurrent WebSocket connections per user. Each relay
// replica counts its own connections; there is no global limit.
type ConnLimiter struct {
	max    int
	mu     sync.Mutex
	counts map[string]int
}

func NewConnLimiter(max int) *ConnLimiter {
	return &ConnLimiter{max: max, counts: make(map[string]int)}
}

// Acquire takes a slot and reports whether one was free. Every successful
// Acquire must be paired with a Release.
func (l *ConnLimiter) Acquire(userID string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.counts[userID] >= l.max {
		return false
	}
	l.counts[userID]++
	return true
}

func (l *ConnLimiter) Release(userID string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.counts[userID]--
	if l.counts[userID] == 0 {
		delete(l.counts, userID)
	}
}
