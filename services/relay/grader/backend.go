// Package grader checks lab exercises against live terminal output and the state of lab servers.
package grader

import (
	"context"
	"sync"
	"time"

	"github.com/alexsviridov/linuxlab/relay/pkg/relaybase"
	"github.com/coder/websocket"
)

// Backend implements relaybase.Backend. It keeps the state of every attempt that
// has an open terminal or browser connection.
type Backend struct {
	store      Store
	checker    Checker
	checkRetry time.Duration

	mu       sync.Mutex
	attempts map[string]*attempt
}

// NewBackend creates a Backend. Without a checker, "check" tasks cannot pass.
func NewBackend(store Store, checker Checker) *Backend {
	return &Backend{store: store, checker: checker, checkRetry: defaultCheckRetry, attempts: make(map[string]*attempt)}
}

// Serve sends grades to the client until it disconnects.
func (b *Backend) Serve(ctx context.Context, conn *websocket.Conn, s relaybase.Session) error {
	a, err := b.acquire(s.AttemptID)
	if err != nil {
		return err
	}
	defer b.release(a)

	if err := a.subscribe(conn); err != nil {
		return err
	}
	defer a.unsubscribe(conn)

	for {
		if _, _, err := conn.Read(ctx); err != nil {
			return nil // the client is gone
		}
	}
}

// acquire returns the state of an attempt, loading it on first use. Every
// successful acquire must be paired with a release.
func (b *Backend) acquire(attemptID string) (*attempt, error) {
	b.mu.Lock()
	a := b.attempts[attemptID]
	if a == nil {
		a = &attempt{id: attemptID, store: b.store, checker: b.checker, checkRetry: b.checkRetry}
		a.ctx, a.stop = context.WithCancel(context.Background())
		b.attempts[attemptID] = a
	}
	a.refs++
	b.mu.Unlock()

	if err := a.load(); err != nil {
		b.release(a)
		return nil, err
	}
	return a, nil
}

// release forgets the attempt after its last connection closes. It is loaded from
// the store again on next use.
func (b *Backend) release(a *attempt) {
	b.mu.Lock()
	defer b.mu.Unlock()
	a.refs--
	if a.refs == 0 {
		delete(b.attempts, a.id)
		a.stop()
	}
}
