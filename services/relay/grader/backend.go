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
	retryDelay time.Duration

	// Finished reports whether the user has finished a lab. It must do so before Freeze is called
	// for the lab. Without it no lab is finished.
	Finished func(attemptID string) bool

	mu       sync.Mutex
	attempts map[string]*attempt
}

// NewBackend creates a Backend. Without a checker, "check" tasks cannot pass.
func NewBackend(store Store, checker Checker) *Backend {
	return &Backend{store: store, checker: checker, retryDelay: defaultRetryDelay, attempts: make(map[string]*attempt)}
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
		a = &attempt{id: attemptID, store: b.store, checker: b.checker, retryDelay: b.retryDelay}
		a.ctx, a.stop = context.WithCancel(context.Background())
		a.checks, a.stopChecks = context.WithCancel(a.ctx)
		b.attempts[attemptID] = a
	}
	a.refs++
	b.mu.Unlock()

	// Only now: a lab that is finished from here on is found in the map by Freeze.
	if b.Finished != nil && b.Finished(attemptID) {
		a.freeze()
	}
	if err := a.load(); err != nil {
		b.release(a)
		return nil, err
	}
	return a, nil
}

// Freeze ends the grading of exercises in a finished lab.
func (b *Backend) Freeze(attemptID string) {
	b.mu.Lock()
	a := b.attempts[attemptID]
	b.mu.Unlock()
	if a != nil {
		a.freeze()
	}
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
